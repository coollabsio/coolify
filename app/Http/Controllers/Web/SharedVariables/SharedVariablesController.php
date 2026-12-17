<?php

namespace App\Http\Controllers\Web\SharedVariables;

use App\Actions\Shared\CreateSharedVariable;
use App\Actions\Shared\SaveSharedVariablesDevView;
use App\Actions\Shared\UpdateSharedVariable;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Livewire\Concerns\RemembersCanvasView;
use App\Models\Environment;
use App\Models\Project;
use App\Models\Server;
use App\Models\SharedEnvironmentVariable;
use App\Models\Team;
use App\Services\SharedVariableCanvas;
use App\Support\CanvasBreadcrumbs;
use App\Support\ValidationPatterns;
use Illuminate\Database\UniqueConstraintViolationException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the shared variables pages (Livewire\SharedVariables\*): the overview, the lists of
 * projects, environments, and servers, and the variables of the team, a project, an environment, or a server.
 *
 * The page lookups, the canvas redirects, and the authorization follow the mount() of each Livewire component. The
 * variable rows carry no value: the edit dialog loads it from values() with the `viewSensitive` check of
 * Livewire\Project\Shared\EnvironmentVariable\Show::loadValues(). The developer view text is the one that the Livewire
 * component holds in its public `$variables` (formatEnvVariableForDevView() with `viewSensitive`).
 */
class SharedVariablesController extends Controller
{
    use RemembersCanvasView;

    /**
     * The `<x-slot:title>` of each editor page.
     */
    private const array PAGE_TITLES = [
        'team' => 'Team Variables | Coolify',
        'project' => 'Project Variables | Coolify',
        'environment' => 'Environment Variables | Coolify',
        'server' => 'Server Variables | Coolify',
    ];

    /**
     * Livewire\SharedVariables\Index: the overview of the session team (keys and counts only, never values).
     */
    public function index(Request $request, SharedVariableCanvas $canvas): Response
    {
        $overview = $canvas->overview(currentTeam());
        $row = fn (array $variable): array => [
            'key' => $variable['key'],
            'scope' => $variable['scope'],
            'scopeLabel' => (string) str($variable['scope'])->headline(),
            'owner' => $variable['owner'],
            'link' => $variable['link'],
            'resources' => $variable['resources'],
            'updatedAt' => $variable['updated_at']?->diffForHumans(short: true),
        ];

        return Inertia::render('SharedVariables/Index', [
            'title' => 'Shared Variables | Coolify',
            'scopes' => $overview['scopes'],
            'recent' => $overview['recent']->map($row)->values(),
            'used' => $overview['used']->map($row)->values(),
            'unused' => $overview['unused']->map($row)->values(),
            'missing' => $overview['missing'],
            'scopeUrls' => [
                'team' => route('shared-variables.team.index', absolute: false),
                'project' => route('shared-variables.project.index', absolute: false),
                'environment' => route('shared-variables.environment.index', absolute: false),
                'server' => route('shared-variables.server.index', absolute: false),
            ],
            'searchItems' => $this->searchItems($request),
        ]);
    }

    /**
     * Livewire\SharedVariables\Project\Index: the projects of the session team whose shared variables the user can read.
     */
    public function projects(Request $request): Response
    {
        $projects = Project::ownedByCurrentTeamCached()
            ->filter(fn (Project $project) => $request->user()->can('viewSharedVariables', $project))
            ->values();

        return Inertia::render('SharedVariables/Projects', [
            'title' => 'Project Variables | Coolify',
            'projects' => $projects->map(fn (Project $project): array => [
                'uuid' => $project->uuid,
                'name' => $project->name,
                'description' => $project->description,
                'iconUrl' => $project->icon_path ? project_icon_url($project) : null,
                'variables' => $project->environment_variables()->count(),
                'url' => route('shared-variables.project.show', ['project_uuid' => $project->uuid], absolute: false),
            ])->values(),
            'searchItems' => $this->searchItems($request),
        ]);
    }

    /**
     * Livewire\SharedVariables\Environment\Index: per project of the session team, the environments whose shared
     * variables the user can read (projects without one are left out).
     */
    public function environments(Request $request): Response
    {
        $projects = Project::ownedByCurrentTeamCached()
            ->map(fn (Project $project): array => [
                'uuid' => $project->uuid,
                'name' => $project->name,
                'description' => $project->description,
                'environments' => $project->environments
                    ->filter(fn (Environment $environment) => $request->user()->can('viewSharedVariables', $environment))
                    ->map(fn (Environment $environment): array => [
                        'uuid' => $environment->uuid,
                        'name' => $environment->name,
                        'description' => $environment->description,
                        'url' => route('shared-variables.environment.show', ['project_uuid' => $project->uuid, 'environment_uuid' => $environment->uuid], absolute: false),
                    ])
                    ->values()
                    ->all(),
            ])
            ->filter(fn (array $project) => $project['environments'] !== [])
            ->values();

        return Inertia::render('SharedVariables/Environments', [
            'title' => 'Environment Variables | Coolify',
            'projects' => $projects,
            'searchItems' => $this->searchItems($request),
        ]);
    }

