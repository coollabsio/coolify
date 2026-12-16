<?php

namespace App\Services\ClusterMove;

use App\Actions\Node\BuildNodeClusterIngressRoutes;
use App\Actions\Node\QueueNodeClusterNetworkRevision;
use App\Enums\ProxyTypes;
use App\Models\ClusterMove;
use App\Models\NodeCluster;
use App\Models\NodeWorkload;
use App\Models\Server;
use App\Services\Access\AccessResolver;
use App\Services\Dns\DnsResolver;
use Illuminate\Support\Collection;
use RuntimeException;
use Symfony\Component\Yaml\Yaml;
use Throwable;

/**
 * The forward from the v4 proxy to the cluster after a move (decision 0041). Until DNS points
 * only to the ingress Nodes, clients with a cached answer still reach the v4 server, and its proxy
 * sends the moved domains to the ingress Nodes: Traefik and Caddy terminate TLS with the
 * certificate they have and connect over HTTPS with the domain as SNI and Host. The file is
 * `<proxy>/dynamic/coolify-move-<move uuid>.yaml` (Traefik) or `.caddy` (Caddy).
 */
class ClusterMoveForward
{
    /**
     * The DNS end waits this long after the move: some clients keep DNS answers much longer than
     * the TTL (long-lived processes, mobile apps, resolvers that ignore the TTL).
     */
    public const MINIMUM_HOURS = 24;

    /** Below the ACME challenge router of Traefik (math.MaxInt) and above every label router. */
    public const TRAEFIK_PRIORITY = 1000000;

    /** Writes the forward file on the v4 server and records it. Logs why when it cannot. */
    public static function start(ClusterMove $move): void
    {
        $server = $move->source?->destination?->server;
        $cluster = $move->cluster;
        if (! $server instanceof Server || $cluster === null) {
            return;
        }
        $reason = self::refusal($cluster, $server);
        $routes = self::routes($move);
        $nodes = self::ingressAddresses($cluster);
        if ($reason === null && $routes === []) {
            $reason = 'the cluster resource has no domains.';
        }
        if ($reason === null && $nodes === []) {
            $reason = 'the cluster has no ingress server with a public IP address.';
        }
        if ($reason !== null) {
            // Recorded as ended, so the scheduled check does not try again.
            $move->update(['forward_started_at' => now(), 'forward_ended_at' => now()]);
            $move->addLog("No forward from the v4 proxy: {$reason} Clients reach the cluster when DNS points to it.");

            return;
        }
        $isCaddy = $server->proxyType() === ProxyTypes::CADDY->value;
        $file = self::file($move, $server);
        self::write($server, $file, $isCaddy ? self::caddyConfig($routes, $nodes) : self::traefikConfig($move, $routes, $nodes));
        if ($isCaddy) {
            try {
                self::reloadCaddy($server);
            } catch (Throwable $exception) {
                // A file that Caddy rejects would also fail the next proxy start.
                instant_remote_process(['rm -f '.escapeshellarg($file)], $server, false);

                throw $exception;
            }
        }
        $move->update(['forward_started_at' => now(), 'forward_ended_at' => null]);
        $move->addLog('The v4 proxy forwards '.collect($routes)->pluck('host')->unique()->implode(', ').' to the ingress servers of the cluster until DNS points only to them.');
        rescue(fn () => QueueNodeClusterNetworkRevision::run($cluster), report: false);
    }

    /** Removes the forward file and records the end. Throws when the file cannot be removed. */
    public static function end(ClusterMove $move, string $reason): void
    {
        if (! $move->hasActiveForward()) {
            return;
        }
        $server = $move->source?->destination?->server;
        if ($server instanceof Server && ! $server->isTransferredAway()) {
            $file = escapeshellarg(self::file($move, $server));
            instant_remote_process(["rm -f {$file}"], $server);
            if ($server->proxyType() === ProxyTypes::CADDY->value) {
                self::reloadCaddy($server);
            }
        }
        $move->update(['forward_ended_at' => now()]);
        $move->addLog("The v4 proxy no longer forwards the domains: {$reason}");
        if ($move->cluster !== null) {
            rescue(fn () => QueueNodeClusterNetworkRevision::run($move->cluster), report: false);
        }
    }

