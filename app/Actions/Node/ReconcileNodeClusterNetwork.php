<?php

namespace App\Actions\Node;

use App\Actions\Node\Build\StartQueuedNodeBuilds;
use App\Actions\Sentinel\ResolveFluxPublicUrl;
use App\Enums\NodeOperationStatus;
use App\Models\Node;
use App\Models\NodeBuild;
use App\Models\NodeCluster;
use App\Models\NodeFirewallRule;
use App\Models\NodeOperation;
use App\Models\NodePublishedPort;
use App\Models\NodeWorkload;
use App\Models\User;
use App\Services\Access\AccessResolver;
use App\Services\ClusterMove\ClusterMoveForward;
use App\Support\NodeImages;
use Illuminate\Contracts\Cache\LockTimeoutException;
use Illuminate\Database\Eloquent\Collection;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Sleep;
use Illuminate\Support\Str;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;
use Throwable;

class ReconcileNodeClusterNetwork
{
    use AsAction;

    public const CORROSION_VERSION = 'v1.0.0';

    /** The Caddy release that Sentinel runs on ingress Nodes. */
    public const CADDY_VERSION = 'v2.11.7';

    /** Applies ingress routes and internal DNS names; every Node writes them to Corrosion. */
    public const INGRESS_CAPABILITY = 'ingress.reconcile.v1';

    /** The firewall accepts `stack_rules`: all ports between two addresses (decision 0023). */
    public const STACK_RULES_CAPABILITY = 'network.firewall.stack_rules.v1';

    /** The firewall accepts `ingress_process_rules`: routed ports that only the Caddy process of an ingress Node can reach. */
    public const INGRESS_PROCESS_CAPABILITY = 'network.firewall.ingress_process.v1';

    /** The firewall accepts `outbound_blocked_ips`: workload addresses that cannot connect outside the cluster. */
    public const OUTBOUND_CAPABILITY = 'network.firewall.outbound.v1';

    /** The firewall accepts `published_ports`: host ports that every Node forwards to a workload (decision 0016). */
    public const PUBLISHED_PORTS_CAPABILITY = 'network.firewall.published_ports.v1';

    /**
     * Sentinel translates the published ports of a desired set entry to the active slot, and the
     * firewall forwards a port to the mesh address of another Node (decision 0037).
     */
    public const PUBLISHED_PORTS_LOCAL_CAPABILITY = 'network.published_ports.local.v1';

    /** The Corrosion gossip port (UDP) on the WireGuard address of each Node. */
    public const CORROSION_GOSSIP_PORT = 8787;

    /** The Corrosion API port (TCP) that Sentinel writes to the Corrosion configuration of each Node. */
    public const CORROSION_API_PORT = 8080;

    public const REQUIRED_CAPABILITIES = [
        'network.wireguard.key.ensure.v1',
        'network.wireguard.reconcile.v1',
        'network.firewall.reconcile.v1',
        'discovery.corrosion.inspect.v1',
        'discovery.corrosion.reconcile.v1',
        self::INGRESS_CAPABILITY,
    ];

    private const CORROSION_INSPECTIONS = 20;

    private const MAX_BACKOFF_MINUTES = 30;

    /**
     * Applies the desired network revision Node by Node. Every reachable Node converges on its
     * own: a failing Node becomes `error` and an offline Node stays `pending` without blocking
     * the others. Offline Nodes with a key stay WireGuard and Corrosion peers.
     *
     * @param  list<int>|null  $nodeIds  Limit the run to these member Nodes. Null runs every member.
     * @param  bool  $onlyDueNodes  Skip Nodes that converged or still wait for their retry backoff.
     * @return list<NodeOperation>
     *
     * @throws LockTimeoutException when another network run of this cluster holds the lock.
     */
    public function handle(NodeCluster $cluster, User $user, ?array $nodeIds = null, bool $onlyDueNodes = false): array
    {
        Gate::forUser($user)->authorize('update', $cluster);
        $lock = $cluster->networkLock();
        if (! $lock->get()) {
            throw new LockTimeoutException('Another network reconciliation of this cluster is running.');
        }

        try {
            return $this->reconcile($cluster->refresh(), $user, $nodeIds, $onlyDueNodes);
        } finally {
            $lock->release();
        }
    }

    /**
     * Whether a Corrosion inspection shows the Node joined every reachable peer. Sentinel reports
     * `alive_member_count`; older Sentinels only report `member_state`, which needs every
     * configured peer, including offline ones.
     *
     * @param  array<string, mixed>  $result
     */
    public static function corrosionConverged(array $result, int $expectedAlivePeers): bool
    {
        if (data_get($result, 'version') !== self::CORROSION_VERSION) {
            return false;
        }
        $aliveMembers = data_get($result, 'alive_member_count');
        if (is_numeric($aliveMembers)) {
            return in_array(data_get($result, 'member_state'), ['joining', 'converged'], true)
                && (int) $aliveMembers >= $expectedAlivePeers;
        }

        return data_get($result, 'member_state') === 'converged';
    }

    /** WireGuard needs brackets around an IPv6 endpoint address; Node IPs are stored without them. */
    public static function endpointHost(string $host): string
    {
        return filter_var($host, FILTER_VALIDATE_IP, FILTER_FLAG_IPV6) !== false ? "[{$host}]" : $host;
    }

