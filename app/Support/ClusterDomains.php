<?php

namespace App\Support;

use App\Actions\Node\SyncNodeStackCompose;
use App\Actions\Node\UpdateNodeWorkloadDomains;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\NodeWorkload;
use App\Models\User;
use Illuminate\Support\Carbon;
use Illuminate\Validation\ValidationException;

/**
 * The domains and redirects of the Domains page of a cluster application, for both UIs: Livewire
 * Project\ClusterApplication\Show and Sections\ClusterDomainsSection (Svelte). ClusterDomainDns has the DNS records of the
 * page, ClusterProxyOptions the ingress options. The caller authorizes `update` for each change.
 */
final class ClusterDomains
{
    public const ADDED = 'Domain added. Ingress servers apply it without a redeploy.';

    public const SAVED = 'Domain saved. Ingress servers apply it without a redeploy.';

    public const REMOVED = 'Domain removed.';

    public const REDIRECT_SAVED = 'Redirect saved. Ingress servers apply it without a redeploy.';

    public const NO_INGRESS = 'Turn on ingress for a server of the cluster to generate a domain.';

    /** @return array{ingressAddresses: list<string>, ingressCluster: ?NodeCluster, ingressTls: bool, ingressRoutesV2: bool, domainCertificates: array<string, array<string, mixed>>, suggestedDomain: ?string} */
    public static function ingress(NodeWorkload $workload): array
    {
        $cluster = self::cluster($workload);

        return [
            'ingressAddresses' => $cluster === null ? [] : Node::query()
                ->where('team_id', $workload->team_id)
                ->where('node_cluster_id', $cluster->id)
                ->where('is_ingress', true)
                ->orderBy('name')
                ->pluck('ip')
                ->filter()
                ->values()
                ->all(),
            'ingressCluster' => $cluster,
            'ingressTls' => (bool) $cluster?->supportsIngressTls(),
            'ingressRoutesV2' => $cluster === null || $cluster->supportsIngressRoutesV2(),
            'domainCertificates' => $workload->domainCertificates(),
            'suggestedDomain' => self::generated($workload)['host'] ?? null,
        ];
    }

    /**
     * A generated domain for this application, like the generated domains of v4 (NodeCluster::generatedDomainBase()).
     *
     * @return ?array{scheme: string, host: string} Null when no server of the cluster is an ingress server.
     */
    public static function generated(NodeWorkload $workload): ?array
    {
        $cluster = self::cluster($workload);
        $base = $cluster?->generatedDomainBase();

        return $base === null ? null : ['scheme' => $cluster->generatedDomainScheme(), 'host' => $workload->uuid.'.'.$base];
    }

    /**
     * Whether an ingress still gets the certificate of an HTTPS domain, so the page polls. A failed certificate does not
     * poll: its next attempt can be hours away.
     *
     * @param  array<string, array<string, mixed>>  $certificates  By host.
     */
    public static function certificatePending(NodeWorkload $workload, bool $ingressTls, array $certificates): bool
    {
        return $ingressTls && collect($workload->domain_routes ?? [])->contains(fn (array $route): bool => ($route['scheme'] ?? 'https') === 'https'
            && ! in_array(data_get($certificates[$route['host']] ?? null, 'status'), ['failed', 'dns_mismatch'], true)
            && ! NodeWorkload::servesHttps($certificates[$route['host']] ?? null));
    }

    /**
     * The HTTPS state of a domain (components/cluster-applications/https-badge.blade.php).
     *
     * @param  ?array<string, mixed>  $certificate
     * @return array{type: 'active'|'dns'|'failed'|'pending', label: string, tooltip: string}
     */
    public static function httpsBadge(?array $certificate): array
    {
        $nextAttempt = (int) ($certificate['next_attempt_at'] ?? 0);
        $retry = $nextAttempt > now()->timestamp
            ? ' Coolify tries again '.Carbon::createFromTimestamp($nextAttempt)->diffForHumans().'.'
            : '';
        $error = (string) ($certificate['error'] ?? '');
        [$type, $label, $tooltip] = match (true) {
            NodeWorkload::servesHttps($certificate) => [
                'active', 'HTTPS', 'Let\'s Encrypt certificate valid until '.Carbon::createFromTimestamp((int) $certificate['not_after'])->toDayDateTimeString().'.',
            ],
            ($certificate['status'] ?? null) === 'dns_mismatch' => ['dns', 'DNS', $error.' Point the A record to an ingress server to get a certificate.'.$retry],
            ($certificate['status'] ?? null) === 'failed' => ['failed', 'HTTPS failed', $error.$retry],
            default => ['pending', 'HTTPS pending', 'The ingress gets a certificate within a few minutes. Until then, the domain is served over HTTP.'],
        };

        return ['type' => $type, 'label' => $label, 'tooltip' => trim($tooltip)];
    }

