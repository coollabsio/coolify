<?php

namespace App\Http\Controllers\Web\Resource;

use App\Models\Application;
use App\Models\Environment;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\Project;
use App\Models\Service;
use App\Models\User;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Http\Request;

/**
 * The application, standalone database, service, cluster application (or cluster database), or cluster stack of a
 * configuration route, looked up like the mount() of Livewire Project\{Application,Database,Service}\Configuration and
 * Project\{ClusterApplication,ClusterStack}\Show: the project in the current team, its environment, and the resource in
 * that environment. Each miss is a 404 (ModelNotFoundException).
 *
 * Section endpoints call fromRequest() and then authorize on $resource with the ability of the Livewire method.
 */
final class ConfigurationResource
{
    /** The route parameter with the uuid of the resource, by type. */
    private const ROUTE_PARAMETERS = [
        'application' => 'application_uuid',
        'database' => 'database_uuid',
        'service' => 'service_uuid',
        'cluster-application' => 'workload_uuid',
        'cluster-stack' => 'stack_uuid',
    ];

    /**
     * @param  'application'|'database'|'service'|'cluster-application'|'cluster-stack'  $type
     */
    private function __construct(
        public readonly string $type,
        public readonly Project $project,
        public readonly Environment $environment,
        public readonly Model $resource,
    ) {}

    /**
     * The resource of a route under project/{project_uuid}/environment/{environment_uuid}/{type}/{…_uuid}. A cluster
     * type is a 404 while Nodes are off and none exist, like in the Livewire mount().
     */
    public static function fromRequest(Request $request): self
    {
        $route = $request->route();
        $type = collect(self::ROUTE_PARAMETERS)->search(fn (string $parameter): bool => filled($route?->parameter($parameter)));
        if ($type === false) {
            throw (new ModelNotFoundException)->setModel(Application::class);
        }
        abort_if(self::isClusterType($type) && ! nodesInUse(), 404);

        $team = currentTeam();
        if (! $team) {
            throw (new ModelNotFoundException)->setModel(Project::class);
        }
        $project = $team->projects()
            ->select('id', 'uuid', 'name', 'team_id')
            ->where('uuid', $route->parameter('project_uuid'))
            ->firstOrFail();
        $environment = $project->environments()
            ->select('id', 'uuid', 'name', 'project_id')
            ->where('uuid', $route->parameter('environment_uuid'))
            ->firstOrFail();

        $resource = match ($type) {
            'application' => $environment->applications()
                ->with(['destination.server'])
                ->where('uuid', $route->parameter('application_uuid'))
                ->firstOrFail(),
            // Environment::databases() is a collection of every database type.
            'database' => $environment->databases()->firstWhere('uuid', $route->parameter('database_uuid'))
                ?? throw (new ModelNotFoundException)->setModel(Model::class),
            'service' => $environment->services()
                ->where('uuid', $route->parameter('service_uuid'))
                ->firstOrFail(),
            'cluster-application', 'cluster-stack' => ($type === 'cluster-stack' ? NodeStack::query() : NodeWorkload::query())
                ->where('team_id', $team->id)
                ->where('project_id', $project->id)
                ->where('environment_id', $environment->id)
                ->where('uuid', $route->parameter(self::ROUTE_PARAMETERS[$type]))
                ->firstOrFail(),
        };

        $resource->setRelation('environment', $environment);
        $environment->setRelation('project', $project);
        if (self::isClusterType($type)) {
            $resource->setRelation('project', $project);
        }

        return new self($type, $project, $environment, $resource);
    }

    /**
     * The resource of a layout endpoint (resources/layout/{type}/{uuid}), which is not under the project route so that
     * SwitchToResourceTeam does not switch the session team on a poll. Like a mounted Livewire component, it keeps
     * working after a team switch in another tab: the resource is looked up in every team of the user.
     *
     * @param  'application'|'database'|'service'|'cluster-application'|'cluster-stack'  $type
     */
    public static function fromUuid(string $type, string $uuid, User $user): self
    {
        $teamIds = $user->teams()->pluck('teams.id');
        $inTeams = fn ($query) => $query->whereHas('environment.project', fn ($project) => $project->whereIn('team_id', $teamIds));

        abort_if(self::isClusterType($type) && ! nodesInUse(), 404);

        $resource = match ($type) {
            'cluster-application' => $inTeams(NodeWorkload::query()->where('uuid', $uuid)->whereIn('team_id', $teamIds))->first(),
            'cluster-stack' => $inTeams(NodeStack::query()->where('uuid', $uuid)->whereIn('team_id', $teamIds))->first(),
            'application' => $inTeams(Application::query()->where('uuid', $uuid))->first(),
            'service' => $inTeams(Service::query()->where('uuid', $uuid))->first(),
            'database' => collect(STANDALONE_DATABASE_MODELS)
                ->lazy()
                ->map(fn (string $model) => $inTeams($model::query()->where('uuid', $uuid))->first())
                ->first(fn ($database) => $database !== null),
            default => null,
        };
        if (! $resource) {
            throw (new ModelNotFoundException)->setModel(Model::class);
        }

        $environment = $resource->environment;
        $project = $environment->project;

        return new self($type, $project, $environment, $resource);
    }

    /**
     * A cluster application, cluster database, or cluster stack (ClusterResourceLayout, ClusterResourceLive).
     */
    public static function isClusterType(string $type): bool
    {
        return in_array($type, ['cluster-application', 'cluster-stack'], true);
    }

    public function isCluster(): bool
    {
        return self::isClusterType($this->type);
    }

    /**
     * The route parameters of the configuration routes of this resource.
     *
     * @return array<string, string> project_uuid, environment_uuid, and the uuid parameter of the type (ROUTE_PARAMETERS).
     */
    public function routeParameters(): array
    {
        return [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            self::ROUTE_PARAMETERS[$this->type] => $this->resource->uuid,
        ];
    }
}
