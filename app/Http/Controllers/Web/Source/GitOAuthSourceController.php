<?php

namespace App\Http\Controllers\Web\Source;

use App\Actions\Source\DeleteGitSource;
use App\Actions\Source\SaveGiteaApp;
use App\Actions\Source\SaveGitlabApp;
use App\Actions\Source\TestGitOAuthSourceConnection;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Source\Concerns\FlashesSessionMessages;
use App\Models\Application;
use App\Models\GiteaApp;
use App\Models\GitlabApp;
use App\Models\PrivateKey;
use App\Support\GitSourceSetupState;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Inertia\Inertia;
use Inertia\Response;
use Throwable;

/**
 * The Svelte (Inertia) version of the GitLab and the Gitea / Forgejo source pages (Livewire\Source\Gitlab\Change,
 * Livewire\Source\Gitea\Change). The actions answer with JSON `{toast}` (the Livewire `success` / `error` events)
 * or `{redirect}`. Like the Livewire pages, a validation error is a toast.
 */
class GitOAuthSourceController extends Controller
{
    use FlashesSessionMessages;

    public function showGitlab(Request $request, string $gitlab_app_uuid): Response
    {
        return $this->show($request, $this->source('gitlab', $gitlab_app_uuid));
    }

    public function showGitea(Request $request, string $gitea_app_uuid): Response
    {
        return $this->show($request, $this->source('gitea', $gitea_app_uuid));
    }

    /**
     * Livewire submit(): the whole form, with the redirect URI of the selected endpoint.
     */
    public function save(Request $request): JsonResponse
    {
        [$kind, $source] = $this->fromRoute($request);

        return $this->submit($request, $kind, $source, $kind === 'gitlab' ? 'GitLab App updated.' : 'Gitea / Forgejo App updated.');
    }

    /**
     * Livewire instantSave() of the System wide checkbox: GitLab saves only the checkbox; Gitea saves the whole form.
     */
    public function systemWide(Request $request): JsonResponse
    {
        [$kind, $source] = $this->fromRoute($request);
        if ($kind === 'gitea') {
            return $this->submit($request, $kind, $source, 'Gitea / Forgejo App updated.');
        }

        $isSystemWide = $this->boolean($request, 'isSystemWide');
        try {
            $this->authorize('update', $source);
            $this->authorizeSystemWideChange($source, filter_var($isSystemWide, FILTER_VALIDATE_BOOL));
            Validator::make(['isSystemWide' => $isSystemWide], ['isSystemWide' => 'required|bool'])->validate();
            $source->is_system_wide = $isSystemWide;
            $source->save();
        } catch (Throwable $e) {
            return $this->toast('error', e($e->getMessage()));
        }

        return $this->toast('success', 'GitLab App updated.');
    }

    /**
     * Livewire persistRedirectUriFromEndpoint(): a change of the webhook endpoint saves the redirect URI when the
     * user may update the source. Answers `{redirectUri}`.
     */
    public function redirectUri(Request $request): JsonResponse
    {
        [$kind, $source] = $this->fromRoute($request);
        $request->validate([
            'webhook_endpoint' => ['nullable', 'string', 'max:2048'],
            'use_custom_webhook_endpoint' => ['nullable', 'boolean'],
            'custom_webhook_endpoint' => ['nullable', 'string', 'max:2048'],
        ]);
        $redirectUri = $this->redirectUriOf($kind, $request->all());
        if (filled($redirectUri) && Gate::allows('update', $source) && $source->redirect_uri !== $redirectUri) {
            $source->redirect_uri = $redirectUri;
            $source->save();
        }

        return response()->json(['redirectUri' => $redirectUri]);
    }

    public function reconnect(string $gitlab_app_uuid): JsonResponse
    {
        $source = $this->source('gitlab', $gitlab_app_uuid);
        $this->authorize('update', $source);

        return response()->json(['redirect' => gitlabAuthorizationUrl(
            $source->html_url,
            $source->client_id,
            $source->redirect_uri,
            GitlabApp::CLONE_SCOPE,
            GitSourceSetupState::gitlab($source, GitlabApp::CLONE_SCOPE, renewMainToken: true),
        )]);
    }

