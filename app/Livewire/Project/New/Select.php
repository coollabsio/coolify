<?php

namespace App\Livewire\Project\New;

use App\Actions\Node\CreateClusterStack;
use App\Actions\Project\NewResource\CreatePendingResource;
use App\Actions\Project\NewResource\LoadResourceCatalog;
use App\Enums\NodeDatabaseType;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\Project;
use App\Models\Server;
use App\Services\NodeStack\NodeStackCompose;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Livewire\Attributes\Locked;
use Livewire\Component;

class Select extends Component
{
    /** The Git resource types that can target a cluster: a public repository, and the v4 GitHub App, GitLab, Gitea, and deploy key sources. */
    private const CLUSTER_GIT_TYPES = ['public', 'private-gh-app', 'private-gitlab-app', 'private-gitea-app', 'private-deploy-key'];

    /** Built on a cluster like a Git type, from a pasted Dockerfile. */
    private const CLUSTER_BUILD_TYPES = [...self::CLUSTER_GIT_TYPES, 'dockerfile'];

    /** The catalog types that a `?type=` link can reopen at their target step. */
    private const CATALOG_TYPES = ['public', 'private-deploy-key', 'private-gh-app', 'private-gitlab-app', 'private-gitea-app', 'dockerfile', 'docker-compose-empty', 'docker-image', 'postgresql', 'mysql', 'mariadb', 'redis', 'keydb', 'dragonfly', 'mongodb', 'clickhouse', 'sqlite'];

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
            if ($this->current_step === 'type' && is_string($queryType) && $this->isCatalogType($queryType)) {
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
            $this->clusters = $this->loadClusters();
        }
    }

    public function render()
    {
        return view('livewire.project.new.select', [
            'clusterReasons' => $this->current_step === 'targets'
                ? collect($this->clusters)->mapWithKeys(fn (NodeCluster $cluster): array => [$cluster->uuid => $this->clusterUnavailableReason($cluster)])->filter()->all()
                : [],
        ]);
    }

    private function isCatalogType(string $type): bool
    {
        if (str_starts_with($type, 'one-click-service-')) {
            return resolve_service_template_key(str($type)->after('one-click-service-')->value()) !== null;
        }

        return in_array($type, self::CATALOG_TYPES, true);
    }

    /** Clusters run Docker images, build Git repositories and Dockerfiles, databases, and one-click services. */
    private function typeRunsOnClusters(): bool
    {
        $type = $this->type ?? '';

        return in_array($type, ['docker-image', ...self::CLUSTER_BUILD_TYPES], true) || NodeDatabaseType::tryFrom($type) !== null || str_starts_with($type, 'one-click-service-');
    }

    /** Why the target step shows the cluster as not selectable, or null when the selected type can go there. */
    private function clusterUnavailableReason(NodeCluster $cluster): ?string
    {
        if (! $this->typeRunsOnClusters()) {
            return 'Not available on clusters yet.';
        }
        if ($cluster->nodes->isEmpty()) {
            return self::networkNotReadyReason($cluster);
        }

        return isset($this->clusterPortReasons[$cluster->uuid]) ? 'Not available on this cluster. '.$this->clusterPortReasons[$cluster->uuid] : null;
    }

    private static function networkNotReadyReason(NodeCluster $cluster): string
    {
        return 'The cluster network is not ready ('.$cluster->networkStatusLabel().'). Try again when it is active.';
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
        $services = get_service_templates();
        // Shown only when a cluster can be the destination (decision 0023).
        $nodeReasons = nodesEnabled() && $this->clusters?->isNotEmpty() ? NodeStackCompose::templateUnavailableReasons($services, $this->clustersSupportUnderscoreNames(), $this->clustersSupportPublishedPorts(), $this->clustersSupportContainerSocket(), $this->clustersSupportWorkloadUser(), $this->clustersSupportRuntimeOptions(), $this->clustersSupportIsolationOptions()) : [];

        $nodeReasons += $this->templatePortReasons($services, $nodeReasons);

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
            $template = resolve_service_template_key(str($type)->after('one-click-service-')->value());
            $this->nodesUnavailableReason = NodeStackCompose::templateUnavailableReasons(underscoreNames: $this->clustersSupportUnderscoreNames(), publishedPorts: $this->clustersSupportPublishedPorts(), containerSocket: $this->clustersSupportContainerSocket(), workloadUser: $this->clustersSupportWorkloadUser(), runtimeOptions: $this->clustersSupportRuntimeOptions(), isolationOptions: $this->clustersSupportIsolationOptions())[$template] ?? null;
            $this->clusterPortReasons = $this->nodesUnavailableReason === null ? $this->clusterPortConflicts((string) $template) : [];
            if ($this->clusterPortReasons !== [] && count($this->clusterPortReasons) === $this->clusters->count()) {
                $this->nodesUnavailableReason = reset($this->clusterPortReasons);
            }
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

        $cluster = $this->deployableCluster($clusterUuid);

        return $cluster === null ? null : $this->createOnCluster(['cluster' => $cluster->uuid, 'placement' => 'spread'], $cluster);
    }

    public function setCluster(string $clusterUuid)
    {
        $cluster = $this->deployableCluster($clusterUuid);

        return $cluster === null ? null : $this->createOnCluster(['cluster' => $cluster->uuid], $cluster);
    }

    /** Null, with an error for the user, while the cluster network cannot take a new resource. */
    private function deployableCluster(string $clusterUuid): ?NodeCluster
    {
        abort_unless(nodesEnabled(), 404);

        $cluster = NodeCluster::query()
            ->where('team_id', currentTeam()->id)
            ->where('uuid', $clusterUuid)
            ->with(['nodes' => fn ($query) => $query
                ->where('is_usable', true)
                ->whereIn('role', ['worker', 'controller-worker'])])
            ->firstOrFail();
        abort_if(self::withPlaceableNodes($cluster)->nodes->isEmpty(), 403, 'You cannot place resources on a server of this cluster.');

        if (self::withDeployableNodes($cluster)->nodes->isEmpty()) {
            $this->dispatch('error', self::networkNotReadyReason($cluster));

            return null;
        }

        return $cluster;
    }

    public function setNode(string $nodeUuid)
    {
        abort_unless(nodesEnabled(), 404);

        $node = Node::query()
            ->where('team_id', currentTeam()->id)
            ->where('uuid', $nodeUuid)
            ->where('is_usable', true)
            ->whereIn('role', ['worker', 'controller-worker'])
            ->firstOrFail();
        abort_unless(Gate::allows('placeResource', $node), 403, 'You cannot place resources on this server.');

        $cluster = NodeCluster::query()->findOrFail($node->node_cluster_id);
        if (Node::query()->whereKey($node->id)->onDeployableClusterNetwork()->doesntExist()) {
            $this->dispatch('error', self::networkNotReadyReason($cluster));

            return null;
        }

        return $this->createOnCluster(['server' => $node->uuid], $cluster);
    }

    /**
     * Opens the create page for the cluster target. A PostgreSQL database first picks its image, like on a Docker server.
     *
     * @param  array{cluster?: string, server?: string, placement?: string}  $target
     */
    private function createOnCluster(array $target, NodeCluster $cluster)
    {
        if (! $this->typeRunsOnClusters()) {
            $this->dispatch('error', 'Not available on clusters yet.');

            return null;
        }
        if (str_starts_with($this->type ?? '', 'one-click-service-')) {
            $reason = $this->nodesUnavailableReason ?? $this->clusterPortConflicts(resolve_service_template_key(str($this->type)->after('one-click-service-')->value()) ?? '', $cluster)[$cluster->uuid] ?? null;
            if ($reason !== null) {
                $this->dispatch('error', 'Not available on this cluster. '.$reason);

                return null;
            }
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

    /** A template with `_` in a service name is offered when a listed cluster resolves such names. The cluster is checked again on create. */
    private function clustersSupportUnderscoreNames(): bool
    {
        return (bool) $this->clusters?->contains(fn (NodeCluster $cluster): bool => $cluster->supportsUnderscoreNames());
    }

    /** A template with `ports:` is offered when a listed cluster publishes ports (decision 0016). The cluster is checked again on create. */
    private function clustersSupportPublishedPorts(): bool
    {
        return (bool) $this->clusters?->contains(fn (NodeCluster $cluster): bool => $cluster->supportsPublishedPorts());
    }

    /** A template that mounts the Docker socket is offered when a listed cluster mounts the Podman socket in containers. The cluster is checked again on create. */
    private function clustersSupportContainerSocket(): bool
    {
        return (bool) $this->clusters?->contains(fn (NodeCluster $cluster): bool => $cluster->supportsContainerSocket());
    }

    /** A template with `user:` is offered when a listed cluster runs containers as that user. The cluster is checked again on create. */
    private function clustersSupportWorkloadUser(): bool
    {
        return (bool) $this->clusters?->contains(fn (NodeCluster $cluster): bool => $cluster->supportsWorkloadUser());
    }

    /** A template with `shm_size`, `ulimits`, `tmpfs`, `stop_grace_period`, `tty`, or `stdin_open` is offered when a listed cluster sets them. The cluster is checked again on create. */
    private function clustersSupportRuntimeOptions(): bool
    {
        return (bool) $this->clusters?->contains(fn (NodeCluster $cluster): bool => $cluster->supportsRuntimeOptions());
    }

    /**
     * The port conflict of a one-click service template on each cluster, by cluster UUID, with
     * the check of the create (CreateClusterStack::portConflict()). A spread stack and a stack
     * on one server use the ports of the whole cluster.
     *
     * @return array<string, string>
     */
    private function clusterPortConflicts(string $template, ?NodeCluster $only = null): array
    {
        $ports = NodeStackCompose::templatePublishedPorts()[$template] ?? [];
        if ($ports === []) {
            return [];
        }
        $reasons = [];
        foreach ($only !== null ? [$only] : ($this->clusters ?? []) as $cluster) {
            if (! $cluster->supportsPublishedPorts()) {
                $reasons[$cluster->uuid] = 'The service '.array_key_first($ports).' publishes ports, which needs Sentinel with network.firewall.published_ports.v1 on every server of the cluster.';

                continue;
            }
            $reason = CreateClusterStack::portConflict($cluster, $ports);
            if ($reason !== null) {
                $reasons[$cluster->uuid] = $reason;
            }
        }

        return $reasons;
    }

    /**
     * Templates that every cluster refuses because of their published ports, with the reason of
     * the first cluster. Templates that are not available for another reason are skipped.
     *
     * @param  array<string, string>  $nodeReasons
     * @return array<string, string>
     */
    private function templatePortReasons(Collection $services, array $nodeReasons): array
    {
        if (! nodesEnabled() || $this->clusters === null || $this->clusters->isEmpty()) {
            return [];
        }
        $reasons = [];
        foreach (array_keys(NodeStackCompose::templatePublishedPorts($services)) as $template) {
            if (isset($nodeReasons[$template])) {
                continue;
            }
            $conflicts = $this->clusterPortConflicts($template);
            if ($conflicts !== [] && count($conflicts) === $this->clusters->count()) {
                $reasons[$template] = reset($conflicts);
            }
        }

        return $reasons;
    }

    private function clustersSupportIsolationOptions(): bool
    {
        return (bool) $this->clusters?->contains(fn (NodeCluster $cluster): bool => $cluster->supportsIsolationOptions());
    }

    public function loadServers()
    {
        $this->servers = Server::isUsable()->get()->filter(fn (Server $server) => Gate::allows('placeResource', $server))->sortBy('name');
        $this->buildServers = Server::isUsableBuildServer()->get()->sortBy('name');
        $this->allServers = $this->servers->concat($this->buildServers);
        $this->onlyBuildServerAvailable = $this->servers->isEmpty() && $this->buildServers->isNotEmpty();
        $this->clusters = $this->loadClusters();
        if ($this->current_step === 'loading-targets') {
            $this->openTargetStep($this->type, autoSelectServer: false);
        }
    }

    /**
     * The clusters where the user may place resources. A cluster whose network cannot take a new
     * resource now stays in the list with no servers, so that the target step can say why.
     */
    private function loadClusters(): Collection
    {
        if (! nodesEnabled()) {
            return collect();
        }
        $usableWorkers = fn ($query) => $query->where('is_usable', true)->whereIn('role', ['worker', 'controller-worker']);

        return NodeCluster::query()
            ->where('team_id', currentTeam()->id)
            ->whereHas('nodes', $usableWorkers)
            ->with(['nodes' => fn ($query) => $usableWorkers($query)->orderBy('name')])
            ->orderBy('name')
            ->get()
            ->map(fn (NodeCluster $cluster): NodeCluster => self::withPlaceableNodes($cluster))
            ->filter(fn (NodeCluster $cluster): bool => $cluster->nodes->isNotEmpty())
            ->map(fn (NodeCluster $cluster): NodeCluster => self::withDeployableNodes($cluster))
            ->values();
    }

    /** Keeps only the loaded servers that pass Node::scopeOnDeployableClusterNetwork(). */
    private static function withDeployableNodes(NodeCluster $cluster): NodeCluster
    {
        $deployable = Node::query()->whereKey($cluster->nodes->modelKeys())->onDeployableClusterNetwork()->pluck('id');
        $cluster->setRelation('nodes', $cluster->nodes->whereIn('id', $deployable)->values());
        $cluster->nodes_count = $cluster->nodes->count();

        return $cluster;
    }

    /** Keeps only the loaded servers of the cluster where the user may place resources, as for Docker servers. */
    private static function withPlaceableNodes(NodeCluster $cluster): NodeCluster
    {
        $cluster->setRelation('nodes', $cluster->nodes->filter(fn (Node $node): bool => Gate::allows('placeResource', $node))->values());
        $cluster->nodes_count = $cluster->nodes->count();

        return $cluster;
    }
}