    /** Whether an automatic run should apply the network to this member Node now. */
    public static function isDue(NodeCluster $cluster, Node $node): bool
    {
        if (is_array($node->network_pending_leave)) {
            return true;
        }

        return match ($cluster->nodeNetworkState($node)) {
            'converged' => false,
            'error' => $node->network_next_attempt_at === null || ! $node->network_next_attempt_at->isFuture(),
            default => true,
        };
    }

    /**
     * @param  list<int>|null  $nodeIds
     * @return list<NodeOperation>
     */
    private function reconcile(NodeCluster $cluster, User $user, ?array $nodeIds, bool $onlyDueNodes): array
    {
        $fullRun = $nodeIds === null;

        try {
            $members = $this->members($cluster);
            if ($members->isEmpty()) {
                throw new RuntimeException('Assign at least one server before network activation.');
            }
            if ($fullRun) {
                $cluster->update(['network_status' => 'reconciling']);
            }
            foreach ($members as $node) {
                if (blank($node->workload_cidr)) {
                    AssignNodeToCluster::run($cluster, $node);
                    $node->refresh();
                }
                foreach ($node->workloads as $workload) {
                    EnsureNodeWorkloadAddress::run($node, $workload, instance: (int) $workload->pivot->instance);
                }
            }
            $cluster->refresh();
            $members = $this->members($cluster);

            $targets = $fullRun ? $members : $members->whereIn('id', $nodeIds)->values();
            if ($onlyDueNodes) {
                $targets = $targets->filter(fn (Node $node): bool => self::isDue($cluster, $node))->values();
            }

            $attempt = (string) Str::uuid();
            $operations = [];
            /** @var array<int, string> $failures */
            $failures = [];
            /** @var array<int, Node> $ready */
            $ready = [];
            $peerSetChanged = false;

            $prepare = function (Collection $nodes) use (&$operations, &$failures, &$ready, &$peerSetChanged, $cluster, $user, $attempt): void {
                foreach ($nodes as $node) {
                    if (isset($ready[$node->id]) || isset($failures[$node->id])) {
                        continue;
                    }
                    if (! $node->canReceiveNetworkCommands()) {
                        $this->markPending($cluster, $node);

                        continue;
                    }
                    try {
                        foreach (self::REQUIRED_CAPABILITIES as $capability) {
                            $node->ensureCapability($capability);
                        }
                        if (! LeaveNodeClusterNetwork::completePending($node)) {
                            throw new RuntimeException('The server is still leaving its previous cluster network.');
                        }
                        if (blank($node->wireguard_public_key)) {
                            $operations[] = $this->runOperation($node, $user, $attempt, 'network.wireguard.key.ensure.v1', [
                                'interface' => $cluster->wireguard_interface,
                            ]);
                            $node->refresh();
                            if (blank($node->wireguard_public_key)) {
                                throw new RuntimeException('The server did not report a WireGuard public key.');
                            }
                            $peerSetChanged = true;
                        }
                        $ready[$node->id] = $node;
                    } catch (Throwable $exception) {
                        $failures[$node->id] = $exception->getMessage();
                    }
                }
            };
            $prepare($targets);

            if ($peerSetChanged) {
                // A new peer joined the mesh: every other Node needs a new revision with it.
                $cluster->increment('desired_revision');
                $cluster->refresh();
                $prepare($this->members($cluster));
            }

            $members = $this->members($cluster);
            $peers = $members->filter(fn (Node $node): bool => filled($node->wireguard_public_key) && filled($node->wireguard_ip) && filled($node->workload_cidr));
            $fluxProbeHost = trim((string) parse_url(rescue(fn () => (new ResolveFluxPublicUrl)->resolve(), '', report: false), PHP_URL_HOST), '[]');
            $firewallRules = $this->firewallRules($cluster);
            $stackRules = $this->stackRules($cluster);
            $publishedPortTargets = $this->publishedPortTargets($cluster);
            $ingressRules = self::ingressRules($cluster);
            $outboundBlockedIps = $this->outboundBlockedIps($cluster);
            // The builder Nodes run BuildKit once the cluster has a workload that builds.
            $builds = $cluster->runsBuilds();
            $workloadCidrs = $members->pluck('workload_cidr')->filter()->values()->all();
            $ingressRoutes = [];
            $workloadNames = [];
            $ingressRoutesError = null;
            try {
                $ingressRoutes = BuildNodeClusterIngressRoutes::run($cluster);
                $workloadNames = BuildNodeClusterIngressRoutes::names($cluster);
            } catch (RuntimeException $exception) {
                $ingressRoutesError = $exception->getMessage();
            }

            /** @var array<int, Node> $applied */
            $applied = [];
            foreach ($ready as $nodeId => $node) {
                try {
                    $nodePeers = $peers->where('id', '!=', $node->id)->values();
                    $operations[] = $this->runOperation($node, $user, $attempt, 'network.wireguard.reconcile.v1', [
                        'interface' => $cluster->wireguard_interface,
                        'address' => $node->wireguard_ip.'/32',
                        'listen_port' => $cluster->wireguard_port,
                        'revision' => $cluster->desired_revision,
                        'peers' => $nodePeers->map(fn (Node $peer): array => [
                            'public_key' => $peer->wireguard_public_key,
                            'endpoint' => $peer->wireguard_endpoint ?: self::endpointHost($peer->ip).':'.$cluster->wireguard_port,
                            'allowed_ips' => [$peer->wireguard_ip.'/32', $peer->workload_cidr],
                            'persistent_keepalive_seconds' => 25,
                        ])->all(),
                        'flux_probe_host' => $fluxProbeHost,
                    ]);
                    $operations[] = $this->runOperation($node, $user, $attempt, 'network.firewall.reconcile.v1', [
                        'revision' => $cluster->desired_revision,
                        'wireguard_port' => $cluster->wireguard_port,
                        'wireguard_interface' => $cluster->wireguard_interface,
                        'cluster_cidr' => $cluster->cidr,
                        'local_node_ip' => $node->wireguard_ip,
                        'flux_probe_host' => $fluxProbeHost,
                        'workload_cidrs' => $workloadCidrs,
                        ...self::ingressPayload($node, $firewallRules, $ingressRules),
                        // An older Sentinel ignores the field; the setting cannot be turned off until every Node supports it.
                        ...($node->supportsCapability(self::OUTBOUND_CAPABILITY) === true ? ['outbound_blocked_ips' => $outboundBlockedIps] : []),
                        // An older Sentinel ignores unknown fields; the services of a stack then cannot reach each other.
                        ...($node->supportsCapability(self::STACK_RULES_CAPABILITY) === true ? ['stack_rules' => $stackRules] : []),
                        // An older Sentinel would ignore the field and leave the ports closed.
                        ...($node->supportsCapability(self::PUBLISHED_PORTS_CAPABILITY) === true ? ['published_ports' => self::publishedPorts($publishedPortTargets, $node)] : []),
                    ]);
                    $operations[] = $this->runOperation($node, $user, $attempt, 'discovery.corrosion.reconcile.v1', [
                        'version' => self::CORROSION_VERSION,
                        'cluster_id' => $cluster->uuid,
                        'bind_address' => $node->wireguard_ip,
                        'node_dns_name' => $node->discoveryDnsName(),
                        'peers' => $nodePeers->map(fn (Node $peer): string => $peer->wireguard_ip.':'.self::CORROSION_GOSSIP_PORT)->all(),
                    ]);
                    $applied[$nodeId] = $node;
                } catch (Throwable $exception) {
                    $failures[$nodeId] = $exception->getMessage();
                }
            }

            // Corrosion only has to see the peers that can answer: Nodes applied in this run and
            // reachable Nodes that already converged.
            $healthy = collect(array_keys($applied))->merge(
                $members->filter(fn (Node $node): bool => ! isset($ready[$node->id]) && ! isset($failures[$node->id])
                    && $cluster->nodeNetworkState($node) === 'converged'
                    && $node->canReceiveNetworkCommands())->pluck('id'),
            )->unique();
            $converging = $applied;
            for ($inspection = 1; $inspection <= self::CORROSION_INSPECTIONS && $converging !== []; $inspection++) {
                foreach ($converging as $nodeId => $node) {
                    try {
                        $operation = $this->runOperation(
                            $node,
                            $user,
                            "{$attempt}:corrosion-inspection-{$inspection}",
                            'discovery.corrosion.inspect.v1',
                            [],
                        );
                        $operations[] = $operation;
                        $expectedPeers = $healthy->reject(fn (int $id): bool => $id === $nodeId)->count();
                        if (self::corrosionConverged($operation->result ?? [], $expectedPeers)) {
                            $node->refresh()->update(['corrosion_status' => 'converged']);
                            unset($converging[$nodeId]);
                        }
                    } catch (Throwable $exception) {
                        $failures[$nodeId] = $exception->getMessage();
                        unset($converging[$nodeId], $applied[$nodeId]);
                        $healthy = $healthy->reject(fn (int $id): bool => $id === $nodeId);
                    }
                }
                if ($converging !== [] && $inspection < self::CORROSION_INSPECTIONS) {
                    Sleep::usleep(500_000);
                }
            }
            foreach ($converging as $nodeId => $node) {
                $failures[$nodeId] = "Corrosion did not converge on server {$node->name}.";
                unset($applied[$nodeId]);
            }

            // Ingress is the last step: Caddy reads its routes and endpoints from a converged Corrosion.
            $tls = $this->ingressTls($cluster);
            foreach ($applied as $nodeId => $node) {
                try {
                    $operations[] = $this->reconcileIngress($cluster, $node->refresh(), $user, $attempt, $ingressRoutes, $workloadNames, $ingressRoutesError, $tls);
                } catch (Throwable $exception) {
                    $failures[$nodeId] = $exception->getMessage();
                    unset($applied[$nodeId]);
                }
            }

            // Builds come after the network. A failed builder only stops builds on that Node;
            // routing and DNS stay converged.
            if ($builds) {
                foreach ($applied as $node) {
                    $this->reconcileBuilder($node->refresh(), $user, $attempt);
                }
            }

            foreach ($applied as $node) {
                $node->refresh()->update([
                    'network_status' => 'converged',
                    'network_error' => null,
                    'network_attempts' => 0,
                    'network_next_attempt_at' => null,
                ]);
            }
            foreach ($failures as $nodeId => $message) {
                $this->markError(Node::query()->findOrFail($nodeId), $message);
            }

            $cluster->refresh();
            $status = $cluster->deriveNetworkStatus();
            $cluster->update(array_filter([
                // A Node-scoped run must not hide a queued full reconciliation.
                'network_status' => $fullRun || $cluster->network_status !== 'reconciling' ? $status : null,
                'last_reconciled_at' => $applied !== [] ? now() : null,
            ], fn ($value) => $value !== null));

            return $operations;
        } catch (Throwable $exception) {
            if ($fullRun) {
                $cluster->update(['network_status' => 'error']);
            }
            throw $exception;
        }
    }

