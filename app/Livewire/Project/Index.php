<?php

namespace App\Livewire\Project;

use App\Livewire\Concerns\RemembersCanvasView;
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
use Illuminate\Contracts\View\View;
use Livewire\Component;

class Index extends Component
{
    use RemembersCanvasView;

    private const RESOURCE_MODELS = [
        Application::class,
        Service::class,
        StandalonePostgresql::class,
        StandaloneRedis::class,
        StandaloneKeydb::class,
        StandaloneDragonfly::class,
        StandaloneClickhouse::class,
        StandaloneInfluxdb::class,
        StandaloneMongodb::class,
        StandaloneMysql::class,
        StandaloneMariadb::class,
        StandaloneSqlite::class,
    ];

    private const DESTINATION_MODELS = [StandaloneDocker::class, SwarmDocker::class];

    public $projects;

    /** @var array<string, list<string>> Server names keyed by project UUID. */
    public array $serverNames = [];

    public function mount(): void
    {
        if ($this->prefersCanvasView('projects')) {
            $this->redirectRoute('project.canvas.index', navigate: true);

            return;
        }

        // Only load what the page renders. Servers/private keys were previously
        // hydrated into public Livewire state but never used by the view.
        $this->projects = Project::ownedByCurrentTeam()
            ->with(['environments:id,uuid,name,project_id'])
            ->withCount([
                'applications',
                'services',
                'postgresqls',
                'redis',
                'keydbs',
                'dragonflies',
                'clickhouses',
                'influxdbs',
                'mongodbs',
                'mysqls',
                'mariadbs',
                'sqlites',
            ])
            ->get();

        $this->serverNames = $this->loadServerNames();
    }

    /**
     * Load the distinct names of the servers that the resources of each project run on,
     * including the additional servers of applications.
     *
     * @return array<string, list<string>>
     */
    private function loadServerNames(): array
    {
        $projectUuidById = $this->projects->pluck('uuid', 'id');
        $projectUuidByEnvironment = $this->projects
            ->flatMap(fn (Project $project) => $project->environments)
            ->mapWithKeys(fn ($environment) => [$environment->id => $projectUuidById[$environment->project_id]]);

        if ($projectUuidByEnvironment->isEmpty()) {
            return [];
        }

        $environmentIds = $projectUuidByEnvironment->keys()->all();

        $resources = collect(self::RESOURCE_MODELS)->flatMap(fn (string $model) => $model::query()
            ->whereIn('environment_id', $environmentIds)
            ->get(['environment_id', 'destination_type', 'destination_id']));

        $serverIdByDestination = [];
        foreach ($resources->groupBy('destination_type') as $type => $rows) {
            if (! in_array($type, self::DESTINATION_MODELS, true)) {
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

    public function render(): View
    {
        return view('livewire.project.index', [
            'projectsJs' => $this->projects->map(function (Project $project): array {
                $firstEnvironment = $project->environments->first();
                $resourceCount = collect([
                    $project->applications_count,
                    $project->services_count,
                    $project->postgresqls_count,
                    $project->redis_count,
                    $project->keydbs_count,
                    $project->dragonflies_count,
                    $project->clickhouses_count,
                    $project->influxdbs_count,
                    $project->mongodbs_count,
                    $project->mysqls_count,
                    $project->mariadbs_count,
                    $project->sqlites_count,
                ])->sum();

                return [
                    'uuid' => $project->uuid,
                    'name' => $project->name,
                    'description' => $project->description,
                    'iconUrl' => $project->icon_path ? project_icon_url($project) : null,
                    'href' => $project->navigateTo(),
                    'environmentCount' => $project->environments->count(),
                    'resourceCount' => $resourceCount,
                    'serverNames' => $this->serverNames[$project->uuid] ?? [],
                    'createdAt' => $project->created_at?->format('M j, Y') ?? '-',
                    'settingsHref' => auth()->user()->can('update', $project)
                        ? route('project.edit', ['project_uuid' => $project->uuid])
                        : null,
                    'addResourceHref' => $firstEnvironment && auth()->user()->can('createAnyResource', [$firstEnvironment])
                        ? route('project.resource.create', [
                            'project_uuid' => $project->uuid,
                            'environment_uuid' => $firstEnvironment->uuid,
                        ])
                        : null,
                ];
            })->values()->toArray(),
        ]);
    }
}
