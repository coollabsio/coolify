<?php

namespace App\Http\Controllers\Web\Project;

use App\Actions\Node\Build\CreateClusterInlineDockerfileWorkload;
use App\Actions\Node\Build\IssueNodeGitCredential;
use App\Actions\Project\NewResource\BrowseGitApp;
use App\Actions\Project\NewResource\CreateClusterResource;
use App\Actions\Project\NewResource\CreatePendingResource;
use App\Enums\NodeGitSourceKind;
use App\Enums\NodeWorkloadSourceType;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Project\Concerns\AnswersResourceForms;
use App\Models\Environment;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Rules\DockerImageFormat;
use App\Support\ClusterGitForm;
use App\Support\ClusterTargets;
use App\Support\ValidationPatterns;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use RuntimeException;

/**
 * The cluster part of the Svelte "New resource" page (ResourceCreateController::show()): the target step of the picker
 * (Livewire\Project\New\Select), the creation of a database or a one-click service on a cluster
 * (Livewire\Project\Resource\Create), and the forms that build on a cluster (Livewire\Project\New\Cluster*). Each
 * endpoint resolves the project and environment in the session team, and checks `create` on the environment again.
 * Creating never deploys.
 */
class ClusterResourceCreateController extends Controller
{
    use AnswersResourceForms;

    private const SOURCE_KINDS = [
        'private-gh-app' => NodeGitSourceKind::GITHUB_APP,
        'private-gitlab-app' => NodeGitSourceKind::GITLAB_APP,
        'private-gitea-app' => NodeGitSourceKind::GITEA_APP,
    ];

    /**
     * The defaults of a cluster form (mount() of each Livewire form).
     *
     * @return array<string, mixed>
     */
    public function flowProps(Request $request, Project $project, string $flow): array
    {
        $props = [
            'deploymentTarget' => ClusterTargets::valueFromQuery($request->query()),
            'deploymentTargets' => ClusterTargets::options(),
        ];
        if ($flow === 'dockerfile') {
            return [...$props, 'dockerfile' => isDev() ? "FROM nginx\nEXPOSE 80\nCMD [\"nginx\", \"-g\", \"daemon off;\"]\n" : ''];
        }
        $props = [
            ...$props,
            'defaults' => ClusterGitForm::defaults(),
            'buildPacks' => NodeWorkloadSourceType::gitBuildPackOptions(withCompose: true),
            'composeBuildPack' => NodeWorkloadSourceType::COMPOSE_BUILD_PACK,
        ];
        $option = fn (GithubApp|GitlabApp|GiteaApp $source): array => ['id' => $source->id, 'name' => $source->name, 'htmlUrl' => $source->html_url];

        return match ($flow) {
            'public' => $props,
            'private-gh-app' => [
                ...$props,
                'sources' => IssueNodeGitCredential::githubApps($project->team_id)->orderBy('name')->get()->map($option)->values()->all(),
                'httpSourceCount' => 0,
                'sourceLabel' => NodeGitSourceKind::GITHUB_APP->label(),
                'sourcesUrl' => route('source.all', absolute: false),
                'createSource' => $this->createSourceProps($request, 'github'),
            ],
            'private-gitlab-app', 'private-gitea-app' => (function () use ($request, $project, $flow, $props, $option): array {
                $kind = self::SOURCE_KINDS[$flow];
                ['sources' => $sources, 'httpSourceCount' => $httpSourceCount] = ClusterGitForm::appSources($kind, $project->team_id);

                return [
                    ...$props,
                    'sources' => $sources->map($option)->values()->all(),
                    'httpSourceCount' => $httpSourceCount,
                    'sourceLabel' => $kind->label(),
                    'sourcesUrl' => route('source.all', absolute: false),
                    'createSource' => $this->createSourceProps($request, $kind === NodeGitSourceKind::GITLAB_APP ? 'gitlab' : 'gitea'),
                ];
            })(),
            'private-deploy-key' => [
                ...$props,
                'privateKeys' => Gate::allows('useTeamCredentials')
                    ? IssueNodeGitCredential::privateKeys($project->team_id)->orderBy('name')->get()
                        ->map(fn (PrivateKey $key): array => ['id' => $key->id, 'name' => $key->name, 'description' => $key->description])->values()->all()
                    : [],
                'privateKeysUrl' => route('security.private-key.index', absolute: false),
            ],
        };
    }