    /**
     * Every Node gets the full route and internal name lists, because Sentinel writes them to
     * Corrosion from any Node. `enabled` only controls Caddy: Nodes that are not ingress Nodes
     * get `enabled: false`, so a Node that served ingress before removes Caddy.
     *
     * HTTPS is sent only to Nodes that support it: an older Sentinel or Flux would drop the fields.
     *
     * @param  list<array<string, mixed>>  $routes  See BuildNodeClusterIngressRoutes::handle().
     * @param  list<array{name: string, workload_id: string, namespace: string}>  $names
     * @param  array{key: string, issuer_id: ?int, public_ips: list<string>, acme_ca_pem: ?string}|null  $tls
     */
    private function reconcileIngress(NodeCluster $cluster, Node $node, User $user, string $attempt, array $routes, array $names, ?string $routesError, ?array $tls): NodeOperation
    {
        // Without the full lists a Node would write an empty route and name table.
        if ($routesError !== null) {
            throw new RuntimeException($routesError);
        }
        $request = [
            'enabled' => (bool) $node->is_ingress,
            'caddy_version' => self::CADDY_VERSION,
            'revision' => $cluster->desired_revision,
            'routes' => $routes,
            'names' => $names,
        ];
        $secrets = [];
        // An older Sentinel keeps the address of the v4 server as the client address.
        if ($node->is_ingress && $node->supportsCapability(NodeCluster::INGRESS_TRUSTED_FORWARDS_CAPABILITY) === true) {
            $request['trusted_forward_ips'] = ClusterMoveForward::trustedAddresses($cluster);
        }
        if ($tls !== null && $node->is_ingress) {
            $request['tls_enabled'] = true;
            $secrets['tls_key'] = $tls['key'];
            if ($tls['previous_key'] !== null) {
                $secrets['tls_previous_key'] = $tls['previous_key'];
            }
            if ($tls['issuer_id'] === $node->id) {
                $request['tls_issuer'] = true;
                $request['acme_directory_url'] = (string) config('constants.coolify.acme_directory_url');
                $request['ingress_public_ips'] = $tls['public_ips'];
                if ($tls['acme_ca_pem'] !== null) {
                    $request['acme_ca_pem'] = $tls['acme_ca_pem'];
                }
            }
        }

        return $this->runOperation($node, $user, $attempt, self::INGRESS_CAPABILITY, $request, $secrets);
    }

