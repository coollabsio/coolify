<?php

namespace App\Http\Controllers\Web\Project;

use App\Actions\Application\CreateStaticArchiveApplication;
use App\Actions\Project\NewResource\BrowseGitApp;
use App\Actions\Project\NewResource\CreateComposeService;
use App\Actions\Project\NewResource\CreateDockerfileApplication;
use App\Actions\Project\NewResource\CreateDockerImageApplication;
use App\Actions\Project\NewResource\CreatePendingResource;
use App\Actions\Project\NewResource\LoadResourceCatalog;
use App\Actions\Project\NewResource\PersistNewApplication;
use App\Actions\Project\NewResource\RepositoryConfigFile;
use App\Actions\Project\NewResource\ResolveGitRepository;
use App\Actions\Project\NewResource\ScanRepository;
use App\Data\RepositoryDetectionResult;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Source\SourceController;
use App\Livewire\Project\Resource\Create as LivewireResourceCreate;
use App\Models\Application;
use App\Models\Environment;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use App\Rules\DockerImageFormat;
use App\Rules\ValidGitBranch;
use App\Rules\ValidGitRepositoryUrl;
use App\Services\ProjectConfig\ConfigPlanView;
use App\Services\UploadStorageService;
use App\Support\InertiaPrefetch;
use App\Support\ProjectBreadcrumbs;
use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Database\UniqueConstraintViolationException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;
use Symfony\Component\HttpFoundation\Response as SymfonyResponse;

/**
 * The Svelte (Inertia) version of the "New resource" page (Livewire\Project\Resource\Create) and every form that it
 * embeds (Livewire\Project\New\*): the resource picker with the server and destination steps, the confirmation of a
 * database or one-click service, and the application forms (public repository, GitHub / GitLab / Gitea App, deploy
 * key, Dockerfile, Docker Compose, Docker image).
 *
 * The Livewire components keep their form state on the server. Here the page keeps it in the browser, and each
 * endpoint checks again what the Livewire component checks for the same step: the project and environment of the
 * session team, `create` on the environment, the destination of the session team on a server that the user may
 * place resources on (find_resource_destination_for_current_team()), and useTeamCredentials for Apps and keys.
 * The JSON endpoints answer {redirect}, a 422 {toast} for an error that Livewire shows as an error toast, or a 422
 * {errors} for the field errors of the Livewire form.
 */
class ResourceCreateController extends Controller
{
    /** The application forms that Livewire\Project\Resource\Create embeds for ?type=. */
    private const FLOWS = ['public', 'private-gh-app', 'private-gitlab-app', 'private-gitea-app', 'private-deploy-key', 'dockerfile', 'docker-compose-empty', 'docker-image', 'static-archive'];

    /** Livewire\Project\New\Select::DATABASE_IMAGE_STEPS. */
    private const DATABASE_IMAGE_STEPS = [
        'postgresql' => 'select-postgresql-type',
        'redis' => 'select-redis-type',
    ];

    /**
     * Same as Livewire Create::mount() and, for the picker, Select::mount() and Select::loadServers().
     */
    public function show(Request $request, string $project_uuid, string $environment_uuid): Response|SymfonyResponse
    {
        $type = str($this->queryString($request, 'type'));
        $destinationUuid = $this->queryString($request, 'destination');
        $databaseImage = $this->queryString($request, 'database_image');
        if (InertiaPrefetch::requested($request) && session()->has(LivewireResourceCreate::CHOSEN_CREATION_SESSION_KEY)) {
            return InertiaPrefetch::loadInFull($request);
        }
        $chosenCreation = session()->pull(LivewireResourceCreate::CHOSEN_CREATION_SESSION_KEY);
        if (filled($databaseImage) && Validator::make(['database_image' => $databaseImage], ['database_image' => new DockerImageFormat])->fails()) {
            abort(422, 'The database image format is invalid.');
        }

        $project = currentTeam()->load(['projects'])->projects->where('uuid', $project_uuid)->first();
        if (! $project) {
            return redirect()->route('dashboard');
        }
        $environment = $project->load(['environments'])->environments->where('uuid', $environment_uuid)->first();
        if (! $environment) {
            return redirect()->route('dashboard');
        }
        $this->authorize('createAnyResource', [$environment]);

        $props = [
            'title' => str($project->name)->limit(10).' > New | Coolify',
            'breadcrumbs' => ProjectBreadcrumbs::forEnvironment($project, $environment),
            'urls' => $this->urls($project, $environment),
            'texts' => [
                'repositoryUrlHelper' => [
                    'labels' => [
                        'examples' => __('repository.url.examples'),
                        'public' => __('repository.url.public'),
                        'private' => __('repository.url.private'),
                        'branch' => __('repository.url.branch'),
                    ],
                    'examples' => ResolveGitRepository::URL_EXAMPLES,
                ],
                'nixpacksDeprecated' => (string) config('deprecations.nixpacks'),
            ],
            'mode' => 'select',
        ];

        if ($destinationUuid !== null) {
            $destination = find_resource_destination_for_current_team($destinationUuid);
            if (! $destination) {
                return redirect()->route('dashboard');
            }
            $pending = $this->pendingType($type->value(), $databaseImage);
            if ($pending === false) {
                // PostgreSQL and Redis need an image first: the picker opens on the image step.
                return $this->renderSelect($request, $project, $environment, $props);
            }
            if ($pending !== null) {
                return Inertia::render('Project/Resource/Create', [
                    ...$props,
                    'mode' => 'pending',
                    'pending' => [
                        'type' => $pending,
                        'destination' => $destinationUuid,
                        'databaseImage' => $databaseImage,
                        'createOnLoad' => $chosenCreation === LivewireResourceCreate::creationKey([
                            'project_uuid' => $project->uuid,
                            'environment_uuid' => $environment->uuid,
                            'type' => $pending,
                            'destination' => $destinationUuid,
                            'database_image' => $databaseImage,
                        ]),
                        ...CreatePendingResource::describe($pending),
                    ],
                ]);
            }
            if (in_array($type->value(), self::FLOWS, true)) {
                return Inertia::render('Project/Resource/Create', [
                    ...$props,
                    'mode' => $type->value(),
                    'destination' => $destinationUuid,
                    'flow' => $this->flowProps($request, $type->value()),
                ]);
            }
        }

        return $this->renderSelect($request, $project, $environment, $props);
    }

    /**
     * The "Create" button of the confirmation (Livewire Create::createResource()). The type, destination, and image come
     * from the page URL; they are checked like Create::mount() checks them.
     */
    public function store(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        $validated = $request->validate([
            'type' => ['required', 'string', 'max:255'],
            'destination' => ['required', 'string', 'max:255'],
            'database_image' => ['nullable', 'string', 'max:255', new DockerImageFormat],
        ]);
        [$project, $environment] = $this->projectAndEnvironment($project_uuid, $environment_uuid);
        $this->authorize('createAnyResource', [$environment]);
        $destination = find_resource_destination_for_current_team($validated['destination']);
        abort_unless($destination, 404);
        $pending = $this->pendingType($validated['type'], $validated['database_image'] ?? null);
        abort_unless(is_string($pending), 422);

        return response()->json(['redirect' => CreatePendingResource::run($pending, $project, $environment, $destination, $validated['database_image'] ?? null)]);
    }

