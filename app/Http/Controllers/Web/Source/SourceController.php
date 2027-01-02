<?php

namespace App\Http\Controllers\Web\Source;

use App\Actions\Source\CreateGiteaApp;
use App\Actions\Source\CreateGithubApp;
use App\Actions\Source\CreateGitlabApp;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Source\Concerns\FlashesSessionMessages;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\UniqueConstraintViolationException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Inertia\Inertia;
use Inertia\Response;
use RuntimeException;
use Throwable;

/**
 * The Svelte (Inertia) version of the Sources page (Livewire\Source\Index, source/all.blade.php) and of its
 * "New source" dialogs (Livewire\Source\{Github,Gitlab,Gitea}\Create). A create answers with JSON `{redirect}`,
 * `{errors, values}` (validation, shown under the fields), or `{toast}` (the Livewire `error` event).
 */
class SourceController extends Controller
{
    use FlashesSessionMessages;

    /** @var array<string, array{model: class-string<Model>, action: class-string, route: string, parameter: string}> */
    private const PROVIDERS = [
        'github' => ['model' => GithubApp::class, 'action' => CreateGithubApp::class, 'route' => 'source.github.show', 'parameter' => 'github_app_uuid'],
        'gitlab' => ['model' => GitlabApp::class, 'action' => CreateGitlabApp::class, 'route' => 'source.gitlab.show', 'parameter' => 'gitlab_app_uuid'],
        'gitea' => ['model' => GiteaApp::class, 'action' => CreateGiteaApp::class, 'route' => 'source.gitea.show', 'parameter' => 'gitea_app_uuid'],
    ];

    public function index(Request $request): Response
    {
        $sources = currentTeam()->sources();
        $canCreate = Gate::allows('createAnyResource');
        $this->flashSessionMessages();

        return Inertia::render('Source/Index', [
            'title' => 'Sources | Coolify',
            'sources' => $sources->map(function (Model $source): array {
                $provider = match ($source::class) {
                    GithubApp::class => 'github',
                    GiteaApp::class => 'gitea',
                    default => 'gitlab',
                };

                return [
                    'key' => $provider.'-'.$source->getKey(),
                    'provider' => $provider,
                    'name' => (string) $source->name,
                    'organization' => match ($provider) {
                        'github' => $source->accountName(),
                        'gitlab' => $source->group_name,
                        default => $source->organization,
                    },
                    'isConnected' => $source->isConnected(),
                    'url' => route(self::PROVIDERS[$provider]['route'], [self::PROVIDERS[$provider]['parameter'] => $source->uuid], absolute: false),
                ];
            })->values(),
            'create' => $canCreate ? $this->createForms($request) : null,
        ]);
    }

