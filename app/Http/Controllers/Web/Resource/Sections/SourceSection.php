<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Application\ChangeApplicationSource;
use App\Actions\Application\FetchApplicationHostKeys;
use App\Actions\Application\SaveApplicationSource;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\Application;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\PrivateKey;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Symfony\Component\HttpKernel\Exception\HttpExceptionInterface;

/**
 * The Source section (Livewire Project\Application\Source) of git-based applications:
 * components/resource/sections/Source.svelte. One endpoint runs the Livewire method named by `action`.
 */
class SourceSection extends Controller implements ResourceSection, SectionRoutes
{
    private const ACTIONS = ['submit', 'setPrivateKey', 'removeHostKey', 'fetchHostKeys', 'acceptFetchedHostKeys', 'removeGitHttpsCredential', 'changeSource'];

    public static function routeNames(): array
    {
        return ['project.application.source'];
    }

    public static function component(): string
    {
        return 'Source';
    }

    /**
     * @param  Application  $resource
     */
    public static function props(Model $resource, Request $request): array
    {
        $canUpdate = Gate::allows('update', $resource);
        // Other keys and sources of the team. Users without write access on the whole team keep the ones the
        // application already uses, so they only see those.
        $canUseTeamCredentials = Gate::allows('useTeamCredentials', $resource);
        $fields = SaveApplicationSource::fields($resource, $canUpdate);
        $source = $resource->source;
        $privateKeys = $canUseTeamCredentials
            ? PrivateKey::query()->where('team_id', $resource->team()->id)->get()
                ->reject(fn (PrivateKey $key): bool => $key->id == $fields['privateKeyId'] || Gate::denies('useAsDeployKey', $key))
            : collect();
        $sources = $canUseTeamCredentials ? ChangeApplicationSource::otherSources($resource) : collect();

        return [
            'canUpdate' => $canUpdate,
            'form' => [
                'gitRepository' => $fields['gitRepository'],
                'gitBranch' => (string) $fields['gitBranch'],
                'gitCommitSha' => $fields['gitCommitSha'],
                'gitSshKnownHosts' => $fields['gitSshKnownHosts'],
                'gitHttpsUsername' => $fields['gitHttpsUsername'],
                'gitHttpsPassword' => null,
            ],
            'hasGitHttpsPassword' => $fields['hasGitHttpsPassword'],
            'links' => [
                'repository' => filled($resource->gitBranchLocation) ? $resource->gitBranchLocation : null,
                'gitApp' => data_get($resource, 'source.is_public') === false && $source instanceof GithubApp ? getInstallationPath($source) : null,
                'commits' => filled($resource->gitCommits) ? $resource->gitCommits : null,
            ],
            'showHostKeys' => $resource->gitSshHost() !== null || filled($resource->git_ssh_known_hosts),
            'fingerprints' => [...SaveApplicationSource::publishedHostKeyFingerprints($resource), ...SaveApplicationSource::knownHostFingerprints($resource)],
            'showHttpsCredentials' => $resource->deploymentType() === 'other',
            'privateKey' => filled($fields['privateKeyId']) ? ['id' => $fields['privateKeyId'], 'name' => $fields['privateKeyName']] : null,
            'privateKeys' => $canUpdate ? $privateKeys->map(fn (PrivateKey $key): array => ['id' => $key->id, 'name' => $key->name])->values()->all() : [],
            'currentSource' => $canUpdate && $source ? self::source($source, 'Connected source') : null,
            'sources' => $canUpdate ? $sources->map(fn (Model $other): array => self::source($other, 'Git source'))->values()->all() : [],
            'sourcesUrl' => route('source.all', absolute: false),
            'url' => route('project.application.source.save', $request->route()->parameters(), absolute: false),
        ];
    }

