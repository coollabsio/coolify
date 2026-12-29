<?php

namespace App\Services\Access;

use App\Enums\AccessLevel;
use App\Enums\AccessScope;
use App\Models\Application;
use App\Models\Environment;
use App\Models\Node;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\PersonalAccessToken;
use App\Models\Project;
use App\Models\Scopes\VisibleThroughAccessGrants;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDocker;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneInfluxdb;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\StandaloneSqlite;
use App\Models\SwarmDocker;
use App\Models\Team;
use App\Models\User;
use Closure;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Collection;

/**
 * Decides what a user, and the API token of the current request, can see and do.
 *
 * Owners and admins of a team have full access there. A member has the grants on their
 * `team_user.access` row; a member without stored grants keeps the old behavior (team-wide read).
 * A token with `scopes` adds a second layer: both layers must allow an action.
 */
class AccessResolver
{
    /**
     * Resources inside an environment that run on a v4 server destination.
     *
     * @var list<class-string<Model>>
     */
    public const SERVER_RESOURCE_MODELS = [
        Application::class,
        Service::class,
        StandalonePostgresql::class,
        StandaloneMysql::class,
        StandaloneMariadb::class,
        StandaloneMongodb::class,
        StandaloneRedis::class,
        StandaloneKeydb::class,
        StandaloneDragonfly::class,
        StandaloneClickhouse::class,
        StandaloneInfluxdb::class,
        StandaloneSqlite::class,
    ];

    /**
     * Resources inside an environment that run on the Nodes of a cluster.
     *
     * @var list<class-string<Model>>
     */
    public const CLUSTER_RESOURCE_MODELS = [
        NodeWorkload::class,
        NodeStack::class,
    ];

    /**
     * Models that a resource grant can name.
     *
     * @var list<class-string<Model>>
     */
    public const RESOURCE_MODELS = [...self::SERVER_RESOURCE_MODELS, ...self::CLUSTER_RESOURCE_MODELS];

    /** @var array<string, AccessGrants> */
    private array $layers = [];

    /** @var array<int, array{0: int, 1: int}|null> team and project of each located environment */
    private array $environmentLocations = [];

    private bool $resolving = false;

    private int $unscopedDepth = 0;

    public function isResolving(): bool
    {
        return $this->resolving || $this->unscopedDepth > 0;
    }

    /**
     * Run the callback with VisibleThroughAccessGrants turned off, also for nested relations.
     * Only for checks that must see every row in the team, such as domain and port conflicts.
     *
     * @template T
     *
     * @param  Closure(): T  $callback
     * @return T
     */
    public function withoutVisibilityScope(Closure $callback): mixed
    {
        $this->unscopedDepth++;
        try {
            return $callback();
        } finally {
            $this->unscopedDepth--;
        }
    }

    public function flush(): void
    {
        $this->layers = [];
        $this->environmentLocations = [];
    }

    /**
     * The levels a member without stored grants has.
     *
     * @return list<Grant>
     */
    public static function defaultMemberGrants(): array
    {
        return [Grant::team([AccessLevel::Read])];
    }

    /**
     * @return list<Grant>|null null when the token is not limited to scopes
     */
    public static function tokenGrants(PersonalAccessToken $token): ?array
    {
        $scopes = $token->scopes;
        if ($scopes === null) {
            return null;
        }

        $abilities = $token->abilities ?? [];
        $levels = AccessLevel::parseMany($abilities);
        // Scopes only pick what a terminal token reaches: its abilities still allow only the exec endpoints, and layers only narrow access.
        if ($levels === [] && in_array('terminal', $abilities, true)) {
            $levels = [AccessLevel::Read];
        }

        return array_map(
            fn (Grant $scope) => new Grant($scope->scope, $scope->uuid, $levels),
            Grant::listFrom($scopes),
        );
    }

    /**
     * @return list<Grant>|null null for owners and admins, who have no limits in the team
     */
    public function memberGrants(User $user, int $teamId): ?array
    {
        $membership = $this->membership($user, $teamId);
        if ($membership === null) {
            return [];
        }

        return self::grantsOfMembership($membership);
    }

