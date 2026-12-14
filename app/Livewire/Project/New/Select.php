<?php

namespace App\Livewire\Project\New;

use App\Actions\Node\CreateClusterStack;
use App\Enums\NodeDatabaseType;
use App\Livewire\Project\Resource\Create as ResourceCreate;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\Project;
use App\Models\Server;
use App\Services\NodeStack\NodeStackCompose;
use Carbon\CarbonImmutable;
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
        $services = get_service_templates();
        $templateLastUpdatedMap = $this->serviceTemplateLastUpdatedMap($services);
        // Shown only when a cluster can be the destination (decision 0023).
        $nodeReasons = nodesEnabled() && $this->clusters?->isNotEmpty() ? NodeStackCompose::templateUnavailableReasons($services, $this->clustersSupportUnderscoreNames(), $this->clustersSupportPublishedPorts(), $this->clustersSupportContainerSocket(), $this->clustersSupportWorkloadUser(), $this->clustersSupportRuntimeOptions(), $this->clustersSupportIsolationOptions()) : [];

        $nodeReasons += $this->templatePortReasons($services, $nodeReasons);

        $services = collect($services)->map(function ($service, $key) use ($templateLastUpdatedMap, $nodeReasons) {
            $serviceKey = (string) $key;

            return [
                'id' => $serviceKey,
                'nodesUnavailableReason' => $nodeReasons[$serviceKey] ?? null,
                'name' => str($serviceKey)->headline(),
                'docsSlug' => str($serviceKey)->lower()->value(),
                'templateLastUpdated' => $templateLastUpdatedMap[$serviceKey] ?? null,
                'website' => $this->serviceWebsiteUrl(data_get($service, 'documentation')),
            ] + service_logo_urls(data_get($service, 'logo')) + (array) $service;
        })->all();

        // Extract unique categories from services
        $categories = collect($services)
            ->pluck('category')
            ->filter()
            ->unique()
            ->map(function ($category) {
                // Handle multiple categories separated by comma
                if (str_contains($category, ',')) {
                    return collect(explode(',', $category))->map(fn ($cat) => trim($cat));
                }

                return [$category];
            })
            ->flatten()
            ->unique()
            ->map(function ($category) {
                // Format common acronyms to uppercase
                $acronyms = ['ai', 'api', 'ci', 'cd', 'cms', 'crm', 'erp', 'iot', 'vpn', 'vps', 'dns', 'ssl', 'tls', 'ssh', 'ftp', 'http', 'https', 'smtp', 'imap', 'pop3', 'sql', 'nosql', 'json', 'xml', 'yaml', 'csv', 'pdf', 'sms', 'mfa', '2fa', 'oauth', 'saml', 'jwt', 'rest', 'soap', 'grpc', 'graphql', 'websocket', 'webrtc', 'p2p', 'b2b', 'b2c', 'seo', 'sem', 'ppc', 'roi', 'kpi', 'ui', 'ux', 'ide', 'sdk', 'api', 'cli', 'gui', 'cdn', 'ddos', 'dos', 'xss', 'csrf', 'sqli', 'rce', 'lfi', 'rfi', 'ssrf', 'xxe', 'idor', 'owasp', 'gdpr', 'hipaa', 'pci', 'dss', 'iso', 'nist', 'cve', 'cwe', 'cvss'];
                $lower = strtolower($category);

                if (in_array($lower, $acronyms)) {
                    return strtoupper($category);
                }

                return $category;
            })
            ->sort(SORT_NATURAL | SORT_FLAG_CASE)
            ->values()
            ->all();
        $gitBasedApplications = [
            [
                'id' => 'public',
                'name' => 'Public Git Repository',
                'description' => 'Deploy any public Git repository. Coolify builds it from source, no credentials required.',
                'documentation' => 'https://coolify.io/docs/applications/ci-cd',
                'logo' => resource_logo_url('public-repo'),
            ],
            [
                'id' => 'private-deploy-key',
                'name' => 'Private Git Repository (with Deploy Key)',
                'description' => 'Deploy a private repository over SSH with a repository-scoped deploy key. Set the URL and branch manually, no automatic deploys.',
                'documentation' => 'https://coolify.io/docs/applications/ci-cd/github/deploy-key',
                'logo' => resource_logo_url('deploy-key'),
            ],
            [
                'id' => 'private-gh-app',
                'name' => 'Git Repository (with GitHub App)',
                'description' => 'Deploy public or private GitHub repositories through a GitHub App, with automatic webhooks and pull request previews.',
                'documentation' => 'https://coolify.io/docs/applications/ci-cd/github/setup-app',
                'logo' => resource_logo_url('github-app'),
                'logoDark' => resource_logo_url('github-app-dark'),
            ],
            [
                'id' => 'private-gitlab-app',
                'name' => 'Git Repository (with GitLab App)',
                'description' => 'Deploy public or private GitLab projects through a GitLab App, with automatic webhooks and merge request previews.',
                'logo' => resource_logo_url('gitlab-app'),
            ],
            [
                'id' => 'private-gitea-app',
                'name' => 'Git Repository (with Gitea / Forgejo App)',
                'description' => 'Deploy public or private Gitea, Forgejo, or Codeberg repositories through a Gitea / Forgejo App, with automatic webhooks and pull request previews.',
                'logo' => asset('svgs/gitea.svg'),
            ],
        ];
        $dockerBasedApplications = [
            [
                'id' => 'dockerfile',
                'name' => 'Dockerfile',
                'description' => 'Deploy an application using a Dockerfile, without a Git repository.',
                'documentation' => 'https://coolify.io/docs/applications/build-packs/dockerfile',
                'logo' => resource_logo_url('dockerfile'),
            ],
            [
                'id' => 'docker-compose-empty',
                'name' => 'Docker Compose',
                'description' => 'Deploy a multi-container application using a Docker Compose file, without a Git repository.',
                'documentation' => 'https://coolify.io/docs/applications/build-packs/docker-compose',
                'logo' => resource_logo_url('docker-compose'),
            ],
            [
                'id' => 'docker-image',
                'name' => 'Docker Image',
                'description' => 'Deploy an application using a prebuilt image from any Docker registry, without a Git repository.',
                'documentation' => 'https://coolify.io/docs/applications',
                'logo' => resource_logo_url('docker-image'),
            ],
            [
                'id' => 'static-archive',
                'name' => 'Static Site (Upload)',
                'description' => 'Deploy a static site from an uploaded .tar, .tar.gz, or .tgz archive, without a Git repository.',
                'logo' => resource_logo_url('static-archive'),
            ],
        ];
        $databases = [
            [
                'id' => 'postgresql',
                'name' => 'PostgreSQL',
                'description' => 'An extensible relational database with strong SQL support.',
                'logo' => resource_logo_url('postgres'),
            ],
            [
                'id' => 'mysql',
                'name' => 'MySQL',
                'description' => 'A relational database for web and general-purpose applications.',
                'logo' => resource_logo_url('mysql'),

            ],
            [
                'id' => 'mariadb',
                'name' => 'MariaDB',
                'description' => 'A relational database and drop-in replacement for MySQL.',
                'logo' => resource_logo_url('mariadb'),
            ],
            [
                'id' => 'redis',
                'name' => 'Redis / Valkey',
                'description' => 'An in-memory key-value store for caching, queues, and sessions.',
                'logo' => resource_logo_url('redis-valkey'),
                'logoDark' => resource_logo_url('redis-valkey-dark'),
            ],
            [
                'id' => 'keydb',
                'name' => 'KeyDB',
                'description' => 'A multithreaded, Redis-compatible in-memory store.',
                'logo' => resource_logo_url('keydb'),
                'logoDark' => resource_logo_url('keydb-dark'),
            ],
            [
                'id' => 'dragonfly',
                'name' => 'Dragonfly',
                'description' => 'An in-memory datastore compatible with Redis and Memcached.',
                'logo' => resource_logo_url('dragonfly'),
                'logoDark' => resource_logo_url('dragonfly-dark'),
            ],
            [
                'id' => 'mongodb',
                'name' => 'MongoDB',
                'description' => 'A NoSQL database that stores JSON-like documents.',
                'logo' => resource_logo_url('mongodb'),
            ],
            [
                'id' => 'clickhouse',
                'name' => 'ClickHouse',
                'description' => 'A column-oriented database for real-time analytics.',
                'logo' => resource_logo_url('clickhouse'),
            ],
            [
                'id' => 'influxdb',
                'name' => 'InfluxDB',
                'description' => 'A time series database for metrics, events, and real-time analytics.',
                'logo' => resource_logo_url('influxdb'),
            ],
            [
                'id' => 'sqlite',
                'name' => 'SQLite',
                'description' => 'A lightweight relational database stored in a single file.',
                'logo' => resource_logo_url('sqlite'),
                'experimental' => true,
            ],

        ];

        return [
            'serviceTemplatesLastUpdated' => $this->serviceTemplatesLastUpdated(),
            'services' => $services,
            'categories' => $categories,
            'gitBasedApplications' => $gitBasedApplications,
            'dockerBasedApplications' => $dockerBasedApplications,
            'databases' => $databases,
        ];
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

    /**
     * Derive a website link from the documentation URL. Shared hosts keep the
     * path that identifies the project, so the link does not open the host root. The ref tells the site that the
     * visitor came from Coolify.
     */
    private function serviceWebsiteUrl(?string $documentation): ?string
    {
        $url = parse_url((string) $documentation);
        if (! in_array($url['scheme'] ?? null, ['http', 'https'], true) || blank($url['host'] ?? null)) {
            return null;
        }

        $projectPathSegments = [
            'github.com' => 2,
            'gitlab.com' => 2,
            'codeberg.org' => 2,
            'hub.docker.com' => 3,
        ][str($url['host'])->lower()->chopStart('www.')->value()] ?? 0;

        $projectPath = str($url['path'] ?? '')->explode('/')->filter()->take($projectPathSegments)->implode('/');

        return rtrim("{$url['scheme']}://{$url['host']}/{$projectPath}", '/').'?ref=coolify.io';
    }

    private function serviceTemplatesLastUpdated(): ?string
    {
        $fetchedAt = get_service_templates_fetched_at();
        if ($fetchedAt instanceof CarbonImmutable) {
            return $fetchedAt
                ->timezone(config('app.timezone'))
                ->format('M j, Y H:i');
        }

        return $this->formatLastModified($this->serviceTemplatesPath());
    }

    private function serviceTemplateLastUpdatedMap(Collection $services): array
    {
        return $services
            ->mapWithKeys(fn ($service, $serviceName) => [
                (string) $serviceName => $this->serviceTemplateLastUpdatedFromPayload($service)
                    ?? $this->serviceTemplateLastUpdated((string) $serviceName),
            ])
            ->all();
    }

    private function serviceTemplateLastUpdatedFromPayload(mixed $service): ?string
    {
        $timestamp = data_get($service, 'template_last_updated_at');

        if (! is_string($timestamp) || $timestamp === '') {
            return null;
        }

        try {
            return CarbonImmutable::parse($timestamp)
                ->timezone(config('app.timezone'))
                ->format('M j, Y H:i');
        } catch (\Throwable) {
            return null;
        }
    }

    private function serviceTemplateLastUpdated(string $serviceName): ?string
    {
        foreach (['yaml', 'yml'] as $extension) {
            $templatePath = base_path("templates/compose/{$serviceName}.{$extension}");

            if (file_exists($templatePath)) {
                return $this->formatLastModified($templatePath);
            }
        }

        return null;
    }

    private function serviceTemplatesPath(): string
    {
        return base_path('templates/'.config('constants.services.file_name'));
    }

    private function formatLastModified(string $path): ?string
    {
        if (! file_exists($path)) {
            return null;
        }

        return CarbonImmutable::createFromTimestamp(filemtime($path))
            ->timezone(config('app.timezone'))
            ->format('M j, Y H:i');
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
        ResourceCreate::rememberChosenCreation($parameters);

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
        ResourceCreate::rememberChosenCreation($parameters);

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
            ResourceCreate::rememberChosenCreation($parameters);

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