    /**
     * Select::setCluster(), setClusterSpread(), setNode(), and setDatabaseImage(): checks the target and opens the form of
     * the type, or the page that creates the database or the service. PostgreSQL first picks its image in the browser.
     */
    public function choose(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        $validated = $request->validate([
            'type' => ['required', 'string', 'max:255'],
            'target' => ClusterTargets::valueRules(),
            'spread' => ['boolean'],
            'database_image' => ['nullable', 'string', 'max:255', new DockerImageFormat],
        ]);
        [$project, $environment] = $this->projectAndEnvironment($project_uuid, $environment_uuid);
        $this->authorize('createAnyResource', [$environment]);
        [$by, $uuid] = explode(':', $validated['target'], 2);
        $type = $validated['type'];
        try {
            $target = $by === 'node'
                ? ['server' => ClusterTargets::choosableNode($uuid, $type)->uuid]
                : ['cluster' => ClusterTargets::choosableCluster($uuid, $type)->uuid];
        } catch (ModelNotFoundException $exception) {
            throw $exception;
        } catch (RuntimeException $exception) {
            return $this->toast($exception->getMessage());
        }
        if ($type === 'postgresql' && blank($validated['database_image'] ?? null)) {
            return response()->json(['step' => 'select-postgresql-type']);
        }

        $parameters = [
            'project_uuid' => $project->uuid,
            'environment_uuid' => $environment->uuid,
            'type' => $type,
            ...$target,
            ...($by === 'cluster' && ($validated['spread'] ?? false) && str_starts_with($type, 'one-click-service-') ? ['placement' => 'spread'] : []),
            ...($type === 'postgresql' ? ['database_image' => $validated['database_image']] : []),
        ];
        CreatePendingResource::rememberChosenCreation($parameters);

        return response()->json(['redirect' => route('project.resource.create', $parameters)]);
    }

    /**
     * Livewire Create::createOnCluster(): creates the database or the one-click service of the page. The answer of a failure
     * is {clusterError}, which the page shows above the picker.
     */
    public function store(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        abort_unless(nodesEnabled(), 404);
        $validated = $request->validate([
            'type' => ['required', 'string', 'max:255'],
            'target' => ClusterTargets::valueRules(),
            'spread' => ['boolean'],
            'database_image' => ['nullable', 'string', 'max:255', new DockerImageFormat],
        ]);
        [$project, $environment] = $this->projectAndEnvironment($project_uuid, $environment_uuid);
        $this->authorize('createAnyResource', [$environment]);
        $image = $validated['database_image'] ?? null;
        abort_unless(CreateClusterResource::canCreate($validated['type'], $project, $environment, $validated['target'], $image), 422);
        ['created' => $created, 'error' => $error] = CreateClusterResource::run($validated['type'], $project, $environment, $validated['target'], (bool) ($validated['spread'] ?? false), $image, $request->user());

        return $error !== null
            ? response()->json(['clusterError' => $error])
            : $this->redirectTo($project, $environment, $created);
    }

    /**
     * loadRepositories() of the private repository forms.
     */
    public function repositories(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        $validated = $request->validate([
            'flow' => ['required', 'string', 'in:'.implode(',', array_keys(self::SOURCE_KINDS))],
            'source_id' => ['required', 'integer'],
        ]);
        [$project, $environment] = $this->projectAndEnvironment($project_uuid, $environment_uuid);
        $source = $this->source($project, $environment, $validated['flow'], (int) $validated['source_id']);

        try {
            if ($source instanceof GithubApp) {
                return response()->json([
                    'accessUrl' => getInstallationPath($source),
                    'repositories' => BrowseGitApp::make()->githubRepositories($source)['repositories']->map(fn ($repository): array => [
                        'id' => data_get($repository, 'id'),
                        'label' => data_get($repository, 'full_name', data_get($repository, 'name')),
                        'owner' => (string) data_get($repository, 'owner.login'),
                        'name' => (string) data_get($repository, 'name'),
                        'default_branch' => data_get($repository, 'default_branch', 'main'),
                    ])->values()->all(),
                ]);
            }

            return response()->json(['repositories' => ClusterGitForm::repositoryOptions(BrowseGitApp::make()->providerRepositories($source))
                ->map(fn (array $repository): array => [...$repository, 'label' => $repository['path']])->all()]);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }
    }

