<?php

namespace App\Actions\Node;

use App\Helpers\SslHelper;
use App\Models\NodeCluster;
use App\Models\NodeWorkload;
use App\Models\SslCertificate;
use Illuminate\Support\Facades\Cache;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;

/**
 * The SSL certificate of a cluster database (decision 0034). The CA of the cluster signs it; Coolify
 * creates the CA when the first database of the cluster gets SSL. The CA key stays encrypted in the
 * Coolify database and never goes to a Node, to Flux, or to the browser. The certificate is EC P-256
 * and valid for 365 days. Its names are the internal DNS name, the SSL host names, and the IP
 * addresses of the Nodes of the database. A new certificate replaces it when a name changes, when
 * another CA signed it, or 30 days before it expires.
 */
class EnsureNodeDatabaseSslCertificate
{
    use AsAction;

    public const RENEW_DAYS_BEFORE_EXPIRY = 30;

    public function handle(NodeWorkload $workload, bool $force = false): ?SslCertificate
    {
        if (! $workload->usesDatabaseSsl()) {
            return null;
        }
        $cluster = $workload->cluster() ?? throw new RuntimeException('The database is not on a cluster, so it cannot have SSL.');
        $ca = self::clusterCa($cluster);
        [$commonName, $names] = self::names($workload);
        $current = $workload->sslCertificate();
        if (! $force && $current !== null && self::isCurrent($current, $ca, $cluster, $commonName, $names)) {
            return $current;
        }

        return SslHelper::generateSslCertificate(
            commonName: $commonName,
            subjectAlternativeNames: $names,
            resourceType: NodeWorkload::class,
            resourceId: $workload->id,
            caCert: $ca->ssl_certificate,
            caKey: $ca->ssl_private_key,
            nodeClusterId: $cluster->id,
        );
    }

    /** The CA of the cluster: EC P-521, valid for 10 years, like the v4 server CA. */
    public static function clusterCa(NodeCluster $cluster, bool $regenerate = false): SslCertificate
    {
        return Cache::lock("node-cluster-ssl-ca:{$cluster->id}", 30)->block(30, function () use ($cluster, $regenerate): SslCertificate {
            $ca = SslCertificate::query()->where('node_cluster_id', $cluster->id)->where('is_ca_certificate', true)->first();
            if ($ca !== null && ! $regenerate) {
                return $ca;
            }

            return SslHelper::generateSslCertificate(
                commonName: 'Coolify CA Certificate',
                validityDays: 10 * 365,
                isCaCertificate: true,
                nodeClusterId: $cluster->id,
            );
        });
    }

    /**
     * The common name (the internal DNS name) and the other names of the certificate.
     *
     * @return array{0: string, 1: list<string>}
     */
    public static function names(NodeWorkload $workload): array
    {
        $label = filled($workload->internal_dns_name) ? (string) $workload->internal_dns_name : $workload->uuid;
        $commonName = $label.'.'.BuildNodeClusterIngressRoutes::NAMESPACE.'.coolify.internal';
        $entry = fn (string $name): string => (filter_var($name, FILTER_VALIDATE_IP) !== false ? 'IP:' : 'DNS:').$name;
        $names = collect([$label, ...$workload->sslHostNames(), ...$workload->nodes()->pluck('ip')->filter()->all()])
            ->map(fn ($name): string => $entry((string) $name))
            ->unique()
            ->values()
            ->all();

        return [$commonName, $names];
    }

    /** @param list<string> $names */
    private static function isCurrent(SslCertificate $certificate, SslCertificate $ca, NodeCluster $cluster, string $commonName, array $names): bool
    {
        $expected = array_values(array_unique(["DNS:{$commonName}", ...$names]));
        $stored = $certificate->subject_alternative_names ?? [];
        sort($expected);
        sort($stored);
        $caKey = openssl_pkey_get_public($ca->ssl_certificate);

        return $certificate->node_cluster_id === $cluster->id
            && $certificate->common_name === $commonName
            && $stored === $expected
            && $certificate->valid_until?->isAfter(now()->addDays(self::RENEW_DAYS_BEFORE_EXPIRY)) === true
            && $caKey !== false
            && openssl_x509_verify($certificate->ssl_certificate, $caKey) === 1;
    }
}