    /**
     * Livewire create{GitHub,GitLab,Gitea}App(): the same authorization, team guard, normalization, validation, and
     * redirect to the new source.
     */
    public function store(Request $request, string $provider): JsonResponse
    {
        $config = self::PROVIDERS[$provider];
        $action = $config['action'];

        try {
            $this->authorize('create', $config['model']);

            // CreatesInMountedTeam: the form stays on the team that it was opened for.
            $teamId = currentTeam()?->id;
            if ($teamId === null || (int) $request->input('teamId') !== $teamId) {
                throw new RuntimeException('You switched to another team after this page was opened. Nothing was created. Reload the page and try again.');
            }

            $values = $action::normalize($this->followHtmlUrl($request, $provider, [...array_fill_keys($action::FIELDS, null), ...$request->only($action::FIELDS)]));
            $validator = $provider === 'github'
                ? Validator::make($values, CreateGithubApp::rules((bool) ($values['use_for_github_runners'] ?? false)), CreateGithubApp::messages())
                : Validator::make($values, $action::rules());
            if ($validator->fails()) {
                return response()->json([
                    'errors' => collect($validator->errors()->messages())->map(fn (array $messages): string => $messages[0]),
                    'values' => array_intersect_key($values, array_flip(['organization', 'html_url', 'api_url'])),
                ], 422);
            }

            $source = $action::run($values, $teamId);
        } catch (Throwable $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($this->errorMessage($e))]], $e instanceof AuthorizationException ? 403 : 400);
        }

        $parameters = [$config['parameter'] => $source->uuid];
        if ($provider === 'github') {
            $parameters['previews'] = (int) (bool) $values['use_for_pull_request_previews'];
            $parameters['deployments'] = (int) (bool) $values['use_for_github_deployments'];
            $parameters['runners'] = (int) (bool) $values['use_for_github_runners'];
        }

        return response()->json(['redirect' => route($config['route'], $parameters, absolute: false)]);
    }

    /**
     * The defaults of the create forms (Livewire mount()), and what each form may show. The "New GitHub app" dialog
     * of the global search (Web\SearchController::createForm()) uses the GitHub form.
     *
     * @return array<string, mixed>
     */
    public function createForms(Request $request): array
    {
        $user = $request->user();
        $name = fn (): string => substr(generate_random_name(), 0, 30);
        $form = fn (string $provider, array $values, bool $showsSystemWide): array => [
            'url' => route('source.create', ['provider' => $provider], absolute: false),
            'canCreate' => $user->can('create', self::PROVIDERS[$provider]['model']),
            'showsSystemWide' => $showsSystemWide,
            'values' => ['name' => $name(), ...$values, 'custom_user' => 'git', 'custom_port' => 22, 'is_system_wide' => false],
        ];

        return [
            'teamId' => currentTeam()->id,
            'github' => $form('github', [
                'organization' => '',
                'html_url' => 'https://github.com',
                'api_url' => 'https://api.github.com',
                'use_for_pull_request_previews' => true,
                'use_for_github_deployments' => true,
                'use_for_github_runners' => false,
            ], ! isCloud() && $user->can('makeSystemWide', GithubApp::class)),
            'gitlab' => $form('gitlab', [
                'group_name' => '',
                'html_url' => 'https://gitlab.com',
                'api_url' => 'https://gitlab.com/api/v4',
            ], ! isCloud() && $user->can('makeSystemWide', GitlabApp::class)),
            'gitea' => [
                ...$form('gitea', [
                    'organization' => '',
                    'html_url' => CreateGiteaApp::HOSTED_PROVIDERS['gitea.com'],
                    'api_url' => CreateGiteaApp::apiUrlFromHtmlUrl(CreateGiteaApp::HOSTED_PROVIDERS['gitea.com']),
                ], ! isCloud()),
                'hostedProviders' => collect(CreateGiteaApp::HOSTED_PROVIDERS)
                    ->map(fn (string $url): array => ['html_url' => $url, 'api_url' => CreateGiteaApp::apiUrlFromHtmlUrl($url)]),
            ],
        ];
    }

    /**
     * Livewire updatingHtmlUrl() / updatedHtmlUrl(): a changed HTML URL also changes the API URL when the API URL
     * still is the one that follows from the previous HTML URL (or empty) and the user did not change it. `previous`
     * holds the values that the server last saw (the defaults, or the values of the last failed submit).
     *
     * @param  array<string, mixed>  $values
     * @return array<string, mixed>
     */
    private function followHtmlUrl(Request $request, string $provider, array $values): array
    {
        $htmlUrl = $values['html_url'] ?? null;
        $apiUrl = $values['api_url'] ?? null;
        $previousHtmlUrl = $request->input('previous.html_url');
        $previousApiUrl = $request->input('previous.api_url');
        if (! is_string($htmlUrl) || ! is_string($previousHtmlUrl) || $htmlUrl === $previousHtmlUrl || $apiUrl !== $previousApiUrl) {
            return $values;
        }

        $derive = fn (string $url): string => match ($provider) {
            'github' => githubApiUrlFromHtmlUrlOrNull($url) ?? '',
            'gitlab' => CreateGitlabApp::apiUrlFromHtmlUrl($url),
            default => CreateGiteaApp::apiUrlFromHtmlUrl($url),
        };
        if (blank($previousApiUrl) || $previousApiUrl === $derive($previousHtmlUrl)) {
            $values['api_url'] = $derive($htmlUrl);
        }

        return $values;
    }

    /**
     * The message of handleError() for the Livewire `error` event.
     */
    private function errorMessage(Throwable $e): string
    {
        return $e instanceof UniqueConstraintViolationException ? 'Duplicate entry found. Please use a different name.' : $e->getMessage();
    }
}