    /**
     * loadBranches() of the private repository forms.
     */
    public function branches(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        $validated = $request->validate([
            'flow' => ['required', 'string', 'in:'.implode(',', array_keys(self::SOURCE_KINDS))],
            'source_id' => ['required', 'integer'],
            'repository_id' => ['required', 'integer'],
            'owner' => ['nullable', 'required_if:flow,private-gh-app', 'string', 'max:255', 'regex:/^[a-zA-Z0-9\-_]+$/'],
            'repository' => ['nullable', 'required_if:flow,private-gh-app', 'string', 'max:255', 'regex:/^[a-zA-Z0-9\-_\.]+$/'],
            'path' => ['nullable', 'required_if:flow,private-gitea-app', 'string', 'max:1024'],
            'default_branch' => ['nullable', 'string', 'max:255'],
        ]);
        [$project, $environment] = $this->projectAndEnvironment($project_uuid, $environment_uuid);
        $source = $this->source($project, $environment, $validated['flow'], (int) $validated['source_id']);

        try {
            $branches = match (true) {
                $source instanceof GithubApp => BrowseGitApp::make()->githubBranches($source, $validated['owner'], $validated['repository']),
                $source instanceof GitlabApp => BrowseGitApp::make()->providerBranches($source, (int) $validated['repository_id']),
                $source instanceof GiteaApp => BrowseGitApp::make()->providerBranches($source, $validated['path']),
            };
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }
        $defaultBranch = $validated['default_branch'] ?? 'main';

        return response()->json([
            'branches' => $branches->pluck('name')->filter(fn ($name): bool => is_string($name))->values()->all(),
            'selected' => $branches->contains('name', $defaultBranch) ? $defaultBranch : data_get($branches, '0.name', 'main'),
        ]);
    }

    /**
     * submit() of the cluster forms.
     */
    public function storeApplication(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        abort_unless(nodesEnabled(), 404);
        $flow = $request->validate(['flow' => ['required', 'string', 'in:'.implode(',', ClusterTargets::BUILD_TYPES)]])['flow'];

        return match ($flow) {
            'dockerfile' => $this->storeDockerfile($request, $project_uuid, $environment_uuid),
            'public' => $this->storePublic($request, $project_uuid, $environment_uuid),
            'private-deploy-key' => $this->storeDeployKey($request, $project_uuid, $environment_uuid),
            default => $this->storeGitApp($request, $project_uuid, $environment_uuid, $flow),
        };
    }

    /** ClusterDockerfile::submit(). */
    private function storeDockerfile(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        $input = $this->rawInputs($request, ['deploymentTarget', 'dockerfile', 'name']);
        $invalid = $this->fieldErrors($input, [
            'deploymentTarget' => ClusterTargets::valueRules(),
            'dockerfile' => CreateClusterInlineDockerfileWorkload::dockerfileRules(),
            'name' => ValidationPatterns::nameRules(required: false),
        ]);
        if ($invalid) {
            return $invalid;
        }
        [$project, $environment] = $this->projectAndEnvironment($project_uuid, $environment_uuid);
        $this->authorize('create', [NodeWorkload::class, $environment]);
        [$cluster, $targetNode] = ClusterTargets::resolve($project, $input['deploymentTarget']);

        try {
            $workload = CreateClusterInlineDockerfileWorkload::run($project, $environment, $cluster, $input['dockerfile'], $request->user(), $targetNode, $input['name']);
        } catch (RuntimeException $exception) {
            return $this->fieldError('dockerfile', $exception);
        }

        return $this->redirectTo($project, $environment, $workload);
    }

    /** ClusterGitRepository::submit(). */
    private function storePublic(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        $input = $this->rawInputs($request, array_keys(ClusterGitForm::publicRules()));
        $input['repository'] = trim($input['repository']);
        $input['branch'] = trim($input['branch']);
        if ($invalid = $this->fieldErrors($input, ClusterGitForm::publicRules(), messages: ClusterGitForm::publicMessages())) {
            return $invalid;
        }

        return $this->storeGit($request, $project_uuid, $environment_uuid, $input['repository'], $input['branch'], [
            ...$input,
            'build_pack' => $input['buildPack'],
            'base_directory' => $input['baseDirectory'],
        ], null, 'repository');
    }