    /**
     * Livewire\SharedVariables\Server\Index: the servers of the session team (route middleware access.team-wide).
     */
    public function servers(Request $request): Response
    {
        return Inertia::render('SharedVariables/Servers', [
            'title' => 'Server Variables | Coolify',
            'servers' => Server::ownedByCurrentTeamCached()->map(fn (Server $server): array => [
                'uuid' => $server->uuid,
                'name' => $server->name,
                'description' => $server->description,
                'ip' => $server->ip,
                'functional' => $server->isFunctional(),
                'url' => route('shared-variables.server.show', ['server_uuid' => $server->uuid], absolute: false),
            ])->values(),
            'searchItems' => $this->searchItems($request),
        ]);
    }

    /**
     * Livewire\SharedVariables\Team\Index::mount(): the canvas when the user left it there, then `viewSharedVariables`.
     */
    public function team(Request $request, SharedVariableCanvas $canvas): Response|RedirectResponse
    {
        if ($this->prefersCanvasView('team_variables')) {
            return redirect()->route('shared-variables.team.canvas');
        }
        $team = currentTeam();
        $this->authorize('viewSharedVariables', $team);

        return $this->renderEditor($request, $canvas, 'team', $team);
    }

    /**
     * Livewire\SharedVariables\Project\Show::mount(): a project of the session team (else the dashboard), then
     * `viewSharedVariables`, then the canvas when the user left it there.
     */
    public function project(Request $request, SharedVariableCanvas $canvas, string $project_uuid): Response|RedirectResponse
    {
        $project = Project::query()->where('team_id', currentTeam()->id)->where('uuid', $project_uuid)->first();
        if (! $project) {
            return redirect()->route('dashboard');
        }
        $this->authorize('viewSharedVariables', $project);
        if ($this->prefersCanvasView('project_variables')) {
            return redirect()->route('shared-variables.project.canvas', ['project_uuid' => $project->uuid]);
        }

        return $this->renderEditor($request, $canvas, 'project', $project);
    }

    /**
     * Livewire\SharedVariables\Environment\Show::mount(): an environment of a project of the session team (else 404),
     * then `viewSharedVariables`, then the canvas when the user left it there.
     */
    public function environment(Request $request, SharedVariableCanvas $canvas, string $project_uuid, string $environment_uuid): Response|RedirectResponse
    {
        $environment = $this->findEnvironment($project_uuid, $environment_uuid);
        $this->authorize('viewSharedVariables', $environment);
        if ($this->prefersCanvasView('environment_variables')) {
            return redirect()->route('shared-variables.environment.canvas', ['project_uuid' => $environment->project->uuid, 'environment_uuid' => $environment->uuid]);
        }

        return $this->renderEditor($request, $canvas, 'environment', $environment);
    }

    /**
     * Livewire\SharedVariables\Server\Show::mount(): a server of the session team (else the dashboard), then
     * `viewSharedVariables`, then the canvas when the user left it there.
     */
    public function server(Request $request, SharedVariableCanvas $canvas, string $server_uuid): Response|RedirectResponse
    {
        $server = Server::query()->where('team_id', currentTeam()->id)->where('uuid', $server_uuid)->first();
        if (! $server) {
            return redirect()->route('dashboard');
        }
        $this->authorize('viewSharedVariables', $server);
        if ($this->prefersCanvasView('server_variables')) {
            return redirect()->route('shared-variables.server.canvas', ['server_uuid' => $server->uuid]);
        }

        return $this->renderEditor($request, $canvas, 'server', $server);
    }

