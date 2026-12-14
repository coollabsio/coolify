<?php

namespace App\Livewire\Project\Resource;

use App\Actions\Node\NotifyNodeReachability;
use App\Livewire\Concerns\RemembersCanvasView;
use App\Models\Application;
use App\Models\Environment;
use App\Models\NodeStack;
use App\Models\Project;
use App\Services\ImageScan\ResourceScans;
use App\Services\ImageScan\VulnerabilityMarkers;
use App\Services\ProjectConfig\ConfigSyncStatus;
use App\Services\TemplateUpdateChecker;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Blade;
use Livewire\Component;

class Index extends Component
{
    use RemembersCanvasView;

    public Project $project;

    public Environment $environment;

    public Collection $allProjects;

    public Collection $allEnvironments;

    public array $parameters;

    protected Collection $applications;

    protected Collection $nodeWorkloads;

    protected Collection $postgresqls;

    protected Collection $redis;

    protected Collection $mongodbs;

    protected Collection $mysqls;

    protected Collection $mariadbs;

    protected Collection $keydbs;

    protected Collection $dragonflies;

    protected Collection $clickhouses;

    protected Collection $influxdbs;

    protected Collection $sqlites;

    protected Collection $services;

    /** @var array<string, array{status: string, text: string, label: string, tooltip: ?string}> */
    private array $markers = [];

    public function mount(): void
    {
        $this->applications = $this->nodeWorkloads = $this->postgresqls = $this->redis = $this->mongodbs = $this->mysqls = $this->mariadbs = $this->keydbs = $this->dragonflies = $this->clickhouses = $this->influxdbs = $this->sqlites = $this->services = collect();
        $this->parameters = get_route_parameters();
        $project = currentTeam()
            ->projects()
            ->select('id', 'uuid', 'team_id', 'name')
            ->where('uuid', request()->route('project_uuid'))
            ->firstOrFail();
        $environment = $project->environments()
            ->select('id', 'uuid', 'name', 'project_id')
            ->where('uuid', request()->route('environment_uuid'))
            ->firstOrFail();

        if ($this->prefersCanvasView('environment')) {
            $this->redirectRoute('project.environment.canvas', ['project_uuid' => $project->uuid, 'environment_uuid' => $environment->uuid], navigate: true);

            return;
        }

        $this->project = $project;

        // Load projects and environments for breadcrumb navigation
        $this->allProjects = Project::ownedByCurrentTeamCached();
        $environmentRelations = [
            'applications:id,uuid,name,environment_id',
            'nodeWorkloads:id,uuid,name,environment_id',
            'services:id,uuid,name,environment_id',
            'postgresqls:id,uuid,name,environment_id',
            'redis:id,uuid,name,environment_id',
            'mongodbs:id,uuid,name,environment_id',
            'mysqls:id,uuid,name,environment_id',
            'mariadbs:id,uuid,name,environment_id',
            'keydbs:id,uuid,name,environment_id',
            'dragonflies:id,uuid,name,environment_id',
            'clickhouses:id,uuid,name,environment_id',
            'influxdbs:id,uuid,name,environment_id',
            'sqlites:id,uuid,name,environment_id',
        ];

        $this->allEnvironments = $project->environments()
            ->select('id', 'uuid', 'name', 'project_id')
            ->with($environmentRelations)
            ->get();

        $this->environment = $environment->loadCount([
            'applications',
            'nodeWorkloads',
            'redis',
            'postgresqls',
            'mysqls',
            'keydbs',
            'dragonflies',
            'clickhouses',
            'influxdbs',
            'mariadbs',
            'mongodbs',
            'sqlites',
            'services',
        ]);

        // Eager load relationships for applications
        $this->applications = $this->environment->applications()->with([
            'tags',
            'destination.server.settings',
            'settings',
        ])->get()->sortBy('name');
        $projectUuid = $this->project->uuid;
        $environmentUuid = $this->environment->uuid;
        $this->applications = $this->applications->map(function ($application) use ($projectUuid, $environmentUuid) {
            $application->hrefLink = route('project.application.configuration', [
                'project_uuid' => $projectUuid,
                'environment_uuid' => $environmentUuid,
                'application_uuid' => $application->uuid,
            ]);

            return $application;
        });
        $this->applications = $this->applications->sortBy('name');

        $this->nodeWorkloads = $this->environment->nodeWorkloads()
            ->with([
                'nodes:id,uuid,name,node_cluster_id,unreachable_notified_at',
                'nodes.cluster:id,uuid,name',
                'containers:id,node_workload_id,node_id,state,is_managed,restart_count,runtime_started_at',
                'operations' => fn ($query) => $query->latest('id')->limit(1),
                'revisions' => fn ($query) => $query->latest('id')->limit(1),
                'tags',
            ])
            ->get()
            ->sortBy('name');

        // Load all database resources in a single query per type
        $databaseTypes = [
            'postgresqls' => 'postgresqls',
            'redis' => 'redis',
            'mongodbs' => 'mongodbs',
            'mysqls' => 'mysqls',
            'mariadbs' => 'mariadbs',
            'keydbs' => 'keydbs',
            'dragonflies' => 'dragonflies',
            'clickhouses' => 'clickhouses',
            'influxdbs' => 'influxdbs',
            'sqlites' => 'sqlites',
        ];

        foreach ($databaseTypes as $property => $relation) {
            $this->{$property} = $this->environment->{$relation}()->with([
                'tags',
                'destination.server.settings',
            ])->get()->sortBy('name');
            $this->{$property} = $this->{$property}->map(function ($db) use ($projectUuid, $environmentUuid) {
                $db->hrefLink = route('project.database.configuration', [
                    'project_uuid' => $projectUuid,
                    'database_uuid' => $db->uuid,
                    'environment_uuid' => $environmentUuid,
                ]);

                return $db;
            });
        }

        // Load services with their tags and server
        $this->services = $this->environment->services()->with([
            'tags',
            'destination.server.settings',
        ])->get()->sortBy('name');
        $this->services = $this->services->map(function ($service) use ($projectUuid, $environmentUuid) {
            $service->hrefLink = route('project.service.configuration', [
                'project_uuid' => $projectUuid,
                'environment_uuid' => $environmentUuid,
                'service_uuid' => $service->uuid,
            ]);

            return $service;
        });
    }