    /**
     * The scheduled check: starts the forward of completed moves that have none, and ends each
     * forward whose move went back, whose v4 resource is gone, or whose domains resolve only to
     * ingress Nodes, at least MINIMUM_HOURS after the move.
     */
    public static function check(): void
    {
        ClusterMove::query()
            ->where(fn ($query) => $query
                ->where(fn ($query) => $query->where('status', ClusterMove::COMPLETED)->whereNull('forward_started_at'))
                ->orWhere(fn ($query) => $query->whereNotNull('forward_started_at')->whereNull('forward_ended_at')))
            ->get()
            ->each(function (ClusterMove $move): void {
                try {
                    $resource = $move->source;
                    $resourceExists = $resource !== null && ! $resource->trashed();
                    if (! $move->hasActiveForward()) {
                        if ($resourceExists) {
                            self::start($move);
                        }

                        return;
                    }
                    $reason = match (true) {
                        $move->status !== ClusterMove::COMPLETED => 'the move is no longer active.',
                        ! $resourceExists => 'the v4 resource was deleted.',
                        default => self::dnsMovedReason($move),
                    };
                    if ($reason !== null) {
                        self::end($move, $reason);
                    }
                } catch (Throwable $exception) {
                    $move->addLog('The forward from the v4 proxy could not be updated: '.$exception->getMessage());
                }
            });
    }

    /**
     * The domains that the proxy of the server forwards to a cluster now, for the warnings before the
     * proxy stops or the server is deleted.
     *
     * @return list<string>
     */
    public static function forwardedHostsOn(Server $server): array
    {
        return ClusterMove::query()
            ->where('team_id', $server->team_id)
            ->whereNotNull('forward_started_at')
            ->whereNull('forward_ended_at')
            ->get()
            ->filter(fn (ClusterMove $move): bool => $move->source?->destination?->server?->is($server) === true)
            ->flatMap(fn (ClusterMove $move): array => collect(self::routes($move))->pluck('host')->all())
            ->unique()
            ->values()
            ->all();
    }

    /** Why the forward can end because of DNS, or null while a client can still reach the v4 server. */
    public static function dnsMovedReason(ClusterMove $move): ?string
    {
        if ($move->completed_at === null || $move->completed_at->gt(now()->subHours(self::MINIMUM_HOURS))) {
            return null;
        }
        $cluster = $move->cluster;
        $hosts = collect(self::routes($move))->pluck('host')->unique()->values();
        if ($cluster === null || $hosts->isEmpty()) {
            return 'the cluster resource has no domains.';
        }
        $ingress = self::ingressAddresses($cluster);

        return $hosts->every(fn (string $host): bool => self::resolvesOnlyTo($host, $ingress))
            ? 'every domain resolves only to the ingress servers of the cluster.'
            : null;
    }

    /**
     * Whether each configured resolver answers the host with addresses, all of them in $addresses.
     *
     * @param  list<string>  $addresses
     */
    private static function resolvesOnlyTo(string $host, array $addresses): bool
    {
        $resolvers = str((string) data_get(instanceSettings(), 'custom_dns_servers'))->explode(',')->map(fn ($server) => trim($server))->filter()->values();
        if ($resolvers->isEmpty()) {
            $resolvers = collect(['1.1.1.1']);
        }
        foreach ($resolvers as $resolver) {
            $found = [];
            foreach ([DnsResolver::TYPE_A, DnsResolver::TYPE_AAAA] as $type) {
                $records = queryDnsServer($resolver, $host, $type);
                if ($records === false) {
                    return false;
                }
                foreach ($records as $record) {
                    if ($record->getType() === $type) {
                        $found[] = normalizeIpAddress((string) $record->getData());
                    }
                }
            }
            if ($found === [] || array_diff($found, $addresses) !== []) {
                return false;
            }
        }

        return true;
    }