    /**
     * The "New Shared Variable" dialog: the rules of Livewire\Project\Shared\EnvironmentVariable\Add (422 under the
     * fields), then saveKey() of the page component (`update` on the owner; any other failure is an error toast).
     */
    public function store(Request $request, ?string $project_uuid = null, ?string $environment_uuid = null, ?string $server_uuid = null): JsonResponse
    {
        // By name: Laravel passes route parameters by position, so the server route fills $project_uuid.
        [$scope, $owner] = $this->owner($request->route('project_uuid'), $request->route('environment_uuid'), $request->route('server_uuid'));
        $this->authorize('viewSharedVariables', $owner);
        $this->rejectNonStringInput($request);

        $input = [
            'key' => ValidationPatterns::normalizeEnvironmentVariableKey((string) $request->input('key', '')),
            'value' => $request->input('value'),
            'is_multiline' => $request->boolean('is_multiline'),
            'is_literal' => $request->boolean('is_literal'),
            'is_runtime' => $request->boolean('is_runtime', true),
            'is_buildtime' => $request->boolean('is_buildtime', true),
            'comment' => $request->input('comment'),
        ];
        Validator::make($input, [
            'key' => ValidationPatterns::environmentVariableKeyRules(),
            'value' => 'nullable',
            'is_multiline' => 'required|boolean',
            'is_literal' => 'required|boolean',
            'is_runtime' => 'required|boolean',
            'is_buildtime' => 'required|boolean',
            'comment' => 'nullable|string|max:256',
        ], ValidationPatterns::environmentVariableKeyMessages('key'), [
            'key' => 'key',
            'value' => 'value',
            'is_multiline' => 'multiline',
            'is_literal' => 'literal',
            'is_runtime' => 'runtime',
            'is_buildtime' => 'buildtime',
            'comment' => 'comment',
        ])->validate();

        try {
            $this->authorize('update', $owner);
            CreateSharedVariable::run($owner, $scope, $input);
        } catch (\Throwable $e) {
            return SectionResponse::error(e($this->errorMessage($e)));
        }

        return SectionResponse::toasts([], ['saved' => true]);
    }

    /**
     * The developer view "Save" (submit() of the page component): `update` on the owner, the text parsed before the
     * save (an invalid line changes nothing and the page keeps the edited text).
     */
    public function saveDevView(Request $request, ?string $project_uuid = null, ?string $environment_uuid = null, ?string $server_uuid = null): JsonResponse
    {
        // By name: Laravel passes route parameters by position, so the server route fills $project_uuid.
        [$scope, $owner] = $this->owner($request->route('project_uuid'), $request->route('environment_uuid'), $request->route('server_uuid'));
        $validated = $request->validate(['variables' => 'nullable|string']);

        try {
            $this->authorize('update', $owner);
            $variables = SaveSharedVariablesDevView::make()->parse($validated['variables'] ?? null);
        } catch (\Throwable $e) {
            return SectionResponse::toasts([['error', 'Error', e($this->errorMessage($e))]], ['saved' => false]);
        }

        try {
            $changed = SaveSharedVariablesDevView::run($owner, $scope, $variables);
        } catch (\Throwable $e) {
            return SectionResponse::toasts([['error', 'Error', e($this->errorMessage($e))]], ['saved' => true]);
        }

        return SectionResponse::toasts($changed ? [['success', 'Success', 'Environment variables updated.']] : [], ['saved' => true]);
    }

    /**
     * EnvVarRowUrls.values (Show::loadValues): the value for the edit dialog; null when locked or hidden.
     */
    public function values(Request $request, int $variable_id): JsonResponse
    {
        $variable = $this->findVariable($variable_id);
        $this->authorize('view', $variable);
        $hidden = $request->user()->cannot('viewSensitive', $variable);

        return response()->json([
            'value' => $hidden || $variable->is_shown_once ? null : $variable->value,
            'realValue' => null,
            'isShared' => false,
            'legacyEscapingChangesValue' => false,
        ]);
    }

    /**
     * EnvVarRowUrls.copy (Show::copyValue): the value, or null when locked or hidden.
     */
    public function copy(Request $request, int $variable_id): JsonResponse
    {
        $variable = $this->findVariable($variable_id);
        $this->authorize('view', $variable);
        $hidden = $request->user()->cannot('viewSensitive', $variable);

        return response()->json(['value' => $hidden || $variable->is_shown_once ? null : $variable->value]);
    }

    /**
     * EnvVarRowUrls.update (Show::submit for a shared variable): `update`, the shared variable rules (422), the save.
     */
    public function update(Request $request, int $variable_id): JsonResponse
    {
        $variable = $this->findVariable($variable_id);
        $this->authorize('update', $variable);
        $this->rejectNonStringInput($request);

        $input = [
            'key' => ValidationPatterns::normalizeEnvironmentVariableKey((string) $request->input('key', '')),
            'value' => $request->input('value'),
            'comment' => $request->input('comment'),
            'is_multiline' => $request->boolean('is_multiline'),
            'is_literal' => $request->boolean('is_literal'),
            'is_shown_once' => $request->boolean('is_shown_once', (bool) $variable->is_shown_once),
            'newLockedValue' => $request->input('newLockedValue'),
        ];
        $validator = Validator::make($input, UpdateSharedVariable::rules(), ValidationPatterns::environmentVariableKeyMessages('key'));
        if ($validator->fails()) {
            throw new ValidationException($validator);
        }

        try {
            UpdateSharedVariable::run($variable, $input);
        } catch (\Throwable $e) {
            return SectionResponse::toasts([['error', 'Error', e($this->errorMessage($e))]], ['saved' => false]);
        }

        return SectionResponse::toasts([['success', 'Success', 'Environment variable updated.']], ['saved' => true]);
    }