    public function render()
    {
        $this->markers = VulnerabilityMarkers::for(collect([
            $this->applications, $this->postgresqls, $this->redis, $this->mongodbs, $this->mysqls, $this->mariadbs,
            $this->keydbs, $this->dragonflies, $this->clickhouses, $this->influxdbs, $this->sqlites, $this->services,
        ])->flatten(1));

        return view('livewire.project.resource.index', [
            'applications' => $this->applications,
            'nodeWorkloads' => $this->nodeWorkloads,
            'postgresqls' => $this->postgresqls,
            'redis' => $this->redis,
            'mongodbs' => $this->mongodbs,
            'mysqls' => $this->mysqls,
            'mariadbs' => $this->mariadbs,
            'keydbs' => $this->keydbs,
            'dragonflies' => $this->dragonflies,
            'clickhouses' => $this->clickhouses,
            'influxdbs' => $this->influxdbs,
            'sqlites' => $this->sqlites,
            'services' => $this->services,
            'configStatus' => $this->configStatus(),
            'configUrl' => route('project.environment.configuration', ['project_uuid' => $this->project->uuid, 'environment_uuid' => $this->environment->uuid]),
            'applicationsJs' => $this->toSearchableArray($this->applications, 'application', 'Application'),
            'nodeWorkloadsJs' => $this->nodeWorkloadsToSearchableArray(),
            'postgresqlsJs' => $this->toSearchableArray($this->postgresqls, 'database', 'Database'),
            'redisJs' => $this->toSearchableArray($this->redis, 'database', 'Database'),
            'mongodbsJs' => $this->toSearchableArray($this->mongodbs, 'database', 'Database'),
            'mysqlsJs' => $this->toSearchableArray($this->mysqls, 'database', 'Database'),
            'mariadbsJs' => $this->toSearchableArray($this->mariadbs, 'database', 'Database'),
            'keydbsJs' => $this->toSearchableArray($this->keydbs, 'database', 'Database'),
            'dragonfliesJs' => $this->toSearchableArray($this->dragonflies, 'database', 'Database'),
            'clickhousesJs' => $this->toSearchableArray($this->clickhouses, 'database', 'Database'),
            'influxdbsJs' => $this->toSearchableArray($this->influxdbs, 'database', 'Database'),
            'sqlitesJs' => $this->toSearchableArray($this->sqlites, 'database', 'Database'),
            'servicesJs' => $this->toSearchableArray($this->services, 'service', 'Service'),
        ]);
    }

    /**
     * @return array<string, mixed>|null
     */
    private function configStatus(): ?array
    {
        return once(fn () => ConfigSyncStatus::forEnvironment($this->environment));
    }