    /**
     * Converges BuildKit on a Node: it runs on a builder Node and stops elsewhere. Errors are
     * recorded on the Node and do not fail its network.
     */
    private function reconcileBuilder(Node $node, User $user, string $attempt): void
    {
        if ($node->supportsCapability(NodeImages::BUILDER_CAPABILITY) !== true) {
            return;
        }
        try {
            $this->runOperation($node, $user, $attempt, NodeImages::BUILDER_CAPABILITY, self::builderRequest($node));
        } catch (Throwable $exception) {
            $node->mergeMetadata(['build_error' => mb_substr($exception->getMessage(), 0, 2000)]);

            return;
        }
        // A builder that runs again, or a new limit, frees build slots (decision 0035).
        if ($node->node_cluster_id !== null && data_get($node->refresh()->metadata, 'builder_running') === true) {
            StartQueuedNodeBuilds::run((int) $node->node_cluster_id);
        }
    }

    /**
     * The builder request: the role, and the BuildKit limits of the Node (decision 0035) for a
     * Sentinel that applies them. A limit of 0 is the default of Sentinel: 50% of the memory of
     * the Node, no CPU limit, and 20% of the root disk for the build cache.
     *
     * @return array<string, bool|int>
     */
    public static function builderRequest(Node $node): array
    {
        $request = ['enabled' => $node->canBuild()];
        if ($node->supportsCapability(NodeBuild::CONCURRENT_CAPABILITY) !== true) {
            return $request;
        }

        return [
            ...$request,
            'max_used_space_bytes' => (int) ($node->build_cache_bytes ?? 0),
            'memory_limit_bytes' => (int) ($node->build_memory_limit_bytes ?? 0),
            'cpu_limit_millis' => (int) ($node->build_cpu_limit_millis ?? 0),
        ];
    }

    /**
     * The HTTPS settings of this run, or null while a member Node cannot serve HTTPS. The issuer
     * is the recorded one: SyncNodeReachability and SetNodeTlsIssuer are the only writers, and they queue
     * a revision for every Node when the role moves, so the previous issuer always learns that it stopped.
     *
     * @return array{key: string, previous_key: ?string, issuer_id: ?int, public_ips: list<string>, acme_ca_pem: ?string}|null
     */
    private function ingressTls(NodeCluster $cluster): ?array
    {
        if (! $cluster->supportsIngressTls()) {
            return null;
        }
        $publicIps = $cluster->nodes()
            ->where('is_ingress', true)
            ->orderBy('id')
            ->pluck('ip')
            ->filter(fn ($ip): bool => filter_var(normalizeIpAddress((string) $ip), FILTER_VALIDATE_IP) !== false)
            ->map(fn ($ip): string => normalizeIpAddress((string) $ip));
        // In development the ingress Nodes are VMs on a private network behind the DEV_SEED_IP:80 forward.
        $devSeedIp = (string) config('constants.coolify.dev_seed_ip');
        if (isDev() && filter_var($devSeedIp, FILTER_VALIDATE_IP, FILTER_FLAG_NO_RES_RANGE) !== false) {
            $publicIps->push($devSeedIp);
        }

        return [
            'key' => $cluster->ingressTlsKey(),
            'previous_key' => $cluster->isRotatingIngressTlsKey() ? $cluster->ingress_tls_previous_key : null,
            'issuer_id' => $cluster->ingress_tls_issuer_node_id,
            'public_ips' => $publicIps->unique()->values()->all(),
            'acme_ca_pem' => $this->acmeCaPem(),
        ];
    }