    /**
     * EnvVarRowUrls.lock (Show::lock): `update`, then the variable is locked for good.
     */
    public function lock(int $variable_id): JsonResponse
    {
        $variable = $this->findVariable($variable_id);
        $this->authorize('update', $variable);

        UpdateSharedVariable::make()->lock($variable);

        return SectionResponse::toasts([]);
    }

    /**
     * EnvVarRowUrls.delete (Show::delete for a shared variable): `delete`, then the delete (audit logged).
     */
    public function delete(int $variable_id): JsonResponse
    {
        $variable = $this->findVariable($variable_id);
        $this->authorize('delete', $variable);

        try {
            $variable->delete();
        } catch (\Throwable $e) {
            return SectionResponse::toasts([['error', 'Error', e($this->errorMessage($e))]], ['deleted' => false]);
        }

        return SectionResponse::toasts([['success', 'Success', 'Environment variable deleted successfully.']], ['deleted' => true]);
    }

    /**
     * The message of handleError() for a failed Livewire action.
     */
    private function errorMessage(\Throwable $e): string
    {
        return $e instanceof UniqueConstraintViolationException ? 'Duplicate entry found. Please use a different name.' : $e->getMessage();
    }

    /**
     * components/shared-variables/editor.blade.php of one owner.
     *
     * @param  'team'|'project'|'environment'|'server'  $scope
     */
    private function renderEditor(Request $request, SharedVariableCanvas $canvas, string $scope, Team|Project|Environment|Server $owner): Response
    {
        $user = $request->user();
        $readOnlyKeys = $scope === 'server' ? SharedVariableCanvas::BUILT_IN_SERVER_KEYS : [];
        /** @var Collection<int, SharedEnvironmentVariable> $variables */
        $variables = $owner->environment_variables()->get();
        $devViewVariables = $variables->reject(fn (SharedEnvironmentVariable $variable) => in_array($variable->key, $readOnlyKeys, true))->sortBy('key');
        $parameters = $this->routeParameters($scope, $owner);

        return Inertia::render('SharedVariables/Editor', [
            'title' => self::PAGE_TITLES[$scope],
            'scope' => $scope,
            'heading' => match ($scope) {
                'team' => 'Team variables',
                'project', 'server' => $owner->name,
                'environment' => $owner->project->name.' / '.$owner->name,
            },
            'variablesLabel' => str($scope)->headline().' shared variables',
            'canUpdate' => $user->can('update', $owner),
            'variables' => $variables
                ->reject(fn (SharedEnvironmentVariable $variable) => in_array($variable->key, $readOnlyKeys, true))
                ->map(fn (SharedEnvironmentVariable $variable): array => $this->row($request, $canvas, $variable))
                ->values(),
            // The built-in server variables (Server::environment_variables): read-only, their values show to every reader.
            'readOnlyVariables' => $variables
                ->filter(fn (SharedEnvironmentVariable $variable) => in_array($variable->key, $readOnlyKeys, true))
                ->map(fn (SharedEnvironmentVariable $variable): array => [
                    'id' => $variable->id,
                    'key' => $variable->key,
                    'value' => $variable->value,
                    'comment' => $variable->comment,
                ])
                ->values(),
            // The two sort orders of the Blade editor (row ids by creation and by key), over all rows.
            'positions' => [
                'creation' => $variables->pluck('id')->values(),
                'alphabetical' => $variables->sortBy('key')->pluck('id')->values(),
            ],
            'devView' => $devViewVariables
                ->map(fn (SharedEnvironmentVariable $variable) => formatEnvVariableForDevView($variable, $user->can('viewSensitive', $variable)))
                ->join("\n"),
            'urls' => [
                'list' => $canvas->pageLink($scope, $owner),
                'canvas' => route("shared-variables.{$scope}.canvas", $parameters, absolute: false),
                'store' => route("shared-variables.{$scope}.store", $parameters, absolute: false),
                'devView' => route("shared-variables.{$scope}.dev-view", $parameters, absolute: false),
            ],
            'searchItems' => $this->searchItems($request),
            ...match ($scope) {
                'project' => ['breadcrumbs' => CanvasBreadcrumbs::forProject($owner, null, 'shared-variables.project.show')],
                'environment' => ['breadcrumbs' => CanvasBreadcrumbs::forProject($owner->project, $owner)],
                default => [],
            },
        ]);
    }