    /**
     * Livewire testConnection().
     */
    public function testConnection(Request $request): JsonResponse
    {
        [, $source] = $this->fromRoute($request);
        $this->authorize('update', $source);
        try {
            [$type, $message] = TestGitOAuthSourceConnection::run($source);
        } catch (Throwable $e) {
            return $this->toast('error', e($e->getMessage()));
        }

        return $this->toast($type, e($message));
    }

    /**
     * Livewire delete() (no password step). Answers in the contract of components/ui/ModalConfirmation.svelte.
     */
    public function destroy(Request $request): JsonResponse
    {
        [, $source] = $this->fromRoute($request);
        try {
            $this->authorize('delete', $source);
            $error = DeleteGitSource::run($source);
        } catch (Throwable $e) {
            return $this->toast('error', e($e->getMessage()));
        }
        if ($error !== null) {
            return $this->toast('error', $error);
        }

        return response()->json(['redirect' => route('source.all', absolute: false)]);
    }

    private function show(Request $request, GitlabApp|GiteaApp $source): Response
    {
        $kind = $source instanceof GitlabApp ? 'gitlab' : 'gitea';
        $user = $request->user();
        $canUpdate = Gate::allows('update', $source);
        $settings = instanceSettings();
        $parameters = ["{$kind}_app_uuid" => $source->uuid];
        $this->flashSessionMessages();

        // Livewire mount(): GitLab shows the instance IPs on cloud too; Gitea hides them there.
        $fqdn = $settings->fqdn;
        $ipv4 = null;
        $ipv6 = null;
        if ($kind === 'gitlab' || ! isCloud()) {
            if ($settings->public_ipv4) {
                $ipv4 = 'http://'.$settings->public_ipv4.':'.config('app.port');
            }
            if ($settings->public_ipv6) {
                $ipv6 = 'http://'.($kind === 'gitlab' ? formatHostForUrl($settings->public_ipv6) : $settings->public_ipv6).':'.config('app.port');
            }
        }
        $webhookEndpoint = isCloud() && ! isDev() ? config('app.url') : ($fqdn ?? $ipv4 ?? $ipv6 ?? config('app.url') ?? '');
        $useCustomWebhookEndpoint = false;
        $customWebhookEndpoint = '';
        // A saved redirect URI selects its endpoint again, or the custom mode for another base URL.
        $savedRedirect = $source->redirect_uri;
        if (filled($savedRedirect)) {
            $savedBase = rtrim(str($savedRedirect)->before("/webhooks/source/{$kind}/redirect")->toString(), '/');
            $known = collect([$fqdn, $ipv4, $ipv6, config('app.url')])->filter()->map(fn ($url) => rtrim((string) $url, '/'));
            if ($known->contains($savedBase)) {
                $webhookEndpoint = $savedBase;
            } elseif (! (isCloud() && ! isDev()) && filled($savedBase)) {
                $useCustomWebhookEndpoint = true;
                $customWebhookEndpoint = $savedBase;
            }
        }
        $endpoint = [
            'webhook_endpoint' => (string) $webhookEndpoint,
            'use_custom_webhook_endpoint' => $useCustomWebhookEndpoint,
            'custom_webhook_endpoint' => $customWebhookEndpoint,
        ];

        $form = [
            'name' => $source->name,
            'apiUrl' => $source->api_url,
            'htmlUrl' => $source->html_url,
            'customUser' => $source->custom_user,
            'customPort' => $source->custom_port,
            'clientId' => $source->client_id,
            // Livewire syncData(false): the secrets only for users who may update the source.
            'clientSecretInput' => $canUpdate ? $source->client_secret : null,
            ...($kind === 'gitlab'
                ? ['webhookToken' => $canUpdate ? $source->webhook_token : null, 'groupName' => $source->group_name]
                : ['webhookSecret' => $canUpdate ? $source->webhook_secret : null, 'organization' => $source->organization]),
            'isSystemWide' => (bool) $source->is_system_wide,
            'privateKeyId' => $source->private_key_id,
        ];

        return Inertia::render('Source/GitOAuth', [
            'title' => ($source->name ?: ($kind === 'gitlab' ? 'GitLab App' : 'Gitea / Forgejo App')).' | Sources | Coolify',
            'kind' => $kind,
            'source' => [
                'uuid' => $source->uuid,
                'name' => (string) $source->name,
                'isConnected' => $source->isConnected(),
                'hasCloneToken' => $source instanceof GitlabApp && $source->hasCloneToken(),
                'hasClientSecret' => filled($source->client_secret),
            ],
            'form' => $form,
            'endpoint' => $endpoint,
            'endpointOptions' => collect([$fqdn, $ipv4, $ipv6, config('app.url')])
                ->filter()
                ->unique()
                ->map(fn (string $url): array => ['value' => $url, 'label' => 'Use '.$url])
                ->values()
                ->all(),
            'redirectUri' => $this->redirectUriOf($kind, $endpoint),
            'oauthState' => $source instanceof GitlabApp ? GitSourceSetupState::gitlab($source, GitlabApp::CLONE_SCOPE) : GitSourceSetupState::gitea($source),
            'can' => [
                'view' => Gate::allows('view', $source),
                'update' => $canUpdate,
                'delete' => Gate::allows('delete', $source),
                'makeSystemWide' => $user->can('makeSystemWide', $kind === 'gitlab' ? GitlabApp::class : GiteaApp::class),
            ],
            'isCloud' => isCloud(),
            'showEndpointChoice' => ! isCloud() || isDev(),
            'privateKeys' => PrivateKey::ownedByCurrentTeamCached()
                ->map(fn (PrivateKey $privateKey): array => ['value' => $privateKey->id, 'label' => $privateKey->name])
                ->values()
                ->all(),
            'applications' => $source->applications()
                ->whereRelation('environment.project.team', 'id', currentTeam()->id)
                ->with('environment.project')
                ->get()
                ->sortBy('name', SORT_NATURAL)
                ->map(fn (Application $application): array => [
                    'project' => (string) data_get($application, 'environment.project.name'),
                    'environment' => (string) data_get($application, 'environment.name'),
                    'name' => (string) $application->name,
                    'repository' => gitUrlWithoutCredentials($application->git_repository).':'.$application->git_branch,
                    'href' => route('project.application.configuration', [
                        'project_uuid' => data_get($application, 'environment.project.uuid'),
                        'environment_uuid' => data_get($application, 'environment.uuid'),
                        'application_uuid' => data_get($application, 'uuid'),
                    ], absolute: false),
                ])
                ->values()
                ->all(),
            'urls' => [
                'save' => route("source.{$kind}.save", $parameters, absolute: false),
                'systemWide' => route("source.{$kind}.system-wide", $parameters, absolute: false),
                'redirectUri' => route("source.{$kind}.redirect-uri", $parameters, absolute: false),
                'reconnect' => $kind === 'gitlab' ? route('source.gitlab.reconnect', $parameters, absolute: false) : null,
                'testConnection' => route("source.{$kind}.test-connection", $parameters, absolute: false),
                'delete' => route("source.{$kind}.delete", $parameters, absolute: false),
            ],
        ]);
    }