    /** The configured test CA for the ACME directory, or null for the system roots. */
    private function acmeCaPem(): ?string
    {
        $path = config('constants.coolify.acme_ca_file');
        if (! is_string($path) || $path === '') {
            return null;
        }
        $pem = @file_get_contents($path);
        if (! is_string($pem) || ! str_contains($pem, '-----BEGIN CERTIFICATE-----')) {
            // The issuer then fails each order with a TLS error; the network itself must still converge.
            Log::warning("The ACME CA file {$path} cannot be read. The certificate issuer uses the system roots.");

            return null;
        }

        return $pem;
    }

    private function markPending(NodeCluster $cluster, Node $node): void
    {
        if ($cluster->nodeNetworkState($node) === 'converged') {
            return;
        }
        $node->refresh()->update(['network_status' => 'pending', 'network_error' => null]);
    }

    private function markError(Node $node, string $message): void
    {
        $attempts = $node->network_attempts + 1;
        $node->update([
            'network_status' => 'error',
            'network_error' => mb_substr($message, 0, 2000),
            'network_attempts' => $attempts,
            'network_next_attempt_at' => now()->addMinutes(min(2 ** min($attempts - 1, 10), self::MAX_BACKOFF_MINUTES)),
        ]);
    }

    /**
     * The rules of the cluster. A rule from a workload also allows the previews of that workload
     * whose pull request is not from a fork (decision 0025), from the parent link, not from copies.
     *
     * @return list<array{source_ip: string, destination_ip: string, protocol: string, port: int}>
     */
    private function firewallRules(NodeCluster $cluster): array
    {
        return NodeFirewallRule::query()
            ->with([
                'sourceWorkload.nodes',
                'sourceWorkload.previews' => fn ($query) => $query->withoutGlobalScopes()->where('pull_request_from_fork', false),
                'sourceWorkload.previews.nodes',
                'sourceNode',
                'destinationWorkload.nodes',
            ])
            ->where('node_cluster_id', $cluster->id)
            ->orderBy('id')
            ->get()
            ->flatMap(function (NodeFirewallRule $rule) use ($cluster) {
                $sources = $rule->sourceNode !== null
                    ? collect([$rule->sourceNode->wireguard_ip])->filter()
                    : self::containerAddresses($rule->sourceWorkload->nodes->where('node_cluster_id', $cluster->id))
                        ->concat($rule->sourceWorkload->previews->flatMap(fn (NodeWorkload $preview) => self::containerAddresses($preview->nodes->where('node_cluster_id', $cluster->id))))
                        ->unique()
                        ->values();
                $destinations = self::containerAddresses($rule->destinationWorkload->nodes->where('node_cluster_id', $cluster->id));

                return $sources->crossJoin($destinations)->map(fn (array $addresses): array => [
                    'source_ip' => $addresses[0],
                    'destination_ip' => $addresses[1],
                    'protocol' => $rule->protocol,
                    'port' => $rule->port,
                ]);
            })
            ->values()
            ->all();
    }

    /**
     * All traffic, on every port, between the services of each stack, as in a Compose project
     * network (decision 0023). Built from the stack membership and both container slots of each
     * placement, so the allows follow every move and rolling deploy.
     *
     * @return list<array{source_ip: string, destination_ip: string}>
     */
    private function stackRules(NodeCluster $cluster): array
    {
        return app(AccessResolver::class)->withoutVisibilityScope(fn () => NodeWorkload::query()
            ->where('team_id', $cluster->team_id)
            ->whereNotNull('node_stack_id')
            ->whereHas('stack', fn ($query) => $query->where('node_cluster_id', $cluster->id))
            ->with(['nodes' => fn ($query) => $query->where('nodes.node_cluster_id', $cluster->id)])
            ->orderBy('id')
            ->get())
            ->groupBy('node_stack_id')
            ->flatMap(function ($services) {
                $addresses = $services->map(fn (NodeWorkload $workload) => self::containerAddresses($workload->nodes));

                return $addresses->flatMap(fn ($sources, int $source) => $addresses
                    ->except($source)
                    ->flatten()
                    ->crossJoin($sources)
                    ->map(fn (array $pair): array => ['source_ip' => $pair[1], 'destination_ip' => $pair[0]]));
            })
            ->unique(fn (array $rule): string => "{$rule['source_ip']}|{$rule['destination_ip']}")
            ->sortBy(fn (array $rule): string => "{$rule['source_ip']}|{$rule['destination_ip']}")
            ->values()
            ->all();
    }