    /**
     * @param  object  $membership  a `team_user` row
     * @return list<Grant>|null null for owners and admins
     */
    private static function grantsOfMembership(object $membership): ?array
    {
        $role = $membership->role ?? null;
        if ($role === 'admin' || $role === 'owner') {
            return null;
        }

        $stored = $membership->access ?? null;
        if ($stored === null) {
            return self::defaultMemberGrants();
        }

        return array_values(array_filter(Grant::listFrom($stored), fn (Grant $grant) => $grant->scope !== AccessScope::Server));
    }

    private function isMember(User $user, int $teamId): bool
    {
        return $this->membership($user, $teamId) !== null;
    }

    /**
     * The `team_user` row of the user. It uses the loaded `teams` relation, the same data `isAdminOfTeam()`
     * reads, but it never loads that relation itself: list queries call this early in a request, and a
     * relation cached then would hide a role change made later in the same request.
     */
    private function membership(User $user, int $teamId): ?object
    {
        if ($user->relationLoaded('teams')) {
            return $user->teams->firstWhere('id', $teamId)?->pivot;
        }

        return $user->teams()->where('teams.id', $teamId)->first()?->pivot;
    }

    public function allows(User $user, AccessLevel $level, Model $target): bool
    {
        $location = $this->locate($target);
        if ($location === null) {
            return false;
        }

        [$teamId, $projectId, $environmentId, $resourceUuid] = $location;

        foreach ($this->layersFor($user, $teamId) as $layer) {
            if (! $layer->allows($level, $projectId, $environmentId, $resourceUuid)) {
                return false;
            }
        }

        return $this->isMember($user, $teamId);
    }

    /**
     * True when the user can open a project or environment: it is granted, or it contains a granted
     * environment or resource. Opening shows only the children the user can see.
     */
    public function canOpen(User $user, Project|Environment $target): bool
    {
        $location = $this->locate($target);
        if ($location === null) {
            return false;
        }

        [$teamId, $projectId, $environmentId] = $location;

        foreach ($this->layersFor($user, $teamId) as $layer) {
            $visible = $target instanceof Project
                ? in_array($projectId, $layer->visibleProjectIds(), true)
                : in_array($environmentId, $layer->visibleEnvironmentIds(), true);
            if (! $layer->coversWholeTeam() && ! $visible) {
                return false;
            }
        }

        return $this->isMember($user, $teamId);
    }

    /**
     * True when the user (and the current token) can act on the whole team, not only on some projects.
     */
    public function coversWholeTeam(User $user, int $teamId): bool
    {
        foreach ($this->layersFor($user, $teamId) as $layer) {
            if (! $layer->coversWholeTeam()) {
                return false;
            }
        }

        return true;
    }

    /**
     * True when the user (and the current token) has the level on the whole team, for actions without a target
     * inside the team, such as creating a project.
     */
    public function allowsTeamWide(User $user, AccessLevel $level, int $teamId): bool
    {
        foreach ($this->layersFor($user, $teamId) as $layer) {
            if (! $layer->allows($level)) {
                return false;
            }
        }

        return $this->isMember($user, $teamId);
    }

    /**
     * UUIDs of the servers whose server endpoints the user (and the current token) can use through token server
     * grants, or null when every layer covers the whole team.
     *
     * @return list<string>|null
     */
    public function scopedServerUuids(User $user, int $teamId): ?array
    {
        $uuids = null;
        foreach ($this->layersFor($user, $teamId) as $layer) {
            if ($layer->coversWholeTeam()) {
                continue;
            }
            $uuids = $uuids === null ? $layer->serverUuids() : array_values(array_intersect($uuids, $layer->serverUuids()));
        }

        return $uuids;
    }

    /**
     * True when a member of the team can change the resource, but not the whole team.
     */
    public function hasLimitedWriter(Model $resource): bool
    {
        $location = $this->locate($resource);
        if ($location === null) {
            return false;
        }
        [$teamId, $projectId, $environmentId, $resourceUuid] = $location;

        return (Team::query()->find($teamId)?->members()->get() ?? collect())->contains(function (User $member) use ($teamId, $projectId, $environmentId, $resourceUuid): bool {
            $grants = self::grantsOfMembership($member->pivot);
            $layer = $grants === null ? null : $this->cachedLayer($teamId, $grants);

            return $layer !== null
                && $layer->allows(AccessLevel::Write, $projectId, $environmentId, $resourceUuid)
                && ! $layer->allows(AccessLevel::Write);
        });
    }