    /**
     * The end of the server and destination steps of the picker (Select::whatToDoNext() and setDatabaseImage()): checks
     * the server against the list that Select::setType() offers for the type, then remembers the choice so that the
     * creation page creates a database or service at once.
     */
    public function choose(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        $validated = $request->validate([
            'type' => ['required', 'string', 'max:255'],
            'server_id' => ['required', 'integer', 'min:0'],
            'destination' => ['required', 'string', 'max:255'],
            'database_image' => ['nullable', 'string', 'max:255', new DockerImageFormat],
        ]);
        [$project, $environment] = $this->projectAndEnvironment($project_uuid, $environment_uuid);
        $this->authorize('createAnyResource', [$environment]);

        $type = $validated['type'];
        if (! str($type)->startsWith('one-click-service-')) {
            $type = str($type)->lower()->slug()->value();
        }
        $server = $this->selectableServers($type)->firstWhere('id', (int) $validated['server_id']);
        abort_unless($server instanceof Server, 404);
        abort_unless($this->findDestination($server, $validated['destination']), 404);
        if (isset(self::DATABASE_IMAGE_STEPS[$type]) && blank($validated['database_image'] ?? null)) {
            abort(422);
        }

        $parameters = [
            'project_uuid' => $project->uuid,
            'environment_uuid' => $environment->uuid,
            'type' => $type,
            'destination' => $validated['destination'],
            'server_id' => $server->id,
        ];
        if (isset(self::DATABASE_IMAGE_STEPS[$type])) {
            $parameters['database_image'] = $validated['database_image'];
        }
        LivewireResourceCreate::rememberChosenCreation($parameters);

        return response()->json(['redirect' => route('project.resource.create', $parameters, absolute: false)]);
    }

    /**
     * "Check repository" of the public repository form (PublicGitRepository::loadBranch()). Like Livewire, the client
     * runs the Smart Scan of a found branch in its own request (scan()), so the branch shows at once and the scan
     * shows its loading state.
     */
    public function checkPublicRepository(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        // The environment of the page, like Livewire Create::mount(): the check calls the Git host and scans on a server.
        [, $environment] = $this->projectAndEnvironment($project_uuid, $environment_uuid);
        $this->authorize('createAnyResource', [$environment]);
        $validated = $request->validate([
            'repository_url' => ['present', 'nullable', 'string', 'max:2048'],
            'rate_limit_remaining' => ['nullable', 'integer'],
            'rate_limit_reset' => ['nullable'],
            'git_branch' => ['nullable', 'string', 'max:2048'],
            'base_directory' => ['nullable', 'string', 'max:2048'],
            'selectedBranch' => ['nullable', 'string', 'max:2048'],
        ]);
        $state = [
            'repository_url' => (string) ($validated['repository_url'] ?? ''),
            'rate_limit_remaining' => (int) ($validated['rate_limit_remaining'] ?? 0),
            'rate_limit_reset' => is_scalar($validated['rate_limit_reset'] ?? null) ? $validated['rate_limit_reset'] : 0,
            'git_branch' => $validated['git_branch'] ?? 'main',
            'base_directory' => $validated['base_directory'] ?? '/',
            'branchFound' => false,
            'selectedBranch' => $validated['selectedBranch'] ?? 'main',
            'git_source' => 'other',
            'git_host' => null,
            'git_repository' => null,
        ];
        ['state' => $state, 'error' => $error] = ResolveGitRepository::make()->loadPublicBranch($state);
        $answer = ['state' => [
            ...collect($state)->except(['git_source', 'git_host'])->all(),
            'git_source' => $state['git_source'] instanceof GithubApp ? 'github' : 'other',
        ]];
        if ($error) {
            return $this->errorToast($error, $answer);
        }

        return response()->json($answer);
    }

    /**
     * "Scan repository" / "Scan again" of the Smart Scan list (HasRepositoryDetection::detectRepository()).
     */
    public function scan(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        [$validated, $application] = $this->scanTarget($request, $project_uuid, $environment_uuid);

        return response()->json(['detection' => $this->detect($request, $project_uuid, $environment_uuid, $application, $validated['base_directory'] ?? '/')]);
    }

    /**
     * The plan of coolify.json that Smart Scan found (HasRepositoryDetection::previewConfigFile()), with the rights of
     * the user for the main button and the plan values. Nothing is saved.
     */
    public function configPlan(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        [$validated, $application, $environment] = $this->scanTarget($request, $project_uuid, $environment_uuid, [
            'config_file' => ['required', 'string', 'max:2048'],
            'config_source' => ['required', 'string', 'in:template,file'],
        ]);
        $this->authorize('create', [Application::class, $environment]);
        $user = $request->user();
        $canLink = RepositoryConfigFile::canLink($user, $environment);
        try {
            $data = RepositoryConfigFile::linkData($application(), $validated['base_directory'] ?? '/', $validated['config_file']);
            ['plan' => $plan, 'error' => $error] = RepositoryConfigFile::plan($user, $environment, $this->stringInput($request, 'destination'), $data, $validated['config_source']);
        } catch (\Throwable $e) {
            [$plan, $error] = [null, RepositoryConfigFile::planErrorMessage($e)];
        }

        return response()->json([
            'plan' => $plan === null ? null : [
                'commit' => $plan['commit'] ?? null,
                'link' => $plan['link'],
                'errors' => array_values($plan['errors'] ?? []),
                // ConfigPlanView::withoutValues(): only a team admin sees the values (x-project-config.plan-groups).
                'groups' => ConfigPlanView::groups($canLink ? ($plan['changes'] ?? []) : ConfigPlanView::withoutValues(['changes' => $plan['changes'] ?? []])['changes']),
            ],
            'error' => $error,
            'canCreate' => RepositoryConfigFile::canCreate($user, $environment, $validated['config_source']),
            'canLink' => $canLink,
        ]);
    }