    /**
     * Each published port of the cluster, with the container address of its workload on each Node
     * that runs it, by Node id in id order. The address is the one of the slot that runs (decision
     * 0022), else of the other slot. `running` is false when the inventory has no running container
     * there, for example on the target of a move before its deploy, or on the source of a move
     * whose target is ready. `local` is true when Sentinel on the Node translates the port to its
     * own container (decision 0037), and `mesh_ip` is the WireGuard address of the Node.
     *
     * @return list<array{port: NodePublishedPort, addresses: array<int, array{ip: string, running: bool, local: bool, mesh_ip: ?string}>}>
     */
    private function publishedPortTargets(NodeCluster $cluster): array
    {
        $leaving = self::leavingPlacements();
        $local = [];

        return NodePublishedPort::query()
            ->where('node_cluster_id', $cluster->id)
            // The lowest instance first: a Node forwards a published port to one container, of instance 1 (decision 0042).
            ->with(['workload.nodes' => fn ($query) => $query->where('nodes.node_cluster_id', $cluster->id)->orderBy('nodes.id')->orderBy('node_workload_nodes.instance')])
            ->orderBy('protocol')
            ->orderBy('host_port')
            ->get()
            ->map(fn (NodePublishedPort $port): array => [
                'port' => $port,
                'addresses' => $port->workload->nodes->unique('id')->mapWithKeys(function (Node $node) use ($port, $leaving, &$local): array {
                    $instance = (int) $node->pivot->instance;
                    $slot = $port->workload->containerSlotOn($node, $instance);
                    $address = $node->pivot->{$slot->addressColumn()} ?: $node->pivot->{$slot->other()->addressColumn()};
                    if (blank($address)) {
                        return [];
                    }
                    // The inventory of an unreachable Node is old: its containers do not count.
                    $running = $node->is_reachable
                        && ! isset($leaving[$node->id][$port->node_workload_id])
                        && $port->workload->containers()
                            ->where('node_id', $node->id)
                            ->where('name', $slot->containerName($port->workload, $instance))
                            ->where('state', 'running')
                            ->exists();

                    $local[$node->id] ??= SyncNodeWorkloadSet::localPublishedPorts($node);

                    return [$node->id => [
                        'ip' => $address,
                        'running' => $running,
                        'local' => isset($local[$node->id][$port->node_workload_id]),
                        'mesh_ip' => $node->wireguard_ip,
                    ]];
                })->all(),
            ])
            ->all();
    }

    /**
     * The sources of the moves whose target is ready: their container is removed next, so a
     * published port forwards to the target (decision 0016).
     *
     * @return array<int, array<int, true>> Workload ids by Node id.
     */
    private static function leavingPlacements(): array
    {
        $leaving = [];
        NodeOperation::query()
            ->where('command_type', 'workload.move.v1')
            ->whereIn('status', NodeOperation::ACTIVE_MOVE_STATUSES)
            ->get(['id', 'node_id', 'node_workload_id', 'request', 'result'])
            ->filter(fn (NodeOperation $operation): bool => data_get($operation->result, 'target_ready') === true)
            ->each(function (NodeOperation $operation) use (&$leaving): void {
                foreach ([$operation->node_workload_id, ...$operation->groupWorkloadIds()] as $workloadId) {
                    $leaving[$operation->node_id][$workloadId] = true;
                }
            });

        return $leaving;
    }

    /**
     * The published ports for one Node, with one destination each: nftables forwards a port to
     * one address. Only running containers count while one runs. The container on this Node
     * comes first, so the client address stays. Else the container on the Node with the lowest
     * id, over WireGuard. A port of a workload without a container address is left out.
     *
     * When Sentinel translates the port on a Node (decision 0037), that Node gets no rule here: its
     * desired set entry has the port. Another Node forwards to the mesh address of that Node, with
     * the same port, so a rolling deploy there changes no rule here.
     *
     * @param  list<array{port: NodePublishedPort, addresses: array<int, array{ip: string, running: bool, local: bool, mesh_ip: ?string}>}>  $targets  See publishedPortTargets().
     * @return list<array{protocol: string, host_port: int, destination_ip: string, container_port: int, source_cidrs: list<string>}>
     */
    public static function publishedPorts(array $targets, Node $node): array
    {
        $ports = [];
        foreach ($targets as ['port' => $port, 'addresses' => $addresses]) {
            if ($addresses[$node->id]['local'] ?? false) {
                continue;
            }
            $running = array_filter($addresses, fn (array $address): bool => $address['running']);
            // While none runs, a Node where Sentinel starts it again comes before a stopped container.
            $starting = array_filter($addresses, fn (array $address): bool => $address['local']);
            $candidates = $running !== [] ? $running : ($starting !== [] ? $starting : $addresses);
            $destination = $candidates[$node->id] ?? reset($candidates);
            if ($destination === false) {
                continue;
            }
            $remote = $destination['local'] && filled($destination['mesh_ip']);
            $ports[] = [
                'protocol' => $port->protocol,
                'host_port' => $port->host_port,
                'destination_ip' => $remote ? $destination['mesh_ip'] : $destination['ip'],
                'container_port' => $remote ? $port->host_port : $port->container_port,
                'source_cidrs' => array_values($port->source_cidrs ?? []),
            ];
        }

        return $ports;
    }

    /**
     * One allow from each ingress Node to each container and domain port that an ingress route
     * reaches, so only Caddy on the ingress Nodes can connect to it (decision 0005).
     *
     * @return list<array{source_ip: string, destination_ip: string, protocol: string, port: int}>
     */
    private static function ingressRules(NodeCluster $cluster): array
    {
        $sources = $cluster->nodes()->where('is_ingress', true)->whereNotNull('wireguard_ip')->orderBy('id')->pluck('wireguard_ip');

        return BuildNodeClusterIngressRoutes::routedWorkloads($cluster)
            ->flatMap(fn (NodeWorkload $workload) => $sources
                ->crossJoin(self::containerAddresses($workload->nodes), $workload->domainPorts())
                ->map(fn (array $rule): array => [
                    'source_ip' => $rule[0],
                    'destination_ip' => $rule[1],
                    'protocol' => 'tcp',
                    'port' => $rule[2],
                ]))
            ->unique(fn (array $rule): string => "{$rule['source_ip']}|{$rule['destination_ip']}|{$rule['protocol']}|{$rule['port']}")
            ->values()
            ->all();
    }

