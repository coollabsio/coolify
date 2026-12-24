<?php

namespace App\Livewire\Project\New;

use App\Actions\Project\NewResource\CreatePendingResource;
use App\Actions\Project\NewResource\LoadResourceCatalog;
use App\Enums\NodeDatabaseType;
use App\Models\NodeCluster;
use App\Models\Project;
use App\Models\Server;
use App\Support\ClusterTargets;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Livewire\Attributes\Locked;
use Livewire\Component;
use RuntimeException;

class Select extends Component
{
    public $current_step = 'type';

    public ?Server $server = null;

    public string $type;

    public string $server_id;

    public string $destination_uuid;

    public Collection|null|Server $allServers;

    public Collection|null|Server $servers;

    public ?Collection $buildServers = null;

    public ?Collection $clusters = null;

    public bool $onlyBuildServerAvailable = false;

    public ?Collection $standaloneDockers = null;

    public ?Collection $swarmDockers = null;

    public array $parameters;

    public Collection|array $services = [];

    public Collection|array $allServices = [];

    /** Database types that ask for an image before the database is created. */
    private const DATABASE_IMAGE_STEPS = [
        'postgresql' => 'select-postgresql-type',
        'redis' => 'select-redis-type',
    ];

    public bool $isDatabase = false;

    public bool $includeSwarm = true;

    public bool $loadingServices = true;

    public bool $loading = false;

    public $environments = [];

    public ?string $selectedEnvironment = null;

    /** The cluster query parameters of a PostgreSQL database while the user picks its image. */
    #[Locked]
    public array $clusterTarget = [];

    /** Why the selected one-click service cannot run on a cluster, or null when it can (decision 0023). */
    #[Locked]
    public ?string $nodesUnavailableReason = null;

    /**
     * Why the selected one-click service cannot run on a cluster because of its published ports,
     * by cluster UUID: a port that the cluster reserves or that another application publishes.
     *
     * @var array<string, string>
     */
    #[Locked]
    public array $clusterPortReasons = [];

    public ?string $existingPostgresqlUrl = null;

    protected $queryString = [
        'server_id',
        'type' => ['except' => ''],
        'destination_uuid' => ['except' => '', 'as' => 'destination'],
    ];

