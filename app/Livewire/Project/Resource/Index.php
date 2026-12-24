<?php

namespace App\Livewire\Project\Resource;

use App\Actions\Project\ListEnvironmentResources;
use App\Models\Environment;
use App\Models\Project;
use App\Services\ImageScan\VulnerabilityMarkers;
use App\Support\RemembersCanvasView;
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
        $this->applications = $this->postgresqls = $this->redis = $this->mongodbs = $this->mysqls = $this->mariadbs = $this->keydbs = $this->dragonflies = $this->clickhouses = $this->influxdbs = $this->sqlites = $this->services = collect();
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

        // The resources per type, with their links (shared with the Svelte page).
        foreach (ListEnvironmentResources::run($this->environment, $this->project->uuid) as $property => $resources) {
            $this->{$property} = $resources;
        }
    }

    public function render()
    {
        $this->markers = VulnerabilityMarkers::for(collect([
            $this->applications, $this->postgresqls, $this->redis, $this->mongodbs, $this->mysqls, $this->mariadbs,
            $this->keydbs, $this->dragonflies, $this->clickhouses, $this->influxdbs, $this->sqlites, $this->services,
        ])->flatten(1));

        return view('livewire.project.resource.index', [
            'applications' => $this->applications,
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
            'nodeWorkloadsJs' => ListEnvironmentResources::clusterRows($this->environment, $this->project->uuid, fn ($item): array => [
                'logoHtml' => Blade::render('<x-resource-logo :resource="$resource" />', ['resource' => $item]),
            ]),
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
        return once(fn () => ListEnvironmentResources::configStatus($this->environment));
    }

    private function toSearchableArray(Collection $items, string $type, string $typeLabel): array
    {
        $linked = ListEnvironmentResources::configLinked($this->configStatus());

        return $items->map(fn ($item) => [
            ...ListEnvironmentResources::row($item, $type, $typeLabel, $this->markers, $linked),
            'logoHtml' => Blade::render('<x-resource-logo :resource="$resource" />', ['resource' => $item]),
        ])->values()->toArray();
    }
}