    /**
     * The firewall rules of one Node. Ingress allows go in `rules` with the ingress Node as the source,
     * so other Nodes accept them only from Caddy's Node; the wide `ingress_rules` field (any host
     * source) stays unused. On an ingress Node that supports it, its own allows become
     * `ingress_process_rules`, so only the Caddy process, not every process of the host, reaches them.
     *
     * @param  list<array{source_ip: string, destination_ip: string, protocol: string, port: int}>  $firewallRules
     * @param  list<array{source_ip: string, destination_ip: string, protocol: string, port: int}>  $ingressRules
     * @return array{rules: list<array{source_ip: string, destination_ip: string, protocol: string, port: int}>, ingress_process_rules?: list<array{destination_ip: string, protocol: string, port: int}>}
     */
    private static function ingressPayload(Node $node, array $firewallRules, array $ingressRules): array
    {
        if (! $node->is_ingress || $node->supportsCapability(self::INGRESS_PROCESS_CAPABILITY) !== true) {
            return ['rules' => [...$firewallRules, ...$ingressRules]];
        }
        [$own, $others] = collect($ingressRules)->partition(fn (array $rule): bool => $rule['source_ip'] === $node->wireguard_ip);

        return [
            'rules' => [...$firewallRules, ...$others->values()->all()],
            'ingress_process_rules' => $own->map(fn (array $rule): array => [
                'destination_ip' => $rule['destination_ip'],
                'protocol' => $rule['protocol'],
                'port' => $rule['port'],
            ])->values()->all(),
        ];
    }

    /**
     * The container addresses of the workloads whose outbound traffic is blocked, with their previews.
     *
     * @return list<string>
     */
    private function outboundBlockedIps(NodeCluster $cluster): array
    {
        return app(AccessResolver::class)->withoutVisibilityScope(fn () => NodeWorkload::query()
            ->where('team_id', $cluster->team_id)
            ->where(fn ($query) => $query->where('is_outbound_enabled', false)
                ->orWhereHas('previewOf', fn ($parent) => $parent->where('is_outbound_enabled', false)))
            ->with(['nodes' => fn ($query) => $query->where('nodes.node_cluster_id', $cluster->id)])
            ->orderBy('id')
            ->get())
            ->flatMap(fn (NodeWorkload $workload) => self::containerAddresses($workload->nodes))
            ->unique()
            ->sort()
            ->values()
            ->all();
    }

    /**
     * Both container slots of each placement, so a rolling deploy needs no network change.
     *
     * @param  Collection<int, Node>  $nodes  Nodes of a workload, with the placement pivot.
     * @return \Illuminate\Support\Collection<int, string>
     */
    private static function containerAddresses(Collection $nodes): \Illuminate\Support\Collection
    {
        return $nodes->flatMap(fn (Node $node): array => [$node->pivot->container_ip, $node->pivot->next_container_ip])->filter()->values();
    }

    /** @return Collection<int, Node> */
    private function members(NodeCluster $cluster): Collection
    {
        return Node::query()
            ->where('team_id', $cluster->team_id)
            ->where('node_cluster_id', $cluster->id)
            ->orderBy('id')
            ->get();
    }

    /**
     * @param  array<string, mixed>  $payload
     * @param  array<string, mixed>  $secrets  Sent to Flux with the payload, but not stored in the operation.
     */
    private function runOperation(Node $node, User $user, string $attempt, string $commandType, array $payload, array $secrets = []): NodeOperation
    {
        $operation = CreateOperation::run(
            $node,
            $commandType,
            "cluster-network:{$attempt}:{$commandType}",
            request: $payload,
            requestedBy: $user,
        );

        try {
            TransitionOperation::run($operation, NodeOperationStatus::DISPATCHED);
            $operation = TransitionOperation::run($operation, NodeOperationStatus::RUNNING);
            $result = $this->dispatch($operation, $secrets);
            $operation = TransitionOperation::run($operation, NodeOperationStatus::VERIFYING, result: $result);
            $this->recordObservedState($operation->node, $commandType, $result);

            return TransitionOperation::run($operation, NodeOperationStatus::SUCCEEDED, result: $result);
        } catch (Throwable $exception) {
            $operation->refresh();
            if (! $operation->status->isFinal()) {
                TransitionOperation::run($operation, NodeOperationStatus::FAILED, error: mb_substr($exception->getMessage(), 0, 2000));
            }
            throw $exception;
        }
    }

    /**
     * @param  array<string, mixed>  $secrets
     * @return array<string, mixed>
     */
    private function dispatch(NodeOperation $operation, array $secrets): array
    {
        $url = config('constants.flux.internal_url');
        $token = config('constants.flux.internal_token');
        if (! is_string($url) || blank($url) || ! is_string($token) || blank($token)) {
            throw new RuntimeException('Flux internal API configuration is incomplete.');
        }
        $path = Str::beforeLast($operation->command_type, '.v1');
        // The builder command can pull its image first.
        $timeout = $operation->command_type === NodeImages::BUILDER_CAPABILITY ? 660 : 180;
        $response = Http::withToken($token)->acceptJson()->connectTimeout(10)->timeout($timeout)
            ->post(rtrim($url, '/').'/v1/commands/'.$path, [
                'server_id' => $operation->node->uuid,
                'command_id' => $operation->uuid,
                ...$operation->request,
                ...$secrets,
            ]);
        $response->throw();
        $result = $response->json();
        if (! is_array($result) || data_get($result, 'command_id') !== $operation->uuid || ! is_numeric(data_get($result, 'observed_at_unix_ms'))) {
            throw new RuntimeException('Flux returned an invalid network command result.');
        }
        $this->validateResult($operation, $result);

        return $result;
    }