    /**
     * A source card of the Git source section: name, morph class, and the subtitle of the Blade match().
     *
     * @return array{id: int, type: string, name: string, subtitle: string}
     */
    private static function source(Model $source, string $fallback): array
    {
        $subtitle = match (true) {
            $source instanceof GithubApp && filled($source->accountName()) => 'GitHub · '.$source->accountName(),
            $source instanceof GithubApp => data_get($source, 'is_public') ? 'Public GitHub' : 'GitHub · Personal account',
            $source instanceof GitlabApp && filled(data_get($source, 'group_name')) => 'GitLab · '.$source->group_name,
            $source instanceof GitlabApp => 'GitLab · Personal account',
            $source instanceof GiteaApp && filled(data_get($source, 'organization')) => 'Gitea · '.$source->organization,
            $source instanceof GiteaApp => 'Gitea · Personal account',
            default => $fallback,
        };

        return ['id' => $source->id, 'type' => $source->getMorphClass(), 'name' => (string) $source->name, 'subtitle' => $subtitle];
    }

    public static function routes(string $type): void
    {
        if ($type !== 'application') {
            return;
        }
        Route::post('/source', [self::class, 'save'])->name('project.application.source.save');
    }

    public function save(Request $request): JsonResponse
    {
        $application = ConfigurationResource::fromRequest($request)->resource;
        abort_unless($application instanceof Application && $application->git_based(), 404);
        $request->validate(['action' => ['required', 'string', Rule::in(self::ACTIONS)]]);
        $this->authorize('update', $application);

        try {
            return match ($request->input('action')) {
                'submit' => $this->submit($application, $request),
                'setPrivateKey' => $this->setPrivateKey($application, $request),
                'removeHostKey' => $this->removeHostKey($application, $request),
                'fetchHostKeys' => $this->fetchHostKeys($application),
                'acceptFetchedHostKeys' => $this->acceptFetchedHostKeys($application, $request),
                'removeGitHttpsCredential' => $this->removeGitHttpsCredential($application),
                'changeSource' => $this->changeSource($application, $request),
            };
        } catch (ValidationException $e) {
            // Livewire submit() rethrows the errors that contain gitSshKnownHosts (shown under the fields, and the
            // manual editor opens); handleError() shows the others as a toast.
            if ($e->errorBag === 'fields') {
                throw $e;
            }

            return SectionResponse::error(e($e->getMessage()));
        } catch (AuthorizationException|ModelNotFoundException|HttpExceptionInterface $e) {
            throw $e;
        } catch (\Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }
    }

    /**
     * Livewire submit().
     */
    private function submit(Application $application, Request $request): JsonResponse
    {
        $values = $this->form($request);
        if (str($values['gitCommitSha'])->isEmpty()) {
            $values['gitCommitSha'] = 'HEAD';
        }
        $loadedKnownHosts = $request->input('loadedGitSshKnownHosts');
        $loadedKnownHosts = is_string($loadedKnownHosts) ? $loadedKnownHosts : null;
        $hasPassword = filled($application->git_https_password);
        $this->rethrowKnownHostsErrors(fn () => SaveApplicationSource::validateSubmit($values['gitSshKnownHosts'], $loadedKnownHosts, $values['gitHttpsUsername'], $values['gitHttpsPassword'], $hasPassword));
        $this->persist($application, $values, $loadedKnownHosts);

        return SectionResponse::success('Application source updated!');
    }

    /**
     * Livewire setPrivateKey(): also saves the form (syncData(true)), like Livewire.
     */
    private function setPrivateKey(Application $application, Request $request): JsonResponse
    {
        $this->authorize('useTeamCredentials', $application);
        $request->validate(['privateKeyId' => ['required', 'integer']]);
        $key = PrivateKey::query()->where('team_id', $application->team()->id)->findOrFail($request->integer('privateKeyId'));
        $this->authorize('useAsDeployKey', $key);
        // Only this method changes the key: Save does not write it, so a page opened before a key change cannot put the old key back.
        $application->private_key_id = $key->id;
        $loadedKnownHosts = $request->input('loadedGitSshKnownHosts');
        $this->persist($application, $this->form($request), is_string($loadedKnownHosts) ? $loadedKnownHosts : null);

        return SectionResponse::success('Private key updated!');
    }