    /**
     * True when the user (and the current token) has the level on at least one resource that runs on the server,
     * as its main destination or as an additional server of an application. A layer with the level on the server
     * itself (a token server grant) needs no such resource.
     */
    public function allowsOnServer(User $user, AccessLevel $level, Server $server): bool
    {
        $teamId = (int) $server->team_id;
        if (! $this->isMember($user, $teamId)) {
            return false;
        }

        $layers = array_values(array_filter(
            $this->layersFor($user, $teamId),
            fn (AccessGrants $layer) => ! $layer->allowsServer($level, $server->uuid),
        ));
        if ($layers === []) {
            return true;
        }

        $environmentProjects = $this->teamEnvironments($teamId)->pluck('environments.project_id', 'environments.id')->all();
        if ($environmentProjects === []) {
            return false;
        }

        foreach (self::SERVER_RESOURCE_MODELS as $modelClass) {
            $resources = $modelClass::withoutGlobalScope(VisibleThroughAccessGrants::class)
                ->whereIn('environment_id', array_keys($environmentProjects))
                ->where(function (Builder $query) use ($modelClass, $server) {
                    $query->whereHasMorph('destination', [StandaloneDocker::class, SwarmDocker::class], fn (Builder $destination) => $destination->where('server_id', $server->id));
                    if ($modelClass === Application::class) {
                        $query->orWhereHas('additional_servers', fn (Builder $servers) => $servers->whereKey($server->id));
                    }
                })
                ->get(['uuid', 'environment_id']);

            if ($this->anyAllowed($layers, $level, $environmentProjects, $resources)) {
                return true;
            }
        }

        return false;
    }

    /**
     * True when the user (and the current token) has the level on at least one cluster resource that is placed
     * on the Node. A preview counts for its parent, and a stack service for its stack.
     */
    public function allowsOnNode(User $user, AccessLevel $level, Node $node): bool
    {
        $teamId = (int) $node->team_id;
        if (! $this->isMember($user, $teamId)) {
            return false;
        }

        $layers = $this->layersFor($user, $teamId);
        if ($layers === []) {
            return true;
        }

        $environmentProjects = $this->teamEnvironments($teamId)->pluck('environments.project_id', 'environments.id')->all();
        if ($environmentProjects === []) {
            return false;
        }

        $targets = NodeWorkload::withoutGlobalScope(VisibleThroughAccessGrants::class)
            ->where('team_id', $teamId)
            ->whereHas('nodes', fn (Builder $nodes) => $nodes->whereKey($node->id))
            ->with(['previewOf', 'stack'])
            ->get()
            ->map(fn (NodeWorkload $workload) => $workload->accessTarget())
            ->filter(fn (?Model $target) => $target !== null && isset($environmentProjects[(int) $target->getAttribute('environment_id')]));

        return $this->anyAllowed($layers, $level, $environmentProjects, $targets);
    }

    /**
     * @param  list<AccessGrants>  $layers
     * @param  array<int, int>  $environmentProjects  environment ID => project ID
     * @param  iterable<Model>  $resources  with `uuid` and `environment_id`
     */
    private function anyAllowed(array $layers, AccessLevel $level, array $environmentProjects, iterable $resources): bool
    {
        foreach ($resources as $resource) {
            $environmentId = (int) $resource->getAttribute('environment_id');
            $projectId = $environmentProjects[$environmentId];
            $allowed = true;
            foreach ($layers as $layer) {
                if (! $layer->allows($level, $projectId, $environmentId, $resource->getAttribute('uuid'))) {
                    $allowed = false;
                    break;
                }
            }
            if ($allowed) {
                return true;
            }
        }

        return false;
    }

    /**
     * The rows of a resource model that a resource grant can name. Previews and stack services are not
     * grantable: they follow the grants of their parent application or stack.
     *
     * @param  class-string<Model>  $modelClass
     */
    public static function grantableResources(string $modelClass): Builder
    {
        $query = $modelClass::query();
        if ($modelClass === NodeWorkload::class) {
            $query->whereNull('preview_of_id')->whereNull('node_stack_id');
        }

        return $query;
    }