    public function mount()
    {
        try {
            $this->parameters = get_route_parameters();
            if (isDev()) {
                $this->existingPostgresqlUrl = 'postgres://coolify:password@coolify-db:5432';
            }
            $projectUuid = data_get($this->parameters, 'project_uuid');
            $project = Project::ownedByCurrentTeam()->whereUuid($projectUuid)->firstOrFail();
            $this->environments = $project->environments;
            $this->selectedEnvironment = $this->environments->where('uuid', data_get($this->parameters, 'environment_uuid'))->firstOrFail()->name;

            // Check if we have all required params for the database image step
            // This handles navigation from global search
            $queryType = request()->query('type');
            $queryServerId = request()->query('server_id');
            $queryDestination = request()->query('destination');
            $imageStep = self::DATABASE_IMAGE_STEPS[$queryType] ?? null;

            $clusterQuery = array_filter(['cluster' => request()->query('cluster'), 'server' => request()->query('server')], 'is_string');
            if ($queryType === 'postgresql' && nodesEnabled() && $clusterQuery !== []) {
                $this->type = $queryType;
                $this->clusterTarget = array_slice($clusterQuery, 0, 1);
                $this->current_step = 'select-postgresql-type';
            } elseif ($imageStep && $queryServerId !== null && $queryDestination) {
                $server = Server::isUsable()->whereKey($queryServerId)->first();
                if ($server && Gate::allows('placeResource', $server) && $this->findDestination($server, $queryDestination)) {
                    $this->type = $queryType;
                    $this->server_id = $server->id;
                    $this->destination_uuid = $queryDestination;
                    $this->server = $server;
                    $this->current_step = $imageStep;
                }
            }
            if ($this->current_step === 'type' && is_string($queryType) && ClusterTargets::isCatalogType($queryType)) {
                $this->type = $queryType;
                $this->current_step = 'loading-targets';
            }
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    /** Livewire restores `$clusters` by ID only, without the Node filter, the Node order, and the current network state. */
    public function hydrate(): void
    {
        if ($this->clusters !== null) {
            $this->clusters = ClusterTargets::selectable();
        }
    }

    public function render()
    {
        return view('livewire.project.new.select', [
            'clusterReasons' => $this->current_step === 'targets'
                ? collect($this->clusters)->mapWithKeys(fn (NodeCluster $cluster): array => [$cluster->uuid => ClusterTargets::unavailableReason($cluster, $this->type, $this->clusterPortReasons)])->filter()->all()
                : [],
            'targetStepDescription' => $this->current_step === 'targets' ? ClusterTargets::stepDescription($this->type) : '',
        ]);
    }

    public function updatedSelectedEnvironment()
    {
        $environmentUuid = $this->environments->where('name', $this->selectedEnvironment)->first()->uuid;

        return redirect()->route('project.resource.create', [
            'project_uuid' => $this->parameters['project_uuid'],
            'environment_uuid' => $environmentUuid,
        ]);
    }

    public function loadServices()
    {
        $catalog = LoadResourceCatalog::run();
        // Shown only when a cluster can be the destination (decision 0023).
        $nodeReasons = ClusterTargets::templateReasons($this->clusters)['reasons'];

        foreach (array_keys($catalog['services']) as $serviceKey) {
            $catalog['services'][$serviceKey]['nodesUnavailableReason'] = $nodeReasons[$serviceKey] ?? null;
        }

        return $catalog;
    }

    public function instantSave()
    {
        if ($this->includeSwarm) {
            $this->servers = $this->allServers;
        } else {
            if ($this->allServers instanceof Collection) {
                $this->servers = $this->allServers->where('settings.is_swarm_worker', false)->where('settings.is_swarm_manager', false)->filter(fn (Server $server) => $server->canHostResources());
            } else {
                $this->servers = $this->allServers;
            }
        }
    }

    public function setType(string $type)
    {
        if (! str($type)->startsWith('one-click-service-')) {
            $type = str($type)->lower()->slug()->value();
        }

        if ($this->loading) {
            return;
        }
        $this->loading = true;
        $this->type = $type;

        return $this->openTargetStep($type, autoSelectServer: true);
    }

    /** A reopened `?type=` link passes false, so that a page load alone never selects a server and creates a resource. */
    private function openTargetStep(string $type, bool $autoSelectServer)
    {
        switch ($type) {
            case 'postgresql':
            case 'mysql':
            case 'mariadb':
            case 'redis':
            case 'keydb':
            case 'dragonfly':
            case 'clickhouse':
            case 'influxdb':
            case 'mongodb':
            case 'sqlite':
                $this->isDatabase = true;
                $this->includeSwarm = false;
                if ($this->allServers instanceof Collection) {
                    $this->servers = $this->allServers->where('settings.is_swarm_worker', false)->where('settings.is_swarm_manager', false)->filter(fn (Server $server) => $server->canHostResources());
                } else {
                    $this->servers = $this->allServers;
                }
                break;
        }
        if (str($type)->startsWith('one-click-service') || str($type)->startsWith('docker-compose-empty')) {
            $this->isDatabase = true;
            $this->includeSwarm = false;
            if ($this->allServers instanceof Collection) {
                $this->servers = $this->allServers->where('settings.is_swarm_worker', false)->where('settings.is_swarm_manager', false)->filter(fn (Server $server) => $server->canHostResources());
            } else {
                $this->servers = $this->allServers;
            }
        }
        if ($type === 'existing-postgresql') {
            $this->current_step = $type;

            return;
        }
        if (str_starts_with($type, 'one-click-service-') && $this->clusters?->isNotEmpty()) {
            ['reason' => $this->nodesUnavailableReason, 'portReasons' => $this->clusterPortReasons] = ClusterTargets::serviceReasons($type, $this->clusters);
        }
        // Every type shows the clusters, also a type that no cluster runs, so that a single Docker server is never selected silently.
        if ($this->clusters?->isNotEmpty()) {
            $this->current_step = 'targets';

            return;
        }
        if ($autoSelectServer && count($this->servers) === 1 && $this->buildServers?->isEmpty()) {
            $server = $this->servers->first();
            if ($server instanceof Server) {
                $this->setServer($server->id);
            }
        }
        if ($autoSelectServer && ! is_null($this->server)) {
            $foundServer = $this->servers->where('id', $this->server->id)->first();
            if ($foundServer) {
                return $this->setServer($foundServer->id);
            }
        }
        $this->current_step = 'servers';
    }

    public function setServer(int $serverId)
    {
        $server = $this->servers?->firstWhere('id', $serverId);
        abort_unless($server instanceof Server, 404);

        $this->server_id = $server->id;
        $this->server = $server;
        $this->standaloneDockers = $server->standaloneDockers;
        $this->swarmDockers = $server->swarmDockers;
        $count = count($this->standaloneDockers) + count($this->swarmDockers);
        if ($count === 1) {
            $docker = $this->standaloneDockers->first() ?? $this->swarmDockers->first();
            if ($docker) {
                $this->setDestination($docker->uuid);

                return $this->whatToDoNext();
            }
        }
        $this->current_step = 'destinations';
    }

    public function setDestination(string $destination_uuid)
    {
        abort_unless($this->server && $this->findDestination($this->server, $destination_uuid), 404);

        $this->destination_uuid = $destination_uuid;

        return $this->whatToDoNext();
    }

    /** A one-click service on a cluster: each service runs on the least loaded server, services that share a volume on one server. */
    public function setClusterSpread(string $clusterUuid)
    {
        if (! str_starts_with($this->type ?? '', 'one-click-service-')) {
            return null;
        }

        return $this->openClusterTarget(fn (): array => ['cluster' => ClusterTargets::choosableCluster($clusterUuid, $this->type)->uuid, 'placement' => 'spread']);
    }

    public function setCluster(string $clusterUuid)
    {
        return $this->openClusterTarget(fn (): array => ['cluster' => ClusterTargets::choosableCluster($clusterUuid, $this->type ?? '')->uuid]);
    }

    public function setNode(string $nodeUuid)
    {
        return $this->openClusterTarget(fn (): array => ['server' => ClusterTargets::choosableNode($nodeUuid, $this->type ?? '')->uuid]);
    }

    /**
     * Opens the create page for the cluster target. A PostgreSQL database first picks its image, like on a Docker server.
     *
     * @param  \Closure(): array{cluster?: string, server?: string, placement?: string}  $choose
     */
    private function openClusterTarget(\Closure $choose)
    {
        try {
            $target = $choose();
        } catch (ModelNotFoundException $exception) {
            throw $exception;
        } catch (RuntimeException $exception) {
            $this->dispatch('error', $exception->getMessage());

            return null;
        }
        if (($this->type ?? null) === NodeDatabaseType::POSTGRESQL->value) {
            $this->clusterTarget = $target;
            $this->current_step = 'select-postgresql-type';

            return null;
        }

        $parameters = [
            'project_uuid' => $this->parameters['project_uuid'],
            'environment_uuid' => $this->parameters['environment_uuid'],
            'type' => $this->type,
            ...$target,
        ];
        CreatePendingResource::rememberChosenCreation($parameters);

        return redirect()->route('project.resource.create', $parameters);
    }

    private function findDestination(Server $server, string $destinationUuid): ?object
    {
        return $server->standaloneDockers->concat($server->swarmDockers)->firstWhere('uuid', $destinationUuid);
    }

    public function setDatabaseImage(string $image)
    {
        $parameters = $this->clusterTarget !== [] ? [
            'project_uuid' => $this->parameters['project_uuid'],
            'environment_uuid' => $this->parameters['environment_uuid'],
            'type' => $this->type,
            ...$this->clusterTarget,
            'database_image' => $image,
        ] : [
            'project_uuid' => $this->parameters['project_uuid'],
            'environment_uuid' => $this->parameters['environment_uuid'],
            'type' => $this->type,
            'destination' => $this->destination_uuid,
            'server_id' => $this->server_id,
            'database_image' => $image,
        ];
        CreatePendingResource::rememberChosenCreation($parameters);

        return redirect()->route('project.resource.create', $parameters);
    }

    public function whatToDoNext()
    {
        if (isset(self::DATABASE_IMAGE_STEPS[$this->type])) {
            $this->current_step = self::DATABASE_IMAGE_STEPS[$this->type];
        } else {
            $parameters = [
                'project_uuid' => $this->parameters['project_uuid'],
                'environment_uuid' => $this->parameters['environment_uuid'],
                'type' => $this->type,
                'destination' => $this->destination_uuid,
                'server_id' => $this->server_id,
            ];
            CreatePendingResource::rememberChosenCreation($parameters);

            return redirect()->route('project.resource.create', $parameters);
        }
    }

    public function loadServers()
    {
        $this->servers = Server::isUsable()->get()->filter(fn (Server $server) => Gate::allows('placeResource', $server))->sortBy('name');
        $this->buildServers = Server::isUsableBuildServer()->get()->sortBy('name');
        $this->allServers = $this->servers->concat($this->buildServers);
        $this->onlyBuildServerAvailable = $this->servers->isEmpty() && $this->buildServers->isNotEmpty();
        $this->clusters = ClusterTargets::selectable();
        if ($this->current_step === 'loading-targets') {
            $this->openTargetStep($this->type, autoSelectServer: false);
        }
    }
}
