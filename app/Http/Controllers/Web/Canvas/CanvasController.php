<?php

namespace App\Http\Controllers\Web\Canvas;

use App\Actions\Canvas\LoadDeployCanvasCatalog;
use App\Actions\Project\CreateEnvironment;
use App\Actions\Project\CreateProject;
use App\Actions\Shared\CreateSharedVariable;
use App\Actions\Tag\CreateTag;
use App\Http\Controllers\Controller;
use App\Models\Environment;
use App\Models\Project;
use App\Models\Server;
use App\Models\Tag;
use App\Models\Team;
use App\Services\Dashboard\DashboardTabs;
use App\Services\SharedVariableCanvas;
use App\Support\CanvasBreadcrumbs;
use App\Support\RemembersCanvasView;
use App\Support\ServerLayout;
use App\Support\ValidationPatterns;
use Illuminate\Database\UniqueConstraintViolationException;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) versions of the canvas pages. Like the Livewire pages (Livewire\DeployCanvas, Tags\Canvas,
 * Dashboard\Canvas, Project\ProjectsCanvas, Project\ProjectCanvas, Project\EnvironmentCanvas, Server\Canvas,
 * SharedVariables\Canvas) each page is a shell: the canvas (resources/js/canvas/*) loads its data from the API
 * controllers at /canvas/api with the browser session. The page passes the `canvas` prop, the data-* attributes of the
 * Blade container, and the toolbar actions. The pages have the authorization and the remembered view of the Livewire
 * mount(); the "New ..." modals post to the store actions below.
 */
class CanvasController extends Controller
{
    use RemembersCanvasView;

    public function deploy(Request $request): Response
    {
        return Inertia::render('Canvas/Deploy', [
            'title' => 'Deploy canvas | Coolify',
            ...LoadDeployCanvasCatalog::run(),
            'canvas' => [
                'team' => (string) currentTeam()->id,
                // Only shows the "New project / environment" rows; the API checks again.
                'canAdd' => $request->user()->can('create', Project::class) ? '1' : '0',
            ],
        ]);
    }

    public function tags(Request $request): Response
    {
        $this->authorize('viewAny', Tag::class);
        $this->rememberView('tags', 'canvas');

        return Inertia::render('Canvas/Tags', [
            'title' => 'Tags > Canvas | Coolify',
            'canvas' => $this->dataset($request, currentTeam()->id, ['mode' => 'tags', 'endpoint' => '/tags/canvas']),
            'listUrl' => route('tags.show', absolute: false),
            'canvasUrl' => route('tags.canvas', absolute: false),
            'storeTagUrl' => Gate::allows('create', Tag::class) ? route('tags.canvas.store', absolute: false) : null,
        ]);
    }

    /**
     * Same authorization and errors as Livewire\Concerns\CreatesTags::createTag(): a validation error shows under the
     * field (the dialog stays open), any other error is a toast.
     */
    public function storeTag(Request $request): RedirectResponse|Response
    {
        try {
            $this->authorize('create', Tag::class);
            $tag = CreateTag::run($request->input('newTagName'), currentTeam()->id);
        } catch (ValidationException $e) {
            return $this->failed($request, null, fn () => $this->tags($request), route('tags.canvas', absolute: false), $this->fieldErrors($e));
        } catch (\Throwable $e) {
            return $this->failed($request, $e->getMessage(), fn () => $this->tags($request), route('tags.canvas', absolute: false));
        }

        return redirect()->route('tags.show', ['tagName' => $tag->name]);
    }

    public function dashboard(Request $request): Response
    {
        $this->rememberView('dashboard', 'canvas');

        return Inertia::render('Canvas/Dashboard', [
            'title' => 'Dashboard > Canvas | Coolify',
            'dashboardTabs' => DashboardTabs::for($request->user(), currentTeam()),
            // poll: deployments start without a broadcast event, so the canvas reloads while it is open.
            'canvas' => $this->dataset($request, currentTeam()->id, ['endpoint' => '/dashboard/canvas', 'poll' => '5']),
            // Absolute like the Blade link: the relative URL of the dashboard would be "/?view=list".
            'listUrl' => route('dashboard'),
        ]);
    }

    public function projects(Request $request): Response
    {
        $this->authorize('viewAny', Project::class);
        $this->rememberView('projects', 'canvas');

        return Inertia::render('Canvas/Projects', [
            'title' => 'Projects > Canvas | Coolify',
            'canvas' => $this->dataset($request, currentTeam()->id, [
                'endpoint' => '/projects/canvas',
                'empty' => 'No resources in your projects yet',
                'viewOnly' => 'Only team admins can move cards and edit links.',
            ]),
            'listUrl' => route('project.index', absolute: false),
            'storeProjectUrl' => Gate::allows('createAnyResource') ? route('project.canvas.index.store', absolute: false) : null,
        ]);
    }

    /**
     * Same authorization and errors as Livewire\Project\AddEmpty::submit(): every failure is an error toast.
     */
    public function storeProject(Request $request): RedirectResponse|Response
    {
        try {
            $this->authorize('create', Project::class);
            $project = CreateProject::run($request->only(['name', 'description']), currentTeam()->id);
        } catch (\Throwable $e) {
            return $this->failed($request, $e->getMessage(), fn () => $this->projects($request), route('project.canvas.index', absolute: false));
        }

        return redirect()->to(CreateProject::redirectRoute($project));
    }

    public function project(Request $request, string $project_uuid): Response
    {
        $project = Project::ownedByCurrentTeam()->whereUuid($project_uuid)->firstOrFail();
        $this->authorize('view', $project);
        $this->rememberView('project', 'canvas');

        return $this->renderProject($request, $project);
    }

    /**
     * Same authorization and errors as Livewire\Concerns\CreatesEnvironments::submit() on the project canvas: `update` on
     * the project that the page shows (looked up in the teams of the user, like the mounted Livewire project), and every
     * failure is an error toast.
     */
    public function storeEnvironment(Request $request, string $project_uuid): RedirectResponse|Response
    {
        $project = Project::query()
            ->whereIn('team_id', $request->user()->teams()->pluck('teams.id'))
            ->where('uuid', $project_uuid)
            ->firstOrFail();

        try {
            $this->authorize('update', $project);
            $environment = CreateEnvironment::run($project, [
                'name' => $request->input('name'),
                'description' => $request->input('description'),
            ]);
        } catch (\Throwable $e) {
            return $this->failed($request, $e instanceof UniqueConstraintViolationException
                ? 'Duplicate entry found. Please use a different name.'
                : $e->getMessage(), fn () => $this->renderProject($request, $project), route('project.canvas', ['project_uuid' => $project->uuid], absolute: false));
        }

        return redirect()->route('project.resource.index', [
            'project_uuid' => $project->uuid,
            'environment_uuid' => $environment->uuid,
        ]);
    }

    public function environment(Request $request, string $project_uuid, string $environment_uuid): Response
    {
        $project = Project::ownedByCurrentTeam()->whereUuid($project_uuid)->firstOrFail();
        $environment = $project->environments()->whereUuid($environment_uuid)->firstOrFail();
        $this->authorize('view', $environment);
        $this->rememberView('environment', 'canvas');

        $parameters = ['project_uuid' => $project->uuid, 'environment_uuid' => $environment->uuid];
        $newResourceUrl = Gate::allows('createAnyResource')
            ? route('deploy-canvas', ['project' => $project->uuid, 'environment' => $environment->uuid], absolute: false)
            : null;

        return Inertia::render('Canvas/Environment', [
            'title' => "{$environment->name} > Canvas | Coolify",
            'canvas' => $this->dataset($request, $project->team_id, [
                'project' => $project->uuid,
                'environment' => $environment->uuid,
                'new' => $newResourceUrl ?? '',
            ]),
            'environmentName' => $environment->name,
            'urls' => [
                'list' => route('project.resource.index', $parameters, absolute: false),
                'canvas' => route('project.environment.canvas', $parameters, absolute: false),
                'sharedVariables' => route('shared-variables.environment.show', $parameters, absolute: false),
                'settings' => Gate::allows('update', $project) ? route('project.environment.edit', $parameters, absolute: false) : null,
                'newResource' => $newResourceUrl,
            ],
            'breadcrumbs' => CanvasBreadcrumbs::forProject($project, $environment),
        ]);
    }

    /**
     * All servers (servers.canvas.index), or one server with its menu (server.canvas), like Livewire\Server\Canvas.
     */
    public function servers(Request $request, ?string $server_uuid = null): Response
    {
        if ($server_uuid !== null) {
            $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
            $this->authorize('view', $server);
            $this->rememberView('server_resources', 'canvas');

            return Inertia::render('Canvas/Servers', [
                'title' => "{$server->name} > Canvas | Coolify",
                ...ServerLayout::props($server, $request),
                'canvas' => $this->dataset($request, $server->team_id, ['endpoint' => "/servers/{$server->uuid}/canvas"]),
                'listUrl' => route('server.resources', ['server_uuid' => $server->uuid], absolute: false),
                'newServerUrl' => null,
            ]);
        }

        $this->rememberView('servers', 'canvas');

        return Inertia::render('Canvas/Servers', [
            'title' => 'Servers > Canvas | Coolify',
            'serverLayout' => null,
            'canvas' => $this->dataset($request, currentTeam()->id, ['endpoint' => '/servers/canvas']),
            'listUrl' => route('server.index', absolute: false),
            'newServerUrl' => Gate::allows('createAnyResource') ? route('server.create', absolute: false) : null,
        ]);
    }

    public function sharedVariables(Request $request, SharedVariableCanvas $canvas, ?string $project_uuid = null, ?string $environment_uuid = null, ?string $server_uuid = null): Response
    {
        [$scope, $owner] = $this->sharedVariablesOwner(currentTeam()->id, $project_uuid, $environment_uuid, $server_uuid);
        $this->authorize('viewSharedVariables', $owner);
        $this->rememberView("{$scope}_variables", 'canvas');

        return $this->renderSharedVariables($request, $canvas, $scope, $owner);
    }

    /**
     * The "Add variable" modal of the shared variables canvas: the rules of Livewire\Project\Shared\EnvironmentVariable\Add
     * (a validation error shows under its field), then Livewire\SharedVariables\Canvas::saveKey() (`update` on the owner;
     * any other failure is an error toast).
     */
    public function storeSharedVariable(Request $request, SharedVariableCanvas $canvas, ?string $project_uuid = null, ?string $environment_uuid = null, ?string $server_uuid = null): RedirectResponse|Response
    {
        // By name: Laravel passes route parameters by position, so the server route fills $project_uuid.
        [$scope, $owner] = $this->sharedVariablesOwner(currentTeam()->id, $request->route('project_uuid'), $request->route('environment_uuid'), $request->route('server_uuid'));
        $this->authorize('viewSharedVariables', $owner);

        $input = [
            'key' => ValidationPatterns::normalizeEnvironmentVariableKey((string) $request->input('key', '')),
            'value' => $request->input('value'),
            'is_multiline' => $request->boolean('is_multiline'),
            'is_literal' => false,
            'comment' => $request->input('comment'),
        ];
        $validator = Validator::make($input, [
            'key' => ValidationPatterns::environmentVariableKeyRules(),
            'value' => 'nullable',
            'is_multiline' => 'required|boolean',
            'is_literal' => 'required|boolean',
            'comment' => 'nullable|string|max:256',
        ], ValidationPatterns::environmentVariableKeyMessages('key'), [
            'key' => 'key',
            'value' => 'value',
            'is_multiline' => 'multiline',
            'is_literal' => 'literal',
            'comment' => 'comment',
        ]);
        if ($validator->fails()) {
            return $this->failed($request, null, fn () => $this->renderSharedVariables($request, $canvas, $scope, $owner),
                $this->sharedVariablesCanvasUrl($scope, $owner), $this->fieldErrors(new ValidationException($validator)));
        }

        try {
            $this->authorize('update', $owner);
            CreateSharedVariable::run($owner, $scope, $input);
        } catch (\Throwable $e) {
            return $this->failed($request, $e->getMessage(), fn () => $this->renderSharedVariables($request, $canvas, $scope, $owner), $this->sharedVariablesCanvasUrl($scope, $owner));
        }

        return redirect()->to($this->sharedVariablesCanvasUrl($scope, $owner));
    }

    private function renderProject(Request $request, Project $project): Response
    {
        $canUpdate = $request->user()->can('update', $project);

        return Inertia::render('Canvas/Project', [
            'title' => "{$project->name} > Canvas | Coolify",
            'canvas' => $this->dataset($request, $project->team_id, [
                'endpoint' => "/projects/{$project->uuid}/canvas",
                'empty' => 'No resources in this project yet',
                'viewOnly' => 'Only team admins can move cards and edit links.',
            ]),
            'projectName' => $project->name,
            'urls' => [
                'list' => route('project.show', ['project_uuid' => $project->uuid], absolute: false),
                'settings' => $canUpdate ? route('project.edit', ['project_uuid' => $project->uuid], absolute: false) : null,
                'storeEnvironment' => $canUpdate ? route('project.canvas.environment.store', ['project_uuid' => $project->uuid], absolute: false) : null,
            ],
            'breadcrumbs' => CanvasBreadcrumbs::forProject($project),
        ]);
    }

    /**
     * @param  'team'|'project'|'environment'|'server'  $scope
     */
    private function renderSharedVariables(Request $request, SharedVariableCanvas $canvas, string $scope, Team|Project|Environment|Server $owner): Response
    {
        $teamId = currentTeam()->id;
        $endpoint = $scope === 'team' ? '/shared-variables/team/canvas' : "/shared-variables/{$scope}/{$owner->uuid}/canvas";
        $canvasUrl = $this->sharedVariablesCanvasUrl($scope, $owner);

        return Inertia::render('Canvas/SharedVariables', [
            'title' => str($scope)->headline().' Variables > Canvas | Coolify',
            'canvas' => $this->dataset($request, $teamId, ['mode' => 'variables', 'endpoint' => $endpoint]),
            'listUrl' => $canvas->pageLink($scope, $owner),
            'canvasUrl' => $canvasUrl,
            'storeVariableUrl' => $request->user()->can('update', $owner) ? $canvasUrl : null,
            'searchItems' => $this->sharedVariablesSearchItems($request),
            ...match ($scope) {
                'project' => ['breadcrumbs' => CanvasBreadcrumbs::forProject($owner, null, 'shared-variables.project.show')],
                'environment' => ['breadcrumbs' => CanvasBreadcrumbs::forProject($owner->project, $owner)],
                default => [],
            },
        ]);
    }

    /**
     * Livewire\SharedVariables\Canvas::mount() and owner(): the scope from the route parameters, and its owner in the team.
     *
     * @return array{0: 'team'|'project'|'environment'|'server', 1: Team|Project|Environment|Server}
     */
    private function sharedVariablesOwner(int $teamId, ?string $projectUuid, ?string $environmentUuid, ?string $serverUuid): array
    {
        $scope = match (true) {
            $serverUuid !== null => 'server',
            $environmentUuid !== null => 'environment',
            $projectUuid !== null => 'project',
            default => 'team',
        };

        $owner = match ($scope) {
            'server' => Server::query()->where('team_id', $teamId)->where('uuid', $serverUuid)->firstOrFail(),
            'environment' => Environment::query()->where('uuid', $environmentUuid)
                ->whereHas('project', fn ($query) => $query->where('team_id', $teamId)->where('uuid', $projectUuid))->with('project')->firstOrFail(),
            'project' => Project::query()->where('team_id', $teamId)->where('uuid', $projectUuid)->firstOrFail(),
            default => Team::query()->findOrFail($teamId),
        };

        return [$scope, $owner];
    }

    private function sharedVariablesCanvasUrl(string $scope, Team|Project|Environment|Server $owner): string
    {
        return match ($scope) {
            'server' => route('shared-variables.server.canvas', ['server_uuid' => $owner->uuid], absolute: false),
            'environment' => route('shared-variables.environment.canvas', ['project_uuid' => $owner->project->uuid, 'environment_uuid' => $owner->uuid], absolute: false),
            'project' => route('shared-variables.project.canvas', ['project_uuid' => $owner->uuid], absolute: false),
            default => route('shared-variables.team.canvas', absolute: false),
        };
    }

    /**
     * The page search items of components/shared-variables/sidebar.blade.php.
     *
     * @return list<array<string, mixed>>
     */
    private function sharedVariablesSearchItems(Request $request): array
    {
        return settingsSearchItems(['Shared variables' => [
            ['label' => 'Overview', 'route' => 'shared-variables.index', 'icon' => 'dashboard', 'active' => $request->routeIs('shared-variables.index')],
            ['label' => 'Team', 'route' => 'shared-variables.team.index', 'icon' => 'teams', 'active' => $request->routeIs('shared-variables.team.*')],
            ['label' => 'Projects', 'route' => 'shared-variables.project.index', 'icon' => 'projects', 'active' => $request->routeIs('shared-variables.project.*')],
            ['label' => 'Environments', 'route' => 'shared-variables.environment.index', 'icon' => 'layers', 'active' => $request->routeIs('shared-variables.environment.*')],
            ['label' => 'Servers', 'route' => 'shared-variables.server.index', 'icon' => 'servers', 'active' => $request->routeIs('shared-variables.server.*')],
        ]], []);
    }

    /**
     * The data-* attributes of the canvas container: the team of the page (the API calls send it as X-Canvas-Team, so
     * they keep the team of the page after a team switch in another tab), the user (live status channel), and the page's own.
     *
     * @param  array<string, string>  $attributes
     * @return array<string, string>
     */
    private function dataset(Request $request, int $teamId, array $attributes): array
    {
        return [...$attributes, 'team' => (string) $teamId, 'user' => (string) $request->user()->id];
    }

    /**
     * Answers a failed "New ..." form with the canvas page itself and an error toast (the toast of the Livewire
     * `error` event), under the canvas URL with the query of the page that sent the form (for example ?ui=svelte).
     *
     * A validation error of the form shows under its field instead (`$errors`, the first message per field).
     *
     * @param  callable(): Response  $page
     * @param  array<string, string>  $errors
     */
    private function failed(Request $request, ?string $message, callable $page, string $url, array $errors = []): Response
    {
        if ($message !== null) {
            Inertia::flash('toast', ['type' => 'error', 'title' => 'Error', 'description' => e($message)]);
        }
        $referer = (string) $request->headers->get('referer');
        $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? parse_url($referer, PHP_URL_QUERY) : null;
        Inertia::resolveUrlUsing(fn (): string => $url.($query ? '?'.$query : ''));

        $response = $page();

        return $errors === [] ? $response : $response->with('errors', $errors);
    }

    /**
     * @return array<string, string>
     */
    private function fieldErrors(ValidationException $e): array
    {
        return collect($e->errors())->map(fn (array $messages): string => (string) $messages[0])->all();
    }
}
