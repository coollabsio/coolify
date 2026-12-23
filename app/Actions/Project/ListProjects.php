<?php

namespace App\Actions\Project;

use App\Models\Application;
use App\Models\Project;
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
use App\Models\User;
use App\Services\GoProjectSummaries;
use Illuminate\Support\Collection;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The projects of the current team, as the project list shows them. The Livewire page (Livewire\Project\Index)
 * and its Svelte version (Web\ProjectController::index()) use this action.
 */
class ListProjects
{
    use AsAction;

    private const array RESOURCE_MODELS = [
        'applications' => Application::class,
        'services' => Service::class,
        'postgresqls' => StandalonePostgresql::class,
        'redis' => StandaloneRedis::class,
        'keydbs' => StandaloneKeydb::class,
        'dragonflies' => StandaloneDragonfly::class,
        'clickhouses' => StandaloneClickhouse::class,
        'influxdbs' => StandaloneInfluxdb::class,
        'mongodbs' => StandaloneMongodb::class,
        'mysqls' => StandaloneMysql::class,
        'mariadbs' => StandaloneMariadb::class,
        'sqlites' => StandaloneSqlite::class,
    ];

    // Keep the session, policy checks, Inertia links and Classic page in PHP.
    public function withGoSummaries(User $user, string $binary): ?Collection
    {
        $projects = Project::ownedByCurrentTeam()
            ->with(['environments:id,uuid,name,project_id'])
            ->get();
        if ($projects->isEmpty()) {
            return null;
        }

        $summaries = app(GoProjectSummaries::class)->read($binary, $user, $projects);
        if ($summaries === null) {
            return null;
        }

        return $projects->map(fn (Project $project) => $this->item(
            $project, $user, false, $summaries[$project->uuid]['servers'], $summaries[$project->uuid]['count']
        ));
    }

    public function handle(User $user, bool $absolute = true): Collection
    {
        $projects = Project::ownedByCurrentTeam()
            ->with(['environments:id,uuid,name,project_id'])
            ->withCount(array_keys(self::RESOURCE_MODELS))
            ->get();
        $serverNames = $this->loadServerNames($projects);

        return $projects->map(fn (Project $project) => $this->item($project, $user, $absolute, $serverNames[$project->uuid] ?? []));
    }

    /**
     * Load the distinct names of the servers that the resources of each project run on,
     * including the additional servers of applications.
     *
     * @return array<string, list<string>>
     */
    private function loadServerNames(Collection $projects): array
    {
        $projectUuidById = $projects->pluck('uuid', 'id');
        $projectUuidByEnvironment = $projects
            ->flatMap(fn (Project $project) => $project->environments)
            ->mapWithKeys(fn ($environment) => [$environment->id => $projectUuidById[$environment->project_id]]);

        if ($projectUuidByEnvironment->isEmpty()) {
            return [];
        }

        $environmentIds = $projectUuidByEnvironment->keys()->all();

        // Skip resource tables that the project counts already show are empty.
        $models = collect(self::RESOURCE_MODELS)->filter(fn (string $model, string $relation) => $projects->sum($relation.'_count') > 0);
        $resources = $models->flatMap(fn (string $model) => $model::query()
            ->whereIn('environment_id', $environmentIds)
            ->toBase()->get(['environment_id', 'destination_type', 'destination_id']));

        $serverIdByDestination = [];
        foreach ($resources->groupBy('destination_type') as $type => $rows) {
            if (! in_array($type, [StandaloneDocker::class, SwarmDocker::class], true)) {
                continue;
            }
            foreach ($type::query()->whereIn('id', $rows->pluck('destination_id')->unique())->pluck('server_id', 'id') as $id => $serverId) {
                $serverIdByDestination["{$type}:{$id}"] = $serverId;
            }
        }

        $serverIdsByProject = [];
        foreach ($resources as $resource) {
            $serverId = $serverIdByDestination["{$resource->destination_type}:{$resource->destination_id}"] ?? null;
            if ($serverId !== null) {
                $serverIdsByProject[$projectUuidByEnvironment[$resource->environment_id]][] = $serverId;
            }
        }

        if ($models->has('applications')) {
            $applicationsWithAdditionalServers = Application::query()
                ->whereIn('environment_id', $environmentIds)
                ->whereHas('additional_servers')
                ->with('additional_servers:servers.id')
                ->get(['id', 'environment_id']);
            foreach ($applicationsWithAdditionalServers as $application) {
                foreach ($application->additional_servers as $server) {
                    $serverIdsByProject[$projectUuidByEnvironment[$application->environment_id]][] = $server->id;
                }
            }
        }

        $serverNameById = Server::query()
            ->where('team_id', currentTeam()->id)
            ->whereIn('id', collect($serverIdsByProject)->flatten()->unique()->values())
            ->pluck('name', 'id');

        return collect($serverIdsByProject)
            ->map(fn (array $serverIds) => collect($serverIds)
                ->unique()
                ->map(fn (int $serverId) => $serverNameById[$serverId] ?? null)
                ->reject(fn (?string $name) => $name === null)
                ->unique()
                ->sort(SORT_NATURAL | SORT_FLAG_CASE)
                ->values()
                ->all())
            ->all();
    }

    /**
     * @return array{uuid: string, name: string, description: string|null, iconUrl: string|null, href: string, environmentCount: int, resourceCount: int, serverNames: list<string>, createdAt: string, settingsHref: string|null, addResourceHref: string|null}
     */
    private function item(Project $project, User $user, bool $absolute, array $serverNames, ?int $resourceCount = null): array
    {
        $firstEnvironment = $project->environments->first();

        return [
            'uuid' => $project->uuid,
            'name' => $project->name,
            'description' => $project->description,
            'iconUrl' => $project->icon_path ? project_icon_url($project) : null,
            'href' => $project->navigateTo($absolute),
            'environmentCount' => $project->environments->count(),
            'resourceCount' => $resourceCount ?? collect(array_keys(self::RESOURCE_MODELS))->sum(fn (string $relation): int => (int) $project->{$relation.'_count'}),
            'serverNames' => $serverNames,
            'createdAt' => $project->created_at?->format('M j, Y') ?? '-',
            'settingsHref' => $user->can('update', $project)
                ? route('project.edit', ['project_uuid' => $project->uuid], $absolute)
                : null,
            'addResourceHref' => $firstEnvironment && $user->can('createAnyResource', [$firstEnvironment])
                ? route('project.resource.create', [
                    'project_uuid' => $project->uuid,
                    'environment_uuid' => $firstEnvironment->uuid,
                ], $absolute)
                : null,
        ];
    }
}