    /**
     * The public addresses of the v4 servers with an active forward to the cluster, in canonical
     * form, for the trusted proxies of the ingress Caddy.
     *
     * @return list<string>
     */
    public static function trustedAddresses(NodeCluster $cluster): array
    {
        return ClusterMove::query()
            ->where('node_cluster_id', $cluster->id)
            ->whereNotNull('forward_started_at')
            ->whereNull('forward_ended_at')
            ->get()
            ->map(fn (ClusterMove $move): string => normalizeIpAddress((string) $move->source?->destination?->server?->ip))
            ->filter(fn (string $ip): bool => filter_var($ip, FILTER_VALIDATE_IP) !== false)
            ->unique()
            ->sort()
            ->values()
            ->all();
    }

    /**
     * The domains of the cluster resource of the move.
     *
     * @return list<array{scheme: string, host: string, path: string}>
     */
    public static function routes(ClusterMove $move): array
    {
        $workloads = app(AccessResolver::class)->withoutVisibilityScope(fn () => NodeWorkload::query()
            ->where('team_id', $move->team_id)
            ->when(
                $move->node_stack_id !== null,
                fn ($query) => $query->where('node_stack_id', $move->node_stack_id),
                fn ($query) => $query->whereKey($move->node_workload_id),
            )
            ->get());

        return $workloads
            ->flatMap(fn (NodeWorkload $workload): array => $workload->domain_routes ?? [])
            ->map(fn (array $route): array => [
                'scheme' => ($route['scheme'] ?? 'https') === 'http' ? 'http' : 'https',
                'host' => strtolower((string) ($route['host'] ?? '')),
                'path' => rtrim((string) ($route['path'] ?? ''), '/'),
            ])
            ->filter(fn (array $route): bool => BuildNodeClusterIngressRoutes::validHost($route['host'])
                && ($route['path'] === '' || preg_match('#\A(/[A-Za-z0-9._~\-]+)+\z#', $route['path']) === 1))
            ->unique(fn (array $route): string => $route['host'].$route['path'])
            ->sortBy(fn (array $route): string => $route['host'].$route['path'])
            ->values()
            ->all();
    }

    /** Why no forward can run, or null. */
    private static function refusal(NodeCluster $cluster, Server $server): ?string
    {
        return match (true) {
            (int) $server->team_id !== (int) $cluster->team_id => 'the v4 server is not in the team of the cluster.',
            $server->isTransferredAway() => 'the v4 server was transferred to another instance.',
            ! in_array($server->proxyType(), [ProxyTypes::TRAEFIK->value, ProxyTypes::CADDY->value], true) => 'the v4 server has no Coolify proxy.',
            default => null,
        };
    }

    /** @return list<string> */
    private static function ingressAddresses(NodeCluster $cluster): array
    {
        return $cluster->nodes()->where('is_ingress', true)->orderBy('id')->pluck('ip')
            ->map(fn ($ip): string => normalizeIpAddress((string) $ip))
            ->filter(fn (string $ip): bool => filter_var($ip, FILTER_VALIDATE_IP) !== false)
            ->unique()
            ->values()
            ->all();
    }

    private static function file(ClusterMove $move, Server $server): string
    {
        $extension = $server->proxyType() === ProxyTypes::CADDY->value ? 'caddy' : 'yaml';

        return rtrim($server->proxyPath(), '/')."/dynamic/coolify-move-{$move->uuid}.{$extension}";
    }