    /** @param array<string, mixed> $result */
    private function validateResult(NodeOperation $operation, array $result): void
    {
        $valid = match ($operation->command_type) {
            'network.wireguard.key.ensure.v1' => filled(data_get($result, 'public_key')),
            'network.wireguard.reconcile.v1' => data_get($result, 'rollback_cancelled') === true
                && data_get($result, 'drifted') === false
                && data_get($result, 'applied_revision') === data_get($operation->request, 'revision')
                && data_get($result, 'listen_port') === data_get($operation->request, 'listen_port')
                && filled(data_get($result, 'public_key'))
                && count(data_get($result, 'peers', [])) === count(data_get($operation->request, 'peers', [])),
            NodeImages::BUILDER_CAPABILITY => data_get($result, 'enabled') === data_get($operation->request, 'enabled')
                && data_get($result, 'running') === data_get($operation->request, 'enabled'),
            'network.firewall.reconcile.v1' => data_get($result, 'rollback_cancelled') === true
                && data_get($result, 'ingress_enforced') === true
                && data_get($result, 'drifted') === false
                && data_get($result, 'applied_revision') === data_get($operation->request, 'revision')
                && data_get($result, 'table') === 'coolify_cluster',
            'discovery.corrosion.reconcile.v1' => data_get($result, 'version') === self::CORROSION_VERSION
                && in_array(data_get($result, 'member_state'), ['configured', 'joining', 'converged'], true)
                && is_numeric(data_get($result, 'endpoint_count')),
            'discovery.corrosion.inspect.v1' => data_get($result, 'version') === self::CORROSION_VERSION
                && in_array(data_get($result, 'member_state'), ['joining', 'converged'], true)
                && is_numeric(data_get($result, 'endpoint_count')),
            self::INGRESS_CAPABILITY => data_get($result, 'enabled') === data_get($operation->request, 'enabled')
                && data_get($result, 'revision') === data_get($operation->request, 'revision')
                && data_get($result, 'route_count') === count(data_get($operation->request, 'routes', []))
                && data_get($result, 'name_count') === count(data_get($operation->request, 'names', []))
                && (bool) data_get($result, 'tls_enabled', false) === (bool) data_get($operation->request, 'tls_enabled', false)
                && (data_get($operation->request, 'enabled') !== true || data_get($result, 'active') === true),
            default => false,
        };

        if (! $valid) {
            throw new RuntimeException('Flux returned unsafe or incomplete network state.');
        }
    }

    /** @param array<string, mixed> $result */
    private function recordObservedState(Node $node, string $commandType, array $result): void
    {
        match ($commandType) {
            'network.wireguard.key.ensure.v1' => $node->update(['wireguard_public_key' => data_get($result, 'public_key')]),
            'network.wireguard.reconcile.v1' => $node->update([
                'wireguard_public_key' => data_get($result, 'public_key', $node->wireguard_public_key),
                'network_applied_revision' => data_get($result, 'applied_revision'),
                'network_observed_state' => $result,
                'wireguard_last_handshake_at' => collect(data_get($result, 'peers', []))->max('latest_handshake_unix_seconds')
                    ? now()->setTimestamp((int) collect(data_get($result, 'peers', []))->max('latest_handshake_unix_seconds'))
                    : null,
            ]),
            'discovery.corrosion.reconcile.v1', 'discovery.corrosion.inspect.v1' => $node->mergeMetadata([
                'corrosion_endpoint_count' => (int) data_get($result, 'endpoint_count', 0),
                'corrosion_last_convergence_unix_seconds' => data_get($result, 'last_convergence_unix_seconds'),
            ], [
                'corrosion_status' => data_get($result, 'member_state'),
                'corrosion_version' => data_get($result, 'version'),
            ]),
            'network.firewall.reconcile.v1' => $node->mergeMetadata([
                'firewall_applied_revision' => data_get($result, 'applied_revision'),
                'firewall_configuration_hash' => data_get($result, 'configuration_hash'),
            ]),
            NodeImages::BUILDER_CAPABILITY => $node->mergeMetadata([
                'builder_enabled' => (bool) data_get($result, 'enabled'),
                'builder_running' => (bool) data_get($result, 'running'),
                'builder_apparmor_profile' => (bool) data_get($result, 'apparmor_profile'),
                // Sentinel replaces BuildKit with new limits only while no build runs; no new build starts until then.
                'builder_replace_pending' => (bool) data_get($result, 'replace_pending', false),
                'builder_memory_limit_bytes' => data_get($result, 'memory_limit_bytes'),
                'build_error' => null,
            ]),
            self::INGRESS_CAPABILITY => $node->mergeMetadata([
                'ingress_enabled' => data_get($result, 'enabled'),
                'ingress_active' => data_get($result, 'active'),
                'ingress_applied_revision' => data_get($result, 'revision'),
                'ingress_route_count' => data_get($result, 'route_count'),
                'ingress_name_count' => data_get($result, 'name_count'),
                'ingress_caddy_version' => data_get($result, 'caddy_version'),
                'ingress_tls_enabled' => (bool) data_get($result, 'tls_enabled', false),
            ]),
            default => null,
        };
    }
}