    private function submit(Request $request, string $kind, GitlabApp|GiteaApp $source, string $success): JsonResponse
    {
        $action = $kind === 'gitlab' ? SaveGitlabApp::class : SaveGiteaApp::class;
        $values = $this->input($request, $action::FIELDS);
        $endpoint = [
            'webhook_endpoint' => $this->string($request, 'webhook_endpoint') ?? '',
            'use_custom_webhook_endpoint' => $this->boolean($request, 'use_custom_webhook_endpoint'),
            'custom_webhook_endpoint' => $this->string($request, 'custom_webhook_endpoint') ?? '',
        ];
        try {
            $this->authorize('update', $source);
            $this->authorizeSystemWideChange($source, filter_var($values['isSystemWide'], FILTER_VALIDATE_BOOL));
            Validator::make([...$values, ...$endpoint], [
                ...$action::rules($source),
                'webhook_endpoint' => ['required', 'string', 'url'],
                'custom_webhook_endpoint' => ['nullable', 'string', 'url'],
                'use_custom_webhook_endpoint' => ['required', 'bool'],
            ])->validate();
            $action::run($source, $values, $this->redirectUriOf($kind, $endpoint));
        } catch (Throwable $e) {
            return $this->toast('error', e($e->getMessage()));
        }

        return $this->toast('success', $success);
    }