    private function removeHostKey(Application $application, Request $request): JsonResponse
    {
        $request->validate(['id' => ['required', 'string', 'max:64']]);
        FetchApplicationHostKeys::remove($application, (string) $request->input('id'));

        return SectionResponse::success('Host key removed.');
    }

    /**
     * Livewire fetchHostKeys(): the client keeps the fetched keys until the user accepts or declines them.
     */
    private function fetchHostKeys(Application $application): JsonResponse
    {
        $result = FetchApplicationHostKeys::run($application);

        return SectionResponse::toasts(
            array_map(fn (array $toast): array => [$toast[0], $toast[0] === 'success' ? 'Success' : 'Error', e($toast[1])], $result['toasts']),
            [
                'fetched' => $result['fetched'],
                'fingerprints' => array_map(gitKnownHostFingerprint(...), $result['fetched']),
            ],
        );
    }

    /**
     * Livewire acceptFetchedHostKeys(). The client sends back the keys of fetchHostKeys; each must be a valid line.
     */
    private function acceptFetchedHostKeys(Application $application, Request $request): JsonResponse
    {
        $request->validate([
            'fetched' => ['required', 'array', 'max:50'],
            'fetched.*' => ['required', 'string', 'max:16384', function (string $attribute, mixed $value, \Closure $fail): void {
                if (! isValidGitKnownHostsLine($value)) {
                    $fail('The host key is not valid.');
                }
            }],
        ]);
        FetchApplicationHostKeys::accept($application, array_values($request->input('fetched')));

        return SectionResponse::success('Host keys saved. Later deployments accept only these keys.');
    }

    private function removeGitHttpsCredential(Application $application): JsonResponse
    {
        SaveApplicationSource::removeHttpsCredential($application);

        return SectionResponse::success('HTTPS credentials removed.');
    }

    private function changeSource(Application $application, Request $request): JsonResponse
    {
        $this->authorize('useTeamCredentials', $application);
        $request->validate(['sourceId' => ['required', 'integer'], 'sourceType' => ['required', 'string']]);
        ChangeApplicationSource::run($application, $request->integer('sourceId'), (string) $request->input('sourceType'));

        return SectionResponse::success('Source updated!');
    }

    /**
     * Livewire syncData(true): validates the properties, then saves.
     *
     * @param  array<string, mixed>  $values
     */
    private function persist(Application $application, array $values, ?string $loadedKnownHosts): void
    {
        $this->rethrowKnownHostsErrors(fn () => validator($values, SaveApplicationSource::rules())->validate());
        SaveApplicationSource::run($application, $values, $loadedKnownHosts, filled($application->git_https_password));
    }

    /**
     * Errors that contain gitSshKnownHosts show under the fields; the others are toasts (handleError()).
     */
    private function rethrowKnownHostsErrors(callable $callback): void
    {
        try {
            $callback();
        } catch (ValidationException $e) {
            if (array_key_exists('gitSshKnownHosts', $e->errors())) {
                $e->errorBag('fields');
            }
            throw $e;
        }
    }

    /**
     * @return array{gitRepository: mixed, gitBranch: mixed, gitCommitSha: mixed, gitSshKnownHosts: mixed, gitHttpsUsername: mixed, gitHttpsPassword: mixed, privateKeyName: null}
     */
    private function form(Request $request): array
    {
        $values = [];
        foreach (['gitRepository', 'gitBranch', 'gitCommitSha', 'gitSshKnownHosts', 'gitHttpsUsername', 'gitHttpsPassword'] as $field) {
            $value = $request->input($field);
            if ($value !== null && ! is_scalar($value)) {
                throw ValidationException::withMessages([$field => 'The field must be a string.'])->errorBag('fields');
            }
            $values[$field] = is_scalar($value) ? (string) $value : $value;
        }
        $values['privateKeyName'] = null;

        return $values;
    }
}