    /**
     * @param  array{scheme?: string, host?: string, port?: string, path?: string}  $parts
     *
     * @throws ValidationException
     */
    public static function add(NodeWorkload $workload, array $parts, User $user): NodeWorkload
    {
        return self::save($workload, [...($workload->domain_routes ?? []), self::routeFromParts($parts, false)], $user);
    }

    /**
     * Replaces the domain with this host and path. The www redirect applies to every domain of the application.
     *
     * @param  array{scheme?: string, host?: string, port?: string, path?: string}  $parts
     *
     * @throws ValidationException
     */
    public static function update(NodeWorkload $workload, ?string $host, ?string $path, array $parts, bool $noindex, string $wwwRedirect, User $user): NodeWorkload
    {
        $routes = array_map(
            fn (array $route): array => $route['host'] === $host && $route['path'] === $path ? self::routeFromParts($parts, $noindex) : $route,
            $workload->domain_routes ?? [],
        );

        return self::save($workload, $routes, $user, ['www_redirect' => $wwwRedirect]);
    }

    /** @throws ValidationException */
    public static function remove(NodeWorkload $workload, string $host, string $path, User $user): NodeWorkload
    {
        $routes = collect($workload->domain_routes ?? [])
            ->reject(fn (array $route): bool => $route['host'] === $host && $route['path'] === $path)
            ->values()
            ->all();

        return self::save($workload, $routes, $user);
    }

    /**
     * @param  array{force_https?: bool, permanent_redirect?: bool}  $redirects  Changed settings only.
     *
     * @throws ValidationException
     */
    public static function saveRedirects(NodeWorkload $workload, array $redirects, User $user): NodeWorkload
    {
        return self::save($workload, $workload->domain_routes ?? [], $user, $redirects);
    }

    /**
     * Saves the full domain list and the changed redirect settings, and the Compose file of the stack.
     *
     * @param  list<array<string, mixed>>  $routes
     * @param  array{www_redirect?: string, force_https?: bool, permanent_redirect?: bool}  $redirects
     *
     * @throws ValidationException
     */
    private static function save(NodeWorkload $workload, array $routes, User $user, array $redirects = []): NodeWorkload
    {
        $previousRoutes = $workload->domain_routes ?? [];
        $workload = UpdateNodeWorkloadDomains::run($workload, $routes, $user, $redirects);
        SyncNodeStackCompose::make()->domainsChanged($workload, $previousRoutes, $user);

        return $workload;
    }

    /**
     * A full URL pasted into the domain field fills the other fields, like in v4.
     *
     * @param  array{scheme?: string, host?: string, port?: string, path?: string}  $parts
     * @return array{scheme: string, host: string, port: string, path: string, noindex: bool}
     */
    private static function routeFromParts(array $parts, bool $noindex): array
    {
        $host = trim((string) ($parts['host'] ?? ''));
        if (str_contains($host, '://')) {
            $url = DomainUrlParts::split($host);
            $parts = [
                'scheme' => $url['scheme'],
                'host' => $url['host'],
                'port' => $url['port'] !== '' ? $url['port'] : ($parts['port'] ?? ''),
                'path' => $url['path'] !== '' ? $url['path'] : ($parts['path'] ?? ''),
            ];
        }

        return [
            'scheme' => (string) ($parts['scheme'] ?? 'https'),
            'host' => (string) ($parts['host'] ?? ''),
            'port' => (string) ($parts['port'] ?? ''),
            'path' => (string) ($parts['path'] ?? ''),
            'noindex' => $noindex,
        ];
    }

    /** The cluster of the first server of the application, or null when no server runs it. */
    private static function cluster(NodeWorkload $workload): ?NodeCluster
    {
        $workload->loadMissing('nodes.cluster');

        return $workload->nodes->first()?->cluster;
    }
}