    /**
     * The grantable resources of the environments, for the grant pickers. Cluster resources carry their kind
     * in the label, such as `nginx (Cluster application)`.
     *
     * @param  iterable<int>  $environmentIds
     * @param  bool  $onlyVisible  apply the access grants of the current user
     * @return Collection<int, array{uuid: string, name: string, environment_id: int}>
     */
    public static function grantableResourceOptions(iterable $environmentIds, bool $onlyVisible): Collection
    {
        $environmentIds = collect($environmentIds)->all();

        return collect(self::RESOURCE_MODELS)->flatMap(function (string $modelClass) use ($environmentIds, $onlyVisible) {
            $query = self::grantableResources($modelClass)->whereIn('environment_id', $environmentIds);
            if (! $onlyVisible) {
                $query->withoutGlobalScope(VisibleThroughAccessGrants::class);
            }

            return $query->get()->map(fn (Model $resource) => [
                'uuid' => (string) $resource->getAttribute('uuid'),
                'name' => match (true) {
                    $resource instanceof NodeStack => $resource->name.' (Cluster stack)',
                    $resource instanceof NodeWorkload => $resource->name.($resource->isDatabase() ? ' (Cluster database)' : ' (Cluster application)'),
                    default => (string) $resource->getAttribute('name'),
                },
                'environment_id' => (int) $resource->getAttribute('environment_id'),
            ]);
        })->values();
    }

    /**
     * True when the user has every level of every grant, at that scope or above it.
     * A token can never get more access than the user who owns it.
     *
     * @param  list<Grant>  $grants
     */
    public function userHolds(User $user, int $teamId, array $grants): bool
    {
        $memberGrants = $this->memberGrants($user, $teamId);
        if ($memberGrants === null) {
            return true;
        }

        $layer = $this->resolve($teamId, $memberGrants);

        foreach ($grants as $grant) {
            $location = $this->locateScope($teamId, $grant);
            if ($location === null) {
                return false;
            }
            [$projectId, $environmentId, $resourceUuid] = $location;

            foreach ($grant->levels as $level) {
                if (! $layer->allows($level, $projectId, $environmentId, $resourceUuid)) {
                    return false;
                }
            }
        }

        return true;
    }

    /**
     * Layers of the authenticated user (and token) in their current team, for list queries.
     * The token team comes first: the canvas API runs with the session, but its token is for the canvas team.
     *
     * @return list<AccessGrants>
     */
    public function currentLayers(): array
    {
        if ($this->resolving) {
            return [];
        }

        $user = auth()->user();
        if (! $user instanceof User) {
            return [];
        }

        $teamId = $this->currentTeamId($user);
        if ($teamId === null) {
            return [];
        }
        // A user who is no longer in the team sees nothing there, instead of every row.
        if (! $this->isMember($user, $teamId)) {
            return [$this->resolve($teamId, [])];
        }

        return $this->layersFor($user, $teamId);
    }

    /**
     * Member layers of the authenticated user in their other teams that do not cover the whole team, for list
     * queries. A page stays open when the session switches to another team and keeps loading records by the team
     * of its resource, so the grants of that team must still hide the rest of it.
     *
     * @return array<int, AccessGrants> team ID => layer
     */
    public function otherTeamLayers(): array
    {
        if ($this->resolving) {
            return [];
        }

        $user = auth()->user();
        if (! $user instanceof User) {
            return [];
        }

        $currentTeamId = $this->currentTeamId($user);
        // Like membership(): use the loaded relation, but never load it here.
        $teams = $user->relationLoaded('teams') ? $user->teams : $user->teams()->get();

        $layers = [];
        foreach ($teams as $team) {
            $teamId = (int) $team->id;
            $memberGrants = self::grantsOfMembership($team->pivot);
            if ($teamId === $currentTeamId || $memberGrants === null) {
                continue;
            }

            $layer = $this->cachedLayer($teamId, $memberGrants);
            if (! $layer->coversWholeTeam()) {
                $layers[$teamId] = $layer;
            }
        }

        return $layers;
    }