    /**
     * "Create resources" with coolify.json (HasRepositoryDetection::useConfigTemplate() and useConfigFile()).
     */
    public function configCreate(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        [$validated, $application, $environment] = $this->scanTarget($request, $project_uuid, $environment_uuid, [
            'config_file' => ['required', 'string', 'max:2048'],
            'config_source' => ['required', 'string', 'in:template,file'],
            'commit' => ['nullable', 'string', 'regex:/^[0-9a-f]{40,64}$/'],
        ]);
        $user = $request->user();
        $destination = $this->stringInput($request, 'destination');
        try {
            $data = RepositoryConfigFile::linkData($application(), $validated['base_directory'] ?? '/', $validated['config_file']);
            if ($validated['config_source'] === 'template') {
                [$route, $parameters] = RepositoryConfigFile::createdRoute($environment, RepositoryConfigFile::createFromTemplate($user, $environment, $destination, $data, $validated['commit'] ?? null));

                return response()->json(['redirect' => route($route, $parameters)]);
            }
            RepositoryConfigFile::link($user, $environment, $destination, $data);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return response()->json(['redirect' => route('project.environment.configuration', [
            'project_uuid' => $environment->project->uuid,
            'environment_uuid' => $environment->uuid,
        ])]);
    }

    /**
     * The repository of a Smart Scan request: the validated input and the unsaved application to scan, in the
     * environment of the session team after createAnyResource. A deploy key needs the same access as submit().
     *
     * @param  array<string, mixed>  $rules
     * @return array{0: array<string, mixed>, 1: \Closure(): Application, 2: Environment}
     */
    private function scanTarget(Request $request, string $project_uuid, string $environment_uuid, array $rules = []): array
    {
        [, $environment] = $this->projectAndEnvironment($project_uuid, $environment_uuid);
        $this->authorize('createAnyResource', [$environment]);
        $validated = $request->validate([
            'flow' => ['required', 'string', 'in:public,private-gh-app,private-deploy-key'],
            'base_directory' => ['nullable', 'string', 'max:2048'],
            'repository_url' => ['nullable', 'string', 'max:2048'],
            'git_branch' => ['nullable', 'string', 'max:2048'],
            'github_app_id' => ['nullable', 'integer'],
            'owner' => ['nullable', 'string', 'max:255'],
            'repository' => ['nullable', 'string', 'max:255'],
            'private_key_id' => ['nullable', 'integer'],
            ...$rules,
        ]);
        $branch = (string) ($validated['git_branch'] ?? '');
        if ($validated['flow'] === 'private-deploy-key') {
            // The scan clones with the deploy key, so it needs the same access as setPrivateKey() and submit().
            $this->authorize('useTeamCredentials');
            $privateKey = PrivateKey::ownedByCurrentTeam()->find((int) ($validated['private_key_id'] ?? 0));
            if ($privateKey instanceof PrivateKey) {
                $this->authorize('useAsDeployKey', $privateKey);
            }
        }

        $application = match ($validated['flow']) {
            'public' => function () use ($validated, $branch): Application {
                $state = ['repository_url' => (string) ($validated['repository_url'] ?? ''), 'git_source' => 'other'];
                ResolveGitRepository::make()->publicGitSource($state);

                return ScanRepository::unsavedApplication($state['git_repository'], $branch, $state['git_source'] instanceof GithubApp ? $state['git_source'] : null);
            },
            'private-gh-app' => fn (): Application => ScanRepository::unsavedApplication(
                str($validated['owner'] ?? '')->trim()->toString().'/'.str($validated['repository'] ?? '')->trim()->toString(),
                $branch,
                $this->githubApp((int) ($validated['github_app_id'] ?? 0)),
            ),
            'private-deploy-key' => function () use ($validated, $branch): Application {
                $source = ResolveGitRepository::make()->deployKeySource((string) ($validated['repository_url'] ?? ''));

                return ScanRepository::unsavedApplication(
                    $source['git_repository'],
                    $branch !== '' ? $branch : 'main',
                    $source['git_source'] instanceof GithubApp ? $source['git_source'] : null,
                    PrivateKey::ownedByCurrentTeam()->findOrFail((int) ($validated['private_key_id'] ?? 0)),
                );
            },
        };

        return [$validated, $application, $environment];
    }

    /**
     * The repositories of a GitHub, GitLab, or Gitea App (loadRepositories() of the private repository forms).
     */
    public function repositories(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        $validated = $request->validate([
            'provider' => ['required', 'string', 'in:github,gitlab,gitea'],
            'app_id' => ['required', 'integer'],
        ]);
        $this->projectAndEnvironment($project_uuid, $environment_uuid);
        $app = $this->gitApp($validated['provider'], (int) $validated['app_id']);

        try {
            if ($app instanceof GithubApp) {
                ['repositories' => $repositories] = BrowseGitApp::make()->githubRepositories($app);
            } else {
                $repositories = BrowseGitApp::make()->providerRepositories($app);
            }
        } catch (\Throwable $e) {
            return $app instanceof GithubApp ? $this->errorToast($e) : $this->toast($e->getMessage());
        }

        return response()->json(['repositories' => $repositories->map(fn ($repository): array => [
            'id' => data_get($repository, 'id'),
            'name' => data_get($repository, 'name'),
            'full_name' => data_get($repository, 'full_name'),
            'path_with_namespace' => data_get($repository, 'path_with_namespace'),
            'owner' => data_get($repository, 'owner.login'),
            'default_branch' => data_get($repository, 'default_branch'),
        ])->values()->all()]);
    }

    /**
     * The branches of a repository of an App (loadBranches() of the private repository forms). The GitHub App form then
     * runs the Smart Scan in its own request (scan()), as GithubPrivateRepository::loadBranches() does.
     */
    public function branches(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        $validated = $request->validate([
            'provider' => ['required', 'string', 'in:github,gitlab,gitea'],
            'app_id' => ['required', 'integer'],
            'repository_id' => ['nullable', 'integer'],
            'owner' => ['nullable', 'string', 'max:255', 'regex:/^[a-zA-Z0-9\-_]+$/'],
            'repository' => ['nullable', 'string', 'max:255', 'regex:/^[a-zA-Z0-9\-_\.]+$/'],
            'path' => ['nullable', 'string', 'max:1024'],
            'default_branch' => ['nullable', 'string', 'max:255'],
            'base_directory' => ['nullable', 'string', 'max:2048'],
        ]);
        $this->projectAndEnvironment($project_uuid, $environment_uuid);
        $app = $this->gitApp($validated['provider'], (int) $validated['app_id']);

        if ($app instanceof GithubApp && (blank($validated['owner'] ?? null) || blank($validated['repository'] ?? null))) {
            return response()->json(['errors' => ['selected_repository_id' => ['Select a repository first.']], 'toast' => $this->toastBody('Select a repository first.')], 422);
        }

        try {
            $branches = match (true) {
                $app instanceof GithubApp => BrowseGitApp::make()->githubBranches($app, $validated['owner'], $validated['repository']),
                $app instanceof GitlabApp => BrowseGitApp::make()->providerBranches($app, (int) ($validated['repository_id'] ?? 0)),
                default => BrowseGitApp::make()->providerBranches($app, (string) ($validated['path'] ?? '')),
            };
        } catch (\Throwable $e) {
            return $app instanceof GithubApp ? $this->errorToast($e) : $this->toast($e->getMessage());
        }

        $defaultBranch = $validated['default_branch'] ?? 'main';
        $selected = $branches->contains('name', $defaultBranch) ? $defaultBranch : data_get($branches, '0.name', 'main');

        return response()->json([
            'branches' => $branches->pluck('name')->filter(fn ($name) => is_string($name))->values()->all(),
            'selected' => $selected,
        ]);
    }

    /**
     * "Continue" / "Create application" / "Create service" of the application forms (submit() of each Livewire form).
     */
    public function storeApplication(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        $flow = $request->validate(['flow' => ['required', 'string', 'in:'.implode(',', self::FLOWS)]])['flow'];

        return match ($flow) {
            'public' => $this->storePublic($request, $project_uuid, $environment_uuid),
            'private-gh-app' => $this->storeGithub($request, $project_uuid, $environment_uuid),
            'private-gitlab-app', 'private-gitea-app' => $this->storeGitProvider($request, $project_uuid, $environment_uuid, $flow === 'private-gitlab-app' ? 'gitlab' : 'gitea'),
            'private-deploy-key' => $this->storeDeployKey($request, $project_uuid, $environment_uuid),
            'dockerfile' => $this->storeDockerfile($request, $project_uuid, $environment_uuid),
            'docker-image' => $this->storeDockerImage($request, $project_uuid, $environment_uuid),
            'docker-compose-empty' => $this->storeCompose($request, $project_uuid, $environment_uuid),
            'static-archive' => $this->storeStaticArchive($request, $project_uuid, $environment_uuid),
        };
    }

    /**
     * PublicGitRepository::submit(). The Git source and the repository come from the checked URL again.
     */
    private function storePublic(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        try {
            $input = $this->applicationInput($request, ['repository_url', 'git_branch', 'isStatic']);
            Validator::make($input, [
                'repository_url' => ['required', 'string', new ValidGitRepositoryUrl],
                'port' => 'required|numeric',
                'isStatic' => 'required|boolean',
                'publish_directory' => ValidationPatterns::directoryPathRules(),
                'build_pack' => 'required|string',
                'base_directory' => ValidationPatterns::directoryPathRules(),
                'docker_compose_location' => ValidationPatterns::filePathRules(),
                'git_branch' => ['required', 'string', new ValidGitBranch],
            ], [], [
                'repository_url' => 'repository',
                'port' => 'port',
                'isStatic' => 'static',
                'publish_directory' => 'publish directory',
                'build_pack' => 'build pack',
                'base_directory' => 'base directory',
                'docker_compose_location' => 'docker compose location',
            ])->validate();

            $state = ['repository_url' => $input['repository_url'], 'git_source' => 'other'];
            ResolveGitRepository::make()->publicGitSource($state);
            $gitSource = $state['git_source'];
            $gitRepository = $state['git_repository'];
            if ($gitSource === 'other') {
                $validator = validator(['git_repository' => $gitRepository], [
                    'git_repository' => ['required', 'string', new ValidGitRepositoryUrl],
                ]);
                if ($validator->fails()) {
                    throw new \RuntimeException('Invalid repository URL: '.$validator->errors()->first('git_repository'));
                }
            }

            [$project, $environment, $destination] = $this->target($request, $project_uuid, $environment_uuid);
            $this->authorize('create', [Application::class, $environment]);

            $applicationInit = [
                'name' => $gitSource === 'other' ? generate_random_name() : generate_application_name($gitRepository, $input['git_branch']),
                'git_repository' => $gitRepository,
                'git_branch' => $input['git_branch'],
                'ports_exposes' => $input['port'],
                'publish_directory' => $input['publish_directory'],
                'environment_id' => $environment->id,
                'destination_id' => $destination->id,
                'destination_type' => $destination->getMorphClass(),
                'build_pack' => $input['build_pack'],
                'base_directory' => $input['base_directory'],
            ];
            if ($gitSource instanceof GithubApp) {
                $applicationInit['source_id'] = $gitSource->id;
                $applicationInit['source_type'] = $gitSource->getMorphClass();
            }
            $applicationInit = $this->buildPackAttributes($applicationInit, $input);
            $application = PersistNewApplication::run($applicationInit, $destination->server, (bool) $input['isStatic'], null, $input['importVariables']);

            return $this->redirectToApplication($project, $environment, $application);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }
    }

    /**
     * GithubPrivateRepository::submit().
     */
    private function storeGithub(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        try {
            $input = $this->applicationInput($request, ['owner', 'repository', 'git_branch', 'is_static']);
            $validator = validator([
                'selected_repository_owner' => $input['owner'],
                'selected_repository_repo' => $input['repository'],
                'selected_branch_name' => $input['git_branch'],
                'docker_compose_location' => $input['docker_compose_location'],
                'base_directory' => $input['base_directory'],
                'publish_directory' => $input['publish_directory'],
            ], [
                'selected_repository_owner' => 'required|string|regex:/^[a-zA-Z0-9\-_]+$/',
                'selected_repository_repo' => 'required|string|regex:/^[a-zA-Z0-9\-_\.]+$/',
                'selected_branch_name' => ['required', 'string', new ValidGitBranch],
                'docker_compose_location' => ValidationPatterns::filePathRules(),
                'base_directory' => ValidationPatterns::directoryPathRules(),
                'publish_directory' => ValidationPatterns::directoryPathRules(),
            ]);
            if ($validator->fails()) {
                throw new \RuntimeException('Invalid repository data: '.$validator->errors()->first());
            }

            [$project, $environment, $destination] = $this->target($request, $project_uuid, $environment_uuid);
            $this->authorize('create', [Application::class, $environment]);
            $githubApp = $this->githubApp((int) $request->input('app_id'));
            $owner = (string) $input['owner'];
            $repository = (string) $input['repository'];
            $branch = (string) $input['git_branch'];

            $applicationInit = $this->buildPackAttributes([
                'name' => generate_application_name($owner.'/'.$repository, $branch),
                'repository_project_id' => (int) $request->input('repository_id'),
                'git_repository' => str($owner)->trim()->toString().'/'.str($repository)->trim()->toString(),
                'git_branch' => str($branch)->trim()->toString(),
                'build_pack' => $input['build_pack'],
                'ports_exposes' => $input['port'],
                'publish_directory' => $input['publish_directory'],
                'base_directory' => $input['base_directory'],
                'environment_id' => $environment->id,
                'destination_id' => $destination->id,
                'destination_type' => $destination->getMorphClass(),
                'source_id' => $githubApp->id,
                'source_type' => $githubApp->getMorphClass(),
            ], $input);
            $application = PersistNewApplication::run(
                $applicationInit,
                $destination->server,
                (bool) $input['is_static'],
                fn (Application $application): string => generate_application_name($owner.'/'.$repository, $branch, $application->uuid),
                $input['importVariables'],
            );

            return $this->redirectToApplication($project, $environment, $application);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }
    }

    /**
     * GitlabPrivateRepository::submit() and GiteaPrivateRepository::submit().
     */
    private function storeGitProvider(Request $request, string $project_uuid, string $environment_uuid, string $provider): JsonResponse
    {
        try {
            if ($provider === 'gitea') {
                $this->authorize('create', Application::class);
            }
            $input = $this->applicationInput($request, ['path', 'git_branch', 'is_static']);
            $validator = validator([
                'selected_repository_path' => $input['path'],
                'selected_branch_name' => $input['git_branch'],
                'docker_compose_location' => $input['docker_compose_location'],
                'base_directory' => $input['base_directory'],
                'publish_directory' => $input['publish_directory'],
            ], [
                'selected_repository_path' => 'required|string',
                'selected_branch_name' => ['required', 'string', new ValidGitBranch],
                'docker_compose_location' => ValidationPatterns::filePathRules(),
                'base_directory' => ValidationPatterns::directoryPathRules(),
                'publish_directory' => ValidationPatterns::directoryPathRules(),
            ]);
            if ($validator->fails()) {
                throw new \RuntimeException('Invalid repository data: '.$validator->errors()->first());
            }

            [$project, $environment, $destination] = $this->target($request, $project_uuid, $environment_uuid);
            if ($provider === 'gitlab') {
                $this->authorize('create', [Application::class, $environment]);
            }
            $app = $this->gitApp($provider, (int) $request->input('app_id'));
            $path = (string) $input['path'];
            $branch = (string) $input['git_branch'];

            $applicationInit = [
                'name' => generate_application_name($path, $branch),
                'repository_project_id' => (int) $request->input('repository_id'),
                'git_repository' => $path,
                'git_branch' => str($branch)->trim()->toString(),
                'build_pack' => $input['build_pack'],
                'ports_exposes' => $input['port'],
                'publish_directory' => $input['publish_directory'],
                'base_directory' => $input['base_directory'],
                'environment_id' => $environment->id,
                'destination_id' => $destination->id,
                'destination_type' => $destination->getMorphClass(),
                'source_id' => $app->id,
                'source_type' => $app->getMorphClass(),
            ];
            if ($input['build_pack'] === 'dockerfile' || $input['build_pack'] === 'dockerimage') {
                $applicationInit['health_check_enabled'] = false;
            }
            if ($input['build_pack'] === 'dockercompose') {
                $applicationInit['docker_compose_location'] = $input['docker_compose_location'];
            }
            $application = PersistNewApplication::run(
                $applicationInit,
                $destination->server,
                (bool) $input['is_static'],
                fn (Application $application): string => generate_application_name($path, $branch, $application->uuid),
            );

            return $this->redirectToApplication($project, $environment, $application);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }
    }

    /**
     * GithubPrivateRepositoryDeployKey::submit(). Its validation errors show under the fields.
     */
    private function storeDeployKey(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        $privateKey = PrivateKey::ownedByCurrentTeam()->findOrFail((int) $request->input('private_key_id'));
        $input = $this->applicationInput($request, ['repository_url', 'branch', 'is_static']);
        $invalid = $this->fieldErrors($input, [
            'repository_url' => ['required', 'string', new ValidGitRepositoryUrl],
            'branch' => ['required', 'string', new ValidGitBranch],
            'port' => 'required|numeric',
            'is_static' => 'required|boolean',
            'publish_directory' => ValidationPatterns::directoryPathRules(),
            'build_pack' => 'required|string',
            'base_directory' => ValidationPatterns::directoryPathRules(),
            'docker_compose_location' => ValidationPatterns::filePathRules(),
        ], [
            'repository_url' => 'Repository',
            'branch' => 'Branch',
            'port' => 'Port',
            'is_static' => 'Is static',
            'publish_directory' => 'Publish directory',
            'build_pack' => 'Build pack',
            'base_directory' => 'Base directory',
        ]);
        if ($invalid) {
            return $invalid;
        }

        try {
            [$project, $environment, $destination] = $this->target($request, $project_uuid, $environment_uuid);
            $source = ResolveGitRepository::make()->deployKeySource($input['repository_url']);
            $this->authorize('create', [Application::class, $environment]);
            $this->authorize('useTeamCredentials');
            $this->authorize('useAsDeployKey', $privateKey);

            $applicationInit = [
                'name' => generate_random_name(),
                'git_repository' => $source['git_repository'],
                'git_branch' => $input['branch'],
                'build_pack' => $input['build_pack'],
                'ports_exposes' => $input['port'],
                'publish_directory' => $input['publish_directory'],
                'environment_id' => $environment->id,
                'destination_id' => $destination->id,
                'destination_type' => $destination->getMorphClass(),
                'private_key_id' => $privateKey->id,
                'base_directory' => $input['base_directory'],
            ];
            if ($source['git_source'] instanceof GithubApp) {
                $applicationInit['source_id'] = $source['git_source']->id;
                $applicationInit['source_type'] = $source['git_source']->getMorphClass();
            }
            $applicationInit = $this->buildPackAttributes($applicationInit, $input);
            $application = PersistNewApplication::run(
                $applicationInit,
                $destination->server,
                (bool) $input['is_static'],
                fn (Application $application): string => generate_random_name($application->uuid),
                $input['importVariables'],
            );

            return $this->redirectToApplication($project, $environment, $application);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }
    }

    /**
     * SimpleDockerfile::submit().
     */
    private function storeDockerfile(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        $input = ['dockerfile' => $this->stringInput($request, 'dockerfile')];
        if ($invalid = $this->fieldErrors($input, ['dockerfile' => 'required'])) {
            return $invalid;
        }
        [$project, $environment, $destination] = $this->target($request, $project_uuid, $environment_uuid, abortWhenMissing: true);
        $this->authorize('create', [Application::class, $environment]);

        $application = CreateDockerfileApplication::run($input['dockerfile'], $environment, $destination);

        return $this->redirectToApplication($project, $environment, $application);
    }

    /**
     * DockerImage::submit(), after updatedImageName() of the deferred image name.
     */
    private function storeDockerImage(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        $input = CreateDockerImageApplication::splitReference(
            $this->stringInput($request, 'imageName'),
            $this->stringInput($request, 'imageTag'),
            $this->stringInput($request, 'imageSha256'),
        );
        $invalid = $this->fieldErrors($input, [
            'imageName' => ValidationPatterns::dockerImageNameRules(required: true),
            'imageTag' => ValidationPatterns::dockerImageTagRules(),
            'imageSha256' => ['nullable', 'string', 'regex:/^[a-f0-9]{64}$/i'],
        ], [], $input);
        if ($invalid) {
            return $invalid;
        }
        if ($input['imageTag'] && $input['imageSha256']) {
            return response()->json(['values' => $input, 'errors' => [
                'imageTag' => ['Provide either a tag or SHA256 digest, not both.'],
                'imageSha256' => ['Provide either a tag or SHA256 digest, not both.'],
            ]], 422);
        }
        [$project, $environment, $destination] = $this->target($request, $project_uuid, $environment_uuid, abortWhenMissing: true);
        $this->authorize('create', [Application::class, $environment]);

        $application = CreateDockerImageApplication::run($input['imageName'], $input['imageTag'], $input['imageSha256'], $environment, $destination);

        return $this->redirectToApplication($project, $environment, $application);
    }

    /**
     * StaticArchive::createFromUpload(): the archive that the upload zone staged, then the site and its deployment.
     */
    private function storeStaticArchive(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        [, $environment] = $this->projectAndEnvironment($project_uuid, $environment_uuid);
        $this->authorize('create', [Application::class, $environment]);
        try {
            $uploadId = $request->validate(['uploadId' => ['required', 'string', 'max:255']])['uploadId'];
            $destination = find_resource_destination_for_current_team($this->stringInput($request, 'destination'));
            if (! $destination) {
                throw new \Exception('Destination not found.');
            }

            return response()->json(['redirect' => CreateStaticArchiveApplication::run($request->user(), $environment, $destination, $uploadId)]);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }
    }

    /**
     * StaticArchive::prepareS3Upload(): a presigned URL for the archive of a new site.
     */
    public function prepareStaticArchiveUpload(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        [, $environment] = $this->projectAndEnvironment($project_uuid, $environment_uuid);
        $this->authorize('create', [Application::class, $environment]);
        try {
            return response()->json(CreateStaticArchiveApplication::prepareS3Upload($request->user(), $environment));
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }
    }

    /**
     * DockerCompose::submit(). Like Livewire, every failure (also a validation error) is an error toast.
     */
    private function storeCompose(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        try {
            $dockerComposeRaw = $this->stringInput($request, 'dockerComposeRaw');
            Validator::make(['dockerComposeRaw' => $dockerComposeRaw], ['dockerComposeRaw' => 'required'])->validate();
            CreateComposeService::validateCompose($dockerComposeRaw);

            [$project, $environment] = $this->projectAndEnvironment($project_uuid, $environment_uuid);
            $this->authorize('create', [Service::class, $environment]);
            $destination = find_resource_destination_for_current_team($this->stringInput($request, 'destination'));
            if (! $destination) {
                throw new \Exception('Destination not found.');
            }

            $service = CreateComposeService::run($dockerComposeRaw, '', $environment, $destination);

            return response()->json(['redirect' => route('project.service.configuration', [
                'service_uuid' => $service->uuid,
                'environment_uuid' => $environment->uuid,
                'project_uuid' => $project->uuid,
            ])]);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }
    }

    /**
     * @param  array<string, mixed>  $props
     */
    private function renderSelect(Request $request, Project $project, Environment $environment, array $props): Response
    {
        $user = $request->user();
        $servers = Server::isUsable()->get()->filter(fn (Server $server) => Gate::allows('placeResource', $server))->sortBy('name')->values();
        $buildServers = Server::isUsableBuildServer()->get()->sortBy('name')->values();

        return Inertia::render('Project/Resource/Create', [
            ...$props,
            'mode' => 'select',
            'select' => [
                'servers' => $servers->map(fn (Server $server): array => $this->serverOption($server))->all(),
                'buildServers' => $buildServers->map(fn (Server $server): array => [
                    'id' => $server->id,
                    'name' => $server->name,
                    'settingsUrl' => route('server.show', ['server_uuid' => $server->uuid], absolute: false),
                ])->all(),
                'onlyBuildServerAvailable' => $servers->isEmpty() && $buildServers->isNotEmpty(),
                'initialStep' => $this->initialImageStep($request),
            ],
            // Select::loadServices(), which the Livewire picker loads after its first render.
            'catalog' => Inertia::defer(fn (): array => $this->catalog()),
        ]);
    }

    /**
     * Select::mount(): a link from the global search to a PostgreSQL or Redis database opens on the image step.
     *
     * @return array{step: string, type: string, serverId: int, destination: string}|null
     */
    private function initialImageStep(Request $request): ?array
    {
        $queryType = $this->queryString($request, 'type');
        $queryServerId = $request->query('server_id');
        $queryDestination = $this->queryString($request, 'destination');
        $imageStep = self::DATABASE_IMAGE_STEPS[$queryType] ?? null;
        if (! $imageStep || $queryServerId === null || ! is_scalar($queryServerId) || ! $queryDestination) {
            return null;
        }
        $server = Server::isUsable()->whereKey($queryServerId)->first();
        if (! $server || ! Gate::allows('placeResource', $server) || ! $this->findDestination($server, $queryDestination)) {
            return null;
        }

        return ['step' => $imageStep, 'type' => $queryType, 'serverId' => $server->id, 'destination' => $queryDestination];
    }

    /**
     * The servers that Select::setType() offers for a type: databases, services, and Compose files only on servers
     * that are not part of a swarm and can host resources.
     */
    private function selectableServers(string $type): Collection
    {
        $servers = Server::isUsable()->get()->filter(fn (Server $server) => Gate::allows('placeResource', $server))->sortBy('name');
        $buildServers = Server::isUsableBuildServer()->get()->sortBy('name');
        if (in_array($type, DATABASE_TYPES, true) || str($type)->startsWith('one-click-service') || str($type)->startsWith('docker-compose-empty')) {
            return $servers->concat($buildServers)
                ->where('settings.is_swarm_worker', false)
                ->where('settings.is_swarm_manager', false)
                ->filter(fn (Server $server) => $server->canHostResources())
                ->values();
        }

        return $servers->values();
    }

    /**
     * @return array<string, mixed>
     */
    private function serverOption(Server $server): array
    {
        return [
            'id' => $server->id,
            'name' => $server->name,
            'description' => $server->description ?: $server->ip,
            'isSwarm' => $server->isSwarm(),
            'onlyStandalone' => ! data_get($server, 'settings.is_swarm_worker') && ! data_get($server, 'settings.is_swarm_manager') && $server->canHostResources(),
            'standaloneDockers' => $server->standaloneDockers->map(fn (StandaloneDocker $docker): array => ['uuid' => $docker->uuid, 'name' => $docker->name, 'network' => $docker->network])->values()->all(),
            'swarmDockers' => $server->swarmDockers->map(fn (SwarmDocker $docker): array => ['uuid' => $docker->uuid, 'name' => $docker->name])->values()->all(),
        ];
    }

    /**
     * The catalog without the Compose files and env files of the templates, which the picker does not show.
     *
     * @return array<string, mixed>
     */
    private function catalog(): array
    {
        $catalog = LoadResourceCatalog::run();
        $catalog['services'] = collect($catalog['services'])
            ->map(fn (array $service): array => collect($service)->except(['compose', 'envs'])->all())
            ->values()
            ->all();

        return $catalog;
    }

    /**
     * The defaults of the application forms (mount() of each Livewire form).
     *
     * @return array<string, mixed>
     */
    private function flowProps(Request $request, string $flow): array
    {
        // The "+ Add … App" modal embeds livewire:source.{github,gitlab,gitea}.create.
        $createSource = function (string $provider) use ($request): array {
            $forms = app(SourceController::class)->createForms($request);

            return ['teamId' => $forms['teamId'], 'form' => $forms[$provider]];
        };

        return match ($flow) {
            'public' => ['repositoryUrl' => isDev() ? 'https://github.com/coollabsio/coolify-examples/tree/main' : ''],
            'private-gh-app' => [
                'apps' => GithubApp::ownedByCurrentTeam()->where('is_public', false)->whereNotNull('app_id')->get()
                    ->map(fn (GithubApp $app): array => [
                        'id' => $app->id,
                        'name' => $app->name,
                        'htmlUrl' => $app->html_url,
                        'accountName' => $app->accountName(),
                        'installationUrl' => getInstallationPath($app),
                    ])->values()->all(),
                'sourcesUrl' => route('source.all', absolute: false),
                'createSource' => $createSource('github'),
            ],
            'private-gitlab-app' => [
                'apps' => GitlabApp::private()->select(['id', 'name', 'html_url'])->get()
                    ->map(fn (GitlabApp $app): array => ['id' => $app->id, 'name' => $app->name, 'htmlUrl' => $app->html_url])->values()->all(),
                'sourcesUrl' => route('source.all', absolute: false),
                'createSource' => $createSource('gitlab'),
            ],
            'private-gitea-app' => [
                'apps' => GiteaApp::private()->select(['id', 'name', 'html_url'])->get()
                    ->map(fn (GiteaApp $app): array => ['id' => $app->id, 'name' => $app->name, 'htmlUrl' => $app->html_url])->values()->all(),
                'sourcesUrl' => route('source.all', absolute: false),
                'createSource' => $createSource('gitea'),
            ],
            'private-deploy-key' => [
                'repositoryUrl' => isDev() ? 'https://github.com/coollabsio/coolify-examples/tree/main' : '',
                'privateKeys' => Gate::allows('useTeamCredentials')
                    ? PrivateKey::where('team_id', currentTeam()->id)
                        ->when(! isDev(), fn ($query) => $query->where('id', '!=', 0))
                        ->get()
                        ->filter(fn (PrivateKey $key): bool => Gate::allows('useAsDeployKey', $key))
                        ->map(fn (PrivateKey $key): array => ['id' => $key->id, 'name' => $key->name, 'description' => $key->description])
                        ->values()->all()
                    : [],
                'privateKeysUrl' => route('security.private-key.index', absolute: false),
            ],
            'dockerfile' => ['dockerfile' => isDev() ? "FROM nginx\nEXPOSE 80\nCMD [\"nginx\", \"-g\", \"daemon off;\"]\n" : ''],
            'static-archive' => ['toS3' => UploadStorageService::configuredStorage() !== null],
            'docker-compose-empty' => ['dockerComposeRaw' => isDev() ? (string) @file_get_contents(base_path('templates/test-database-detection.yaml')) : ''],
            default => [],
        };
    }

    /**
     * @return array<string, string>
     */
    private function urls(Project $project, Environment $environment): array
    {
        $parameters = ['project_uuid' => $project->uuid, 'environment_uuid' => $environment->uuid];

        return [
            'page' => route('project.resource.create', $parameters, absolute: false),
            'store' => route('project.resource.create.store', $parameters, absolute: false),
            'choose' => route('project.resource.create.choose', $parameters, absolute: false),
            'checkPublic' => route('project.resource.create.public', $parameters, absolute: false),
            'scan' => route('project.resource.create.scan', $parameters, absolute: false),
            'configPlan' => route('project.resource.create.config-plan', $parameters, absolute: false),
            'configCreate' => route('project.resource.create.config-create', $parameters, absolute: false),
            'repositories' => route('project.resource.create.repositories', $parameters, absolute: false),
            'branches' => route('project.resource.create.branches', $parameters, absolute: false),
            'storeApplication' => route('project.resource.create.application', $parameters, absolute: false),
            'staticArchiveUpload' => route('upload.static-archive', absolute: false),
            'staticArchivePrepareS3' => route('project.resource.create.static-archive.prepare-s3', $parameters, absolute: false),
            'canvas' => route('deploy-canvas', ['project' => $project->uuid, 'environment' => $environment->uuid], absolute: false),
            'servers' => route('server.index', absolute: false),
        ];
    }

    /**
     * The type that the confirmation creates (Create::mount()): a database or a one-click service with a Compose file.
     * False for PostgreSQL and Redis without an image (the picker asks for it), null for any other type.
     */
    private function pendingType(string $type, ?string $databaseImage): string|false|null
    {
        $isDatabase = in_array($type, DATABASE_TYPES);
        if ($isDatabase && in_array($type, ['postgresql', 'redis'], true) && ! $databaseImage) {
            return false;
        }
        $isOneClickService = false;
        if (! $isDatabase && str($type)->startsWith('one-click-service-')) {
            $services = get_service_templates();
            $oneClickServiceName = resolve_service_template_key(str($type)->after('one-click-service-')->value(), $services);
            $isOneClickService = filled(data_get($services, "$oneClickServiceName.compose"));
        }

        return $isDatabase || $isOneClickService ? $type : null;
    }

    /**
     * The Smart Scan of HasRepositoryDetection::detectRepository(): `create` on the environment, the destination of
     * the page on a validated server, then the scan. Errors are the toasts of the Livewire scan.
     *
     * @param  \Closure(): Application  $application
     * @return array<string, mixed>
     */
    private function detect(Request $request, string $project_uuid, string $environment_uuid, \Closure $application, ?string $baseDirectory): array
    {
        $environment = Project::ownedByCurrentTeam()->where('uuid', $project_uuid)->first()
            ?->environments()->where('uuid', $environment_uuid)->first();
        $this->authorize('create', [Application::class, $environment]);
        try {
            $unsaved = $application();
        } catch (\Throwable $e) {
            return ['skipped' => true, 'toast' => $this->toastBody($this->errorMessage($e))];
        }
        try {
            ScanRepository::validate($unsaved->git_branch, $baseDirectory ?? '/');
        } catch (ValidationException $e) {
            return ['skipped' => true, 'errors' => $e->errors()];
        }

        $destination = find_resource_destination_for_current_team($this->stringInput($request, 'destination'));
        if (! $destination) {
            return ['skipped' => true, 'toast' => $this->toastBody('Destination not found.')];
        }
        if (! $destination->server->isFunctional()) {
            return ['skipped' => true, 'toast' => $this->toastBody('The server is not validated or not reachable. Validate it first.')];
        }

        try {
            $result = ScanRepository::run($unsaved, $baseDirectory ?? '/', $destination->server);
        } catch (\Throwable $e) {
            // The exception can contain the clone command with a Git token, so do not log the message.
            Log::debug('Repository detection failed', ['exception' => $e::class]);

            return [
                ...$this->detectionResult(RepositoryDetectionResult::none()),
                'failed' => true,
                'toast' => $this->toastBody('Smart Scan could not read the repository. Check the repository access and the branch.'),
            ];
        }

        return $this->detectionResult($result);
    }

    /**
     * @return array<string, mixed>
     */
    private function detectionResult(RepositoryDetectionResult $result): array
    {
        return [
            'failed' => false,
            'dockerfiles' => array_values($result->dockerfiles),
            'dockerComposeFiles' => array_values($result->dockerComposeFiles),
            'dockerfilePorts' => (object) $result->dockerfilePorts,
            'suggestedBuildPack' => $result->getSuggestedBuildPack()?->value,
            'envFiles' => (object) collect(ScanRepository::parsedEnvFiles($result))->map(fn (array $variables) => (object) $variables)->all(),
            'configFile' => $result->configFile,
        ];
    }

    /**
     * The fields that every Git application form sends, normalized like the submit() of the Livewire forms.
     *
     * @param  list<string>  $extra
     * @return array<string, mixed>
     */
    private function applicationInput(Request $request, array $extra): array
    {
        $input = [];
        foreach ($extra as $key) {
            $input[$key] = $request->input($key);
        }
        foreach (['port', 'build_pack', 'docker_compose_location', 'selectedDockerfile'] as $key) {
            $input[$key] = $request->input($key);
        }
        $input['base_directory'] = ValidationPatterns::normalizeDirectoryPath($this->nullableString($request, 'base_directory'));
        $publishDirectory = $this->nullableString($request, 'publish_directory');
        $input['publish_directory'] = filled($publishDirectory) ? ValidationPatterns::normalizeDirectoryPath($publishDirectory) : null;

        $variables = $request->boolean('envImported') ? $request->input('envExampleVars') : [];
        $input['importVariables'] = is_array($variables) ? $variables : [];

        return $input;
    }

    /**
     * The build pack attributes of the Livewire forms: no health check for a Dockerfile, the chosen Dockerfile, and the
     * Compose file location.
     *
     * @param  array<string, mixed>  $attributes
     * @param  array<string, mixed>  $input
     * @return array<string, mixed>
     */
    private function buildPackAttributes(array $attributes, array $input): array
    {
        if ($input['build_pack'] === 'dockerfile' || $input['build_pack'] === 'dockerimage') {
            $attributes['health_check_enabled'] = false;
        }
        if ($input['build_pack'] === 'dockerfile' && $location = $this->dockerfileLocation($input['selectedDockerfile'])) {
            $attributes['dockerfile_location'] = $location;
        }
        if ($input['build_pack'] === 'dockercompose') {
            $attributes['docker_compose_location'] = $input['docker_compose_location'];
        }

        return $attributes;
    }

    /**
     * HasRepositoryDetection::selectedDockerfileLocation().
     */
    private function dockerfileLocation(mixed $selectedDockerfile): ?string
    {
        $path = ltrim(trim(is_string($selectedDockerfile) ? $selectedDockerfile : ''), '/');
        if ($path === '') {
            return null;
        }
        $location = '/'.$path;
        Validator::make(
            ['selectedDockerfile' => $location],
            ['selectedDockerfile' => ValidationPatterns::filePathRules()],
            ValidationPatterns::filePathMessages('selectedDockerfile', 'Dockerfile'),
        )->validate();

        return $location;
    }

    /**
     * GithubPrivateRepository::getGithubApp().
     */
    private function githubApp(int $id): GithubApp
    {
        $this->authorize('useTeamCredentials');

        return GithubApp::ownedByCurrentTeam()
            ->where('is_public', false)
            ->whereNotNull('app_id')
            ->findOrFail($id);
    }

    /**
     * getGithubApp(), getGitlabApp(), and getGiteaApp() of the private repository forms.
     */
    private function gitApp(string $provider, int $id): GithubApp|GitlabApp|GiteaApp
    {
        if ($provider === 'github') {
            return $this->githubApp($id);
        }
        $this->authorize('useTeamCredentials');

        return $provider === 'gitlab'
            ? GitlabApp::private()->where('id', $id)->firstOrFail()
            : GiteaApp::private()->where('id', $id)->firstOrFail();
    }

    /**
     * The project and environment of the session team, as the submit() of the Livewire forms look them up.
     *
     * @return array{0: Project, 1: Environment}
     */
    private function projectAndEnvironment(string $project_uuid, string $environment_uuid): array
    {
        $project = Project::ownedByCurrentTeam()->where('uuid', $project_uuid)->firstOrFail();
        $environment = $project->environments()->where('uuid', $environment_uuid)->firstOrFail();

        return [$project, $environment];
    }

    /**
     * The destination of the page (?destination=), then the project and environment, like the Livewire submit().
     *
     * @return array{0: Project, 1: Environment, 2: StandaloneDocker|SwarmDocker}
     */
    private function target(Request $request, string $project_uuid, string $environment_uuid, bool $abortWhenMissing = false): array
    {
        $destination = find_resource_destination_for_current_team($this->stringInput($request, 'destination'));
        if (! $destination) {
            // SimpleDockerfile and DockerImage throw outside a try (a server error); the other forms show the toast.
            abort_if($abortWhenMissing, 500, 'Destination not found.');

            throw new \Exception('Destination not found.');
        }
        [$project, $environment] = $this->projectAndEnvironment($project_uuid, $environment_uuid);

        return [$project, $environment, $destination];
    }

    private function findDestination(Server $server, string $destinationUuid): ?object
    {
        return $server->standaloneDockers->concat($server->swarmDockers)->firstWhere('uuid', $destinationUuid);
    }

    private function redirectToApplication(Project $project, Environment $environment, Application $application): JsonResponse
    {
        return response()->json(['redirect' => route('project.application.configuration', [
            'application_uuid' => $application->uuid,
            'environment_uuid' => $environment->uuid,
            'project_uuid' => $project->uuid,
        ])]);
    }

    /**
     * @param  array<string, mixed>  $input
     * @param  array<string, mixed>  $rules
     * @param  array<string, string>  $attributes
     * @param  array<string, mixed>  $values  Field values that the form shows with the errors.
     */
    private function fieldErrors(array $input, array $rules, array $attributes = [], array $values = []): ?JsonResponse
    {
        $validator = Validator::make($input, $rules, [], $attributes);

        return $validator->fails() ? response()->json(['values' => (object) $values, 'errors' => $validator->errors()->toArray()], 422) : null;
    }

    /**
     * handleError() of a Livewire form: a 404 for a missing record, else the message as an error toast.
     *
     * @param  array<string, mixed>  $extra
     */
    private function errorToast(\Throwable $error, array $extra = []): JsonResponse
    {
        if ($error instanceof ModelNotFoundException) {
            abort(404);
        }

        return $this->toast($this->errorMessage($error), $extra);
    }

    private function errorMessage(\Throwable $error): string
    {
        return match (true) {
            $error instanceof UniqueConstraintViolationException => 'Duplicate entry found. Please use a different name.',
            default => $error->getMessage(),
        };
    }

    /**
     * @param  array<string, mixed>  $extra
     */
    private function toast(string $message, array $extra = []): JsonResponse
    {
        return response()->json([...$extra, 'toast' => $this->toastBody($message)], 422);
    }

    /**
     * @return array{type: string, title: string, description: string}
     */
    private function toastBody(string $message): array
    {
        return ['type' => 'error', 'title' => 'Error', 'description' => e($message)];
    }

    private function queryString(Request $request, string $key): ?string
    {
        $value = $request->query($key);

        return is_string($value) ? $value : null;
    }

    private function stringInput(Request $request, string $key): string
    {
        $value = $request->input($key);

        return is_string($value) ? $value : '';
    }

    private function nullableString(Request $request, string $key): ?string
    {
        $value = $request->input($key);

        return is_string($value) ? $value : null;
    }
}