    /**
     * One row of Livewire\Project\Shared\EnvironmentVariable\Show for a shared variable (EnvVarRowData of
     * components/env-vars/types.ts), without the value.
     *
     * @return array<string, mixed>
     */
    private function row(Request $request, SharedVariableCanvas $canvas, SharedEnvironmentVariable $variable): array
    {
        $parameters = ['variable_id' => $variable->id];

        return [
            'id' => $variable->id,
            'key' => $variable->key,
            'comment' => $variable->comment,
            'isPreview' => false,
            'isMultiline' => (bool) $variable->is_multiline,
            'isLiteral' => (bool) $variable->is_literal,
            'isRuntime' => true,
            'isBuildtime' => true,
            'isRequired' => false,
            'isReallyRequired' => false,
            'isLocked' => (bool) $variable->is_shown_once,
            'isMagic' => str($variable->key)->startsWith(['SERVICE_FQDN', 'SERVICE_URL', 'SERVICE_NAME']),
            'isRedisCredential' => false,
            'isValueHidden' => $request->user()->cannot('viewSensitive', $variable),
            'canUpdate' => $request->user()->can('update', $variable),
            'canDelete' => $request->user()->can('delete', $variable),
            'composeInfo' => null,
            'connectLink' => $canvas->connectLink($variable),
            'urls' => [
                'values' => route('shared-variables.variable.values', $parameters, absolute: false),
                'copy' => route('shared-variables.variable.copy', $parameters, absolute: false),
                'update' => route('shared-variables.variable.update', $parameters, absolute: false),
                'lock' => route('shared-variables.variable.lock', $parameters, absolute: false),
                'delete' => route('shared-variables.variable.delete', $parameters, absolute: false),
                'useComposeDefault' => null,
            ],
        ];
    }

    /**
     * The owner of a mutation, found like the mount() of its page (session team; a missing one is 404).
     *
     * @return array{0: 'team'|'project'|'environment'|'server', 1: Team|Project|Environment|Server}
     */
    private function owner(?string $projectUuid, ?string $environmentUuid, ?string $serverUuid): array
    {
        $teamId = currentTeam()->id;

        return match (true) {
            $serverUuid !== null => ['server', Server::query()->where('team_id', $teamId)->where('uuid', $serverUuid)->firstOrFail()],
            $environmentUuid !== null => ['environment', $this->findEnvironment((string) $projectUuid, $environmentUuid)],
            $projectUuid !== null => ['project', Project::query()->where('team_id', $teamId)->where('uuid', $projectUuid)->firstOrFail()],
            default => ['team', Team::query()->findOrFail($teamId)],
        };
    }

    private function findEnvironment(string $projectUuid, string $environmentUuid): Environment
    {
        $project = Project::ownedByCurrentTeam()->where('uuid', $projectUuid)->firstOrFail();
        $environment = $project->environments()->where('uuid', $environmentUuid)->firstOrFail();
        $environment->setRelation('project', $project);

        return $environment;
    }

    /**
     * A shared variable of the session team; the policy decides the rest.
     */
    private function findVariable(int $id): SharedEnvironmentVariable
    {
        return SharedEnvironmentVariable::query()->where('team_id', currentTeam()->id)->findOrFail($id);
    }

    /**
     * @return array<string, string>
     */
    private function routeParameters(string $scope, Team|Project|Environment|Server $owner): array
    {
        return match ($scope) {
            'project' => ['project_uuid' => $owner->uuid],
            'environment' => ['project_uuid' => $owner->project->uuid, 'environment_uuid' => $owner->uuid],
            'server' => ['server_uuid' => $owner->uuid],
            default => [],
        };
    }

    /**
     * The page search items of components/shared-variables/sidebar.blade.php.
     *
     * @return list<array<string, mixed>>
     */
    private function searchItems(Request $request): array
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
     * The text fields of a variable must be strings: an array would fail the string cast with a 500, not a 422.
     */
    private function rejectNonStringInput(Request $request): void
    {
        foreach (['key', 'value', 'comment', 'newLockedValue'] as $field) {
            $value = $request->input($field);
            if ($value !== null && ! is_scalar($value)) {
                throw ValidationException::withMessages([$field => 'The '.$field.' field must be a string.']);
            }
        }
    }
}