    private function authorizeSystemWideChange(GitlabApp|GiteaApp $source, bool $isSystemWide): void
    {
        if ($isSystemWide && ! $source->is_system_wide) {
            $this->authorize('makeSystemWide', $source::class);
        }
    }

    /**
     * Livewire refreshRedirectUri(): the redirect URI of the selected or the custom endpoint.
     *
     * @param  array<string, mixed>  $endpoint
     */
    private function redirectUriOf(string $kind, array $endpoint): string
    {
        $custom = is_string($endpoint['custom_webhook_endpoint'] ?? null) ? $endpoint['custom_webhook_endpoint'] : '';
        $base = filter_var($endpoint['use_custom_webhook_endpoint'] ?? false, FILTER_VALIDATE_BOOL) && filled($custom)
            ? rtrim($custom, '/')
            : rtrim((is_string($endpoint['webhook_endpoint'] ?? null) && $endpoint['webhook_endpoint'] !== '' ? $endpoint['webhook_endpoint'] : (config('app.url') ?? '')), '/');

        return $base === '' ? '' : $base."/webhooks/source/{$kind}/redirect";
    }

    /**
     * Livewire mount(): the team's source or a system-wide one.
     */
    private function source(string $kind, string $uuid): GitlabApp|GiteaApp
    {
        $model = $kind === 'gitlab' ? GitlabApp::class : GiteaApp::class;

        return $model::query()
            ->where(fn ($query) => $query->where('team_id', currentTeam()->id)->orWhere('is_system_wide', true))
            ->whereUuid($uuid)
            ->firstOrFail();
    }

    /**
     * @return array{0: 'gitlab'|'gitea', 1: GitlabApp|GiteaApp}
     */
    private function fromRoute(Request $request): array
    {
        $kind = str_starts_with((string) $request->route()?->getName(), 'source.gitlab.') ? 'gitlab' : 'gitea';

        return [$kind, $this->source($kind, (string) $request->route("{$kind}_app_uuid"))];
    }

    /**
     * The form values, typed like the Livewire properties.
     *
     * @param  list<string>  $fields
     * @return array<string, mixed>
     */
    private function input(Request $request, array $fields): array
    {
        $values = [];
        foreach ($fields as $field) {
            $values[$field] = match ($field) {
                'customPort', 'privateKeyId' => is_numeric($request->input($field)) ? (int) $request->input($field) : $this->string($request, $field),
                'isSystemWide' => $this->boolean($request, $field),
                default => $this->string($request, $field),
            };
        }

        return $values;
    }

    private function string(Request $request, string $key): ?string
    {
        $value = $request->input($key);

        return is_scalar($value) && $value !== '' ? (string) $value : null;
    }

    private function boolean(Request $request, string $key): mixed
    {
        $value = $request->input($key);

        return is_bool($value) ? $value : $this->string($request, $key);
    }

    private function toast(string $type, string $description): JsonResponse
    {
        return response()->json(['toast' => ['type' => $type, 'title' => ucfirst($type), 'description' => $description]]);
    }
}