    private function currentTeamId(User $user): ?int
    {
        $teamId = data_get($user->currentAccessToken(), 'team_id') ?? data_get(session('currentTeam'), 'id');

        return $teamId === null ? null : (int) $teamId;
    }

    /**
     * @return list<AccessGrants>
     */
    public function layersFor(User $user, int $teamId): array
    {
        $layers = [];

        $memberGrants = $this->memberGrants($user, $teamId);
        if ($memberGrants !== null) {
            $layers[] = $this->cachedLayer($teamId, $memberGrants);
        }

        $token = $user->is(auth()->user()) ? $user->currentAccessToken() : null;
        if ($token instanceof PersonalAccessToken && (int) $token->team_id === $teamId) {
            $tokenGrants = self::tokenGrants($token);
            if ($tokenGrants !== null) {
                $layers[] = $this->cachedLayer($teamId, $tokenGrants);
            }
        }

        return $layers;
    }

    /**
     * @param  list<Grant>  $grants
     */
    private function cachedLayer(int $teamId, array $grants): AccessGrants
    {
        $key = $teamId.':'.md5(json_encode(Grant::listToArray($grants)));

        return $this->layers[$key] ??= $this->resolve($teamId, $grants);
    }

    /**
     * Resolve grant UUIDs to IDs inside the team. Grants that point outside the team are dropped.
     *
     * @param  list<Grant>  $grants
     */
    public function resolve(int $teamId, array $grants): AccessGrants
    {
        $this->resolving = true;
        try {
            return $this->build($teamId, $grants);
        } finally {
            $this->resolving = false;
        }
    }

    /**
     * @param  list<Grant>  $grants
     */
    private function build(int $teamId, array $grants): AccessGrants
    {
        $teamLevels = [];
        $byScope = [AccessScope::Project->value => [], AccessScope::Environment->value => [], AccessScope::Resource->value => [], AccessScope::Server->value => []];

        foreach ($grants as $grant) {
            if ($grant->levels === []) {
                continue;
            }
            if ($grant->scope === AccessScope::Team) {
                $teamLevels += AccessGrants::expand($grant->levels);

                continue;
            }
            $existing = $byScope[$grant->scope->value][$grant->uuid] ?? [];
            $byScope[$grant->scope->value][$grant->uuid] = $existing + AccessGrants::expand($grant->levels);
        }

        $projectLevels = [];
        $projectEnvironmentIds = [];
        if ($byScope[AccessScope::Project->value] !== []) {
            $projects = Project::withoutGlobalScope(VisibleThroughAccessGrants::class)
                ->where('team_id', $teamId)
                ->whereIn('uuid', array_keys($byScope[AccessScope::Project->value]))
                ->get(['id', 'uuid']);
            foreach ($projects as $project) {
                $projectLevels[$project->id] = $byScope[AccessScope::Project->value][$project->uuid];
            }
            $projectEnvironmentIds = Environment::withoutGlobalScope(VisibleThroughAccessGrants::class)
                ->whereIn('project_id', array_keys($projectLevels))
                ->pluck('id')
                ->all();
        }

        $environmentLevels = [];
        $environmentProjects = [];
        if ($byScope[AccessScope::Environment->value] !== []) {
            $environments = $this->teamEnvironments($teamId)
                ->whereIn('environments.uuid', array_keys($byScope[AccessScope::Environment->value]))
                ->get(['environments.id', 'environments.uuid', 'environments.project_id']);
            foreach ($environments as $environment) {
                $environmentLevels[$environment->id] = $byScope[AccessScope::Environment->value][$environment->uuid];
                $environmentProjects[$environment->id] = $environment->project_id;
            }
        }

        $resourceLevels = [];
        $resourceEnvironments = [];
        $resourceUuids = array_keys($byScope[AccessScope::Resource->value]);
        if ($resourceUuids !== []) {
            $teamEnvironmentProjects = $this->teamEnvironments($teamId)->pluck('environments.project_id', 'environments.id')->all();
            foreach (self::RESOURCE_MODELS as $modelClass) {
                $resources = self::grantableResources($modelClass)
                    ->withoutGlobalScope(VisibleThroughAccessGrants::class)
                    ->whereIn('uuid', $resourceUuids)
                    ->whereIn('environment_id', array_keys($teamEnvironmentProjects))
                    ->get(['uuid', 'environment_id']);
                foreach ($resources as $resource) {
                    $resourceLevels[$resource->uuid] = $byScope[AccessScope::Resource->value][$resource->uuid];
                    $resourceEnvironments[$resource->uuid] = $resource->environment_id;
                    $environmentProjects[$resource->environment_id] = $teamEnvironmentProjects[$resource->environment_id];
                }
            }
        }

        $serverLevels = [];
        if ($byScope[AccessScope::Server->value] !== []) {
            $serverUuids = Server::query()
                ->where('team_id', $teamId)
                ->whereIn('uuid', array_keys($byScope[AccessScope::Server->value]))
                ->pluck('uuid');
            foreach ($serverUuids as $serverUuid) {
                $serverLevels[$serverUuid] = $byScope[AccessScope::Server->value][$serverUuid];
            }
        }

        return new AccessGrants(
            $teamLevels,
            $projectLevels,
            $environmentLevels,
            $resourceLevels,
            $environmentProjects,
            $resourceEnvironments,
            $projectEnvironmentIds,
            $serverLevels,
        );
    }