    /** ClusterGithubPrivateRepositoryDeployKey::submit(). */
    private function storeDeployKey(Request $request, string $project_uuid, string $environment_uuid): JsonResponse
    {
        $input = $this->rawInputs($request, array_keys(ClusterGitForm::deployKeyRules()));
        $input['repository_url'] = trim($input['repository_url']);
        $input['branch'] = trim($input['branch']);
        if ($invalid = $this->fieldErrors($input, ClusterGitForm::deployKeyRules(), ClusterGitForm::deployKeyAttributes())) {
            return $invalid;
        }
        [$project, $environment] = $this->projectAndEnvironment($project_uuid, $environment_uuid);
        $this->authorizeCredentials($environment);
        $privateKey = IssueNodeGitCredential::privateKeys($project->team_id)->findOrFail($request->integer('private_key_id'));

        return $this->storeGit($request, $project_uuid, $environment_uuid, ClusterGitForm::sshUrl($input['repository_url']), $input['branch'], $input, $privateKey, 'repository_url');
    }

    /** ClusterGithubPrivateRepository::submit() and ClusterGitAppPrivateRepository::submit(). */
    private function storeGitApp(Request $request, string $project_uuid, string $environment_uuid, string $flow): JsonResponse
    {
        $rules = $flow === 'private-gh-app' ? ClusterGitForm::githubRules() : ClusterGitForm::gitAppRules();
        $input = $this->rawInputs($request, array_keys($rules));
        if ($invalid = $this->fieldErrors($input, $rules)) {
            return $invalid;
        }
        [$project, $environment] = $this->projectAndEnvironment($project_uuid, $environment_uuid);
        $source = $this->source($project, $environment, $flow, $request->integer('source_id'));
        $path = $source instanceof GithubApp ? $input['selected_repository_owner'].'/'.$input['selected_repository_repo'] : $input['selected_repository_path'];

        return $this->storeGit($request, $project_uuid, $environment_uuid, rtrim((string) $source->html_url, '/').'/'.$path, $input['selected_branch_name'], $input, $source, 'selected_branch_name');
    }

    /**
     * CreatesClusterGitApplication::createClusterGitApplication(): a Git or create error shows under one field.
     *
     * @param  array<string, string>  $input
     */
    private function storeGit(Request $request, string $project_uuid, string $environment_uuid, string $repository, string $branch, array $input, GithubApp|GitlabApp|GiteaApp|PrivateKey|null $credential, string $errorField): JsonResponse
    {
        [$project, $environment] = $this->projectAndEnvironment($project_uuid, $environment_uuid);
        $this->authorize('create', [NodeWorkload::class, $environment]);
        $target = ClusterTargets::resolve($project, $input['deploymentTarget']);

        try {
            $created = ClusterGitForm::create($project, $environment, $target, $request->user(), $repository, $branch, $input, $credential);
        } catch (AuthorizationException $exception) {
            throw $exception;
        } catch (\Throwable $exception) {
            return $this->fieldError($errorField, $exception);
        }

        return $this->redirectTo($project, $environment, $created);
    }

    /** The source of a private repository form, checked against the project team, for a user who may use team credentials. */
    private function source(Project $project, Environment $environment, string $flow, int $id): GithubApp|GitlabApp|GiteaApp
    {
        abort_unless(nodesEnabled(), 404);
        $this->authorizeCredentials($environment);

        return self::SOURCE_KINDS[$flow]->query($project->team_id)->findOrFail($id);
    }

    private function authorizeCredentials(Environment $environment): void
    {
        $this->authorize('create', [NodeWorkload::class, $environment]);
        $this->authorize('useTeamCredentials');
    }

    /**
     * @param  list<string>  $keys
     * @return array<string, string>
     */
    private function rawInputs(Request $request, array $keys): array
    {
        return collect($keys)->mapWithKeys(fn (string $key): array => [$key => $this->rawInput($request, $key)])->all();
    }

    private function fieldError(string $field, \Throwable $exception): JsonResponse
    {
        return response()->json(['errors' => [$field => [$exception->getMessage()]]], 422);
    }

    private function redirectTo(Project $project, Environment $environment, NodeWorkload|NodeStack $created): JsonResponse
    {
        return response()->json(['redirect' => route(...CreateClusterResource::createdRoute($project, $environment, $created))]);
    }
}