    /**
     * @param  list<array{scheme: string, host: string, path: string}>  $routes
     * @param  list<string>  $nodes
     */
    public static function traefikConfig(ClusterMove $move, array $routes, array $nodes): string
    {
        $prefix = "coolify-move-{$move->uuid}";
        $redirect = "{$prefix}-redirect-to-https";
        // A Node that is down drops packets: dial it for 3 s only, then send the request once more, to the other Node.
        $retry = "{$prefix}-retry";
        $config = ['http' => ['routers' => [], 'services' => [], 'middlewares' => [], 'serversTransports' => []]];
        foreach ($routes as $index => $route) {
            $name = "{$prefix}-{$index}";
            $rule = "Host(`{$route['host']}`)".($route['path'] !== '' ? " && (Path(`{$route['path']}`) || PathPrefix(`{$route['path']}/`))" : '');
            $https = $route['scheme'] === 'https';
            $config['http']['services'][$name] = ['loadBalancer' => [
                'servers' => array_map(fn (string $ip): array => ['url' => ($https ? 'https://' : 'http://').formatHostForUrl($ip)], $nodes),
                'passHostHeader' => true,
                'passiveHealthCheck' => ['failureWindow' => '60s', 'maxFailedAttempts' => 1],
                'serversTransport' => $name,
            ]];
            $config['http']['serversTransports'][$name] = [
                ...($https ? ['serverName' => $route['host']] : []),
                'forwardingTimeouts' => ['dialTimeout' => '3s'],
            ];
            $config['http']['middlewares'][$retry] = ['retry' => ['attempts' => 2]];
            if ($https) {
                $config['http']['routers'][$name] = ['entryPoints' => ['https'], 'rule' => $rule, 'priority' => self::TRAEFIK_PRIORITY, 'service' => $name, 'middlewares' => [$retry], 'tls' => ['certResolver' => 'letsencrypt']];
                $config['http']['routers']["{$name}-http"] = ['entryPoints' => ['http'], 'rule' => $rule, 'priority' => self::TRAEFIK_PRIORITY, 'service' => $name, 'middlewares' => [$redirect]];
                $config['http']['middlewares'][$redirect] = ['redirectScheme' => ['scheme' => 'https']];
            } else {
                $config['http']['routers']["{$name}-http"] = ['entryPoints' => ['http'], 'rule' => $rule, 'priority' => self::TRAEFIK_PRIORITY, 'service' => $name, 'middlewares' => [$retry]];
            }
        }
        $config['http'] = array_filter($config['http']);

        return "# Coolify: forward of a resource that moved to a cluster. Coolify removes this file.\n".Yaml::dump($config, 10, 2);
    }

    /**
     * Host names and IP addresses are validated, so they need no quoting in the Caddyfile.
     *
     * @param  list<array{scheme: string, host: string, path: string}>  $routes
     * @param  list<string>  $nodes
     */
    public static function caddyConfig(array $routes, array $nodes): string
    {
        $blocks = [];
        foreach (collect($routes)->groupBy(fn (array $route): string => $route['scheme'].'://'.$route['host']) as $address => $hostRoutes) {
            /** @var Collection<int, array{scheme: string, host: string, path: string}> $hostRoutes */
            $https = str_starts_with($address, 'https://');
            $host = $hostRoutes->first()['host'];
            $upstreams = implode(' ', array_map(fn (string $ip): string => ($https ? 'https://' : 'http://').formatHostForUrl($ip), $nodes));
            $proxy = ["\t\treverse_proxy {$upstreams} {", "\t\t\theader_up Host {host}", "\t\t\tlb_try_duration 5s", "\t\t\tfail_duration 10s"];
            if ($https) {
                array_push($proxy, "\t\t\ttransport http {", "\t\t\t\ttls_server_name {$host}", "\t\t\t}");
            }
            $proxy[] = "\t\t}";
            $lines = ["{$address} {"];
            foreach ($hostRoutes->sortByDesc(fn (array $route): int => strlen($route['path']))->values() as $index => $route) {
                if ($route['path'] === '') {
                    $lines[] = "\thandle {";
                } else {
                    array_push($lines, "\t@path{$index} path {$route['path']} {$route['path']}/*", "\thandle @path{$index} {");
                }
                array_push($lines, ...$proxy);
                $lines[] = "\t}";
            }
            $lines[] = '}';
            $blocks[] = implode("\n", $lines);
        }

        return "# Coolify: forward of a resource that moved to a cluster. Coolify removes this file.\n".implode("\n\n", $blocks)."\n";
    }

    private static function write(Server $server, string $file, string $contents): void
    {
        $encoded = base64_encode($contents);
        $escaped = escapeshellarg($file);
        $directory = escapeshellarg(dirname($file));
        instant_remote_process(["mkdir -p {$directory}", "echo '{$encoded}' | base64 -d | tee {$escaped} > /dev/null"], $server);
    }

    /** A stopped Caddy reads the file when it starts. */
    private static function reloadCaddy(Server $server): void
    {
        if (getContainerStatus($server, 'coolify-proxy') !== 'running') {
            return;
        }
        try {
            $server->reloadCaddy();
        } catch (Throwable $exception) {
            throw new RuntimeException('Caddy did not load the forward: '.$exception->getMessage(), previous: $exception);
        }
    }
}