    private function teamEnvironments(int $teamId): Builder
    {
        return Environment::withoutGlobalScope(VisibleThroughAccessGrants::class)
            ->join('projects', 'projects.id', '=', 'environments.project_id')
            ->where('projects.team_id', $teamId);
    }

    /**
     * @return array{0: int, 1: int|null, 2: int|null, 3: string|null}|null team, project, environment, resource UUID
     */
    private function locate(Model $target): ?array
    {
        if ($target instanceof Project) {
            return [$target->team_id, $target->id, null, null];
        }
        // A preview has the access of its parent (decision 0025), and a stack service the access of its stack.
        if ($target instanceof NodeWorkload) {
            $target = $target->accessTarget();
            if ($target === null) {
                return null;
            }
        }

        $environmentId = $target instanceof Environment ? $target->id : $target->getAttribute('environment_id');
        if ($environmentId === null) {
            return null;
        }

        if (! array_key_exists($environmentId, $this->environmentLocations)) {
            $this->resolving = true;
            try {
                $environment = Environment::withoutGlobalScope(VisibleThroughAccessGrants::class)
                    ->with(['project' => fn ($query) => $query->withoutGlobalScope(VisibleThroughAccessGrants::class)])
                    ->find($environmentId);
            } finally {
                $this->resolving = false;
            }

            $this->environmentLocations[$environmentId] = $environment?->project === null
                ? null
                : [$environment->project->team_id, $environment->project_id];
        }

        $location = $this->environmentLocations[$environmentId];
        if ($location === null) {
            return null;
        }

        $resourceUuid = $target instanceof Environment ? null : $target->getAttribute('uuid');

        return [$location[0], $location[1], (int) $environmentId, $resourceUuid];
    }

    /**
     * A server grant needs the level on the whole team, so a token never gets server access that the user lacks.
     *
     * @return array{0: int|null, 1: int|null, 2: string|null}|null project, environment, resource UUID
     */
    private function locateScope(int $teamId, Grant $grant): ?array
    {
        if ($grant->scope === AccessScope::Team || $grant->scope === AccessScope::Server) {
            return [null, null, null];
        }

        $layer = $this->resolve($teamId, [new Grant($grant->scope, $grant->uuid, [AccessLevel::Read])]);

        return match ($grant->scope) {
            AccessScope::Project => ($layer->visibleProjectIds()[0] ?? null) === null ? null : [$layer->visibleProjectIds()[0], null, null],
            AccessScope::Environment => ($layer->fullEnvironmentIds()[0] ?? null) === null ? null : [$layer->visibleProjectIds()[0], $layer->fullEnvironmentIds()[0], null],
            AccessScope::Resource => $layer->resourceUuids() === [] ? null : [$layer->visibleProjectIds()[0], $layer->visibleEnvironmentIds()[0], $grant->uuid],
            AccessScope::Team, AccessScope::Server => null,
        };
    }
}