    private function toSearchableArray(Collection $items, string $type, string $typeLabel): array
    {
        $linked = $this->configStatus() !== null && $this->configStatus()['state'] !== 'paused';

        return $items->map(fn ($item) => [
            'uuid' => $item->uuid,
            'name' => $item->name,
            'type' => $type,
            'typeLabel' => $typeLabel,
            'updateAvailable' => $type === 'service' ? TemplateUpdateChecker::showBadge($item) : false,
            'fqdn' => $item instanceof Application ? (implode(',', $item->publicUrls()) ?: null) : ($item->fqdn ?? null),
            'description' => $item->description ?? null,
            'status' => $item->status ?? '',
            'restartLimitReached' => method_exists($item, 'stoppedAfterRestartLimit') && $item->stoppedAfterRestartLimit(),
            'restartCount' => method_exists($item, 'stoppedAfterRestartLimit') && $item->stoppedAfterRestartLimit()
                ? max($item->restart_count ?? 0, $item->max_restart_count ?? 0)
                : ($item->restart_count ?? 0),
            'maxRestartCount' => $item->max_restart_count ?? 0,
            'server_status' => $item->server_status ?? null,
            'hrefLink' => $item->hrefLink ?? '',
            'logoHtml' => Blade::render('<x-resource-logo :resource="$resource" />', ['resource' => $item]),
            'destination' => [
                'server' => [
                    'name' => $item->destination?->server?->name ?? 'Unknown',
                ],
            ],
            'tags' => $item->tags->map(fn ($tag) => [
                'id' => $tag->id,
                'name' => $tag->name,
            ])->values()->toArray(),
            'security' => $this->markers[ResourceScans::key($item)] ?? null,
            'managed' => $linked && filled($item->config_key ?? null),
        ])->values()->toArray();
    }

    private function nodeWorkloadsToSearchableArray(): array
    {
        // A service of a stack is listed only through its stack, like the applications of a v4 service.
        return $this->nodeWorkloads->whereNull('node_stack_id')->map(function ($workload): array {
            $node = $workload->nodes->first();
            $container = $workload->containers
                ->where('node_id', $node?->id)
                ->where('is_managed', true)
                ->first();
            $operationStatus = $workload->operations->first()?->status?->value;
            $status = ($node !== null && NotifyNodeReachability::isOffline($node)) ? 'server offline' : (($workload->isRunning() && $container?->isRestarting() ? 'restarting' : $container?->state) ?? match ($operationStatus) {
                'queued', 'dispatched', 'running', 'verifying' => 'starting',
                'failed' => 'failed',
                null => 'not deployed',
                default => 'unknown',
            });

            return [
                'uuid' => $workload->uuid,
                'name' => $workload->name,
                'type' => $workload->isDatabase() ? 'cluster-database' : 'cluster-application',
                'typeLabel' => $workload->isDatabase() ? 'Cluster database' : 'Cluster application',
                'fqdn' => null,
                'description' => $workload->revisions->first()?->image,
                'status' => $status,
                'restartLimitReached' => false,
                'restartCount' => (int) ($container?->restart_count ?? 0),
                'maxRestartCount' => 0,
                'server_status' => null,
                'hrefLink' => route('project.cluster-application.show', [
                    'project_uuid' => $this->project->uuid,
                    'environment_uuid' => $this->environment->uuid,
                    'workload_uuid' => $workload->uuid,
                ]),
                'logoHtml' => Blade::render('<x-resource-logo :resource="$resource" />', ['resource' => $workload]),
                'destination' => [
                    'server' => [
                        'name' => $node?->cluster?->name ?? $node?->name ?? 'Unknown',
                    ],
                ],
                'tags' => $this->tagsToSearchableArray($workload->tags),
            ];
        })->concat($this->stacksToSearchableArray())->values()->all();
    }

    /** Stacks of Compose services on a cluster (decision 0023), one row for each stack. */
    private function stacksToSearchableArray(): array
    {
        return NodeStack::query()
            ->where('environment_id', $this->environment->id)
            ->with(['cluster:id,name', 'tags'])
            ->orderBy('name')
            ->get()
            ->map(fn (NodeStack $stack): array => [
                'uuid' => $stack->uuid,
                'name' => $stack->name,
                'type' => 'cluster-stack',
                'typeLabel' => 'Cluster stack',
                'fqdn' => null,
                'description' => $stack->template,
                'status' => match ($stack->deploy_status) {
                    'queued', 'deploying' => 'starting',
                    default => $stack->statusSummary(),
                },
                'restartLimitReached' => false,
                'restartCount' => 0,
                'maxRestartCount' => 0,
                'server_status' => null,
                'hrefLink' => route('project.cluster-stack.show', [
                    'project_uuid' => $this->project->uuid,
                    'environment_uuid' => $this->environment->uuid,
                    'stack_uuid' => $stack->uuid,
                ]),
                'logoHtml' => Blade::render('<x-resource-logo :resource="$resource" />', ['resource' => $stack]),
                'destination' => ['server' => ['name' => $stack->cluster?->name ?? 'Unknown']],
                'tags' => $this->tagsToSearchableArray($stack->tags),
            ])
            ->all();
    }

    /** @return list<array{id: int, name: string}> */
    private function tagsToSearchableArray(Collection $tags): array
    {
        return $tags->map(fn ($tag): array => ['id' => $tag->id, 'name' => $tag->name])->values()->all();
    }
}
