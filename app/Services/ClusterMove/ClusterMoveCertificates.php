<?php

namespace App\Services\ClusterMove;

use App\Actions\Node\BuildNodeClusterIngressRoutes;
use App\Actions\Node\SendFluxCommand;
use App\Actions\Proxy\GetTraefikCertificates;
use App\Enums\ProxyTypes;
use App\Models\ClusterMove;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\NodeWorkload;
use App\Models\Server;
use App\Services\Access\AccessResolver;
use App\Services\TraefikAcmeService;
use Illuminate\Support\Str;
use Throwable;

/**
 * Copies the certificates of a moved resource from the v4 proxy to the cluster (decision 0041), so
 * the cluster serves HTTPS before DNS changes. Traefik keeps them in acme.json, Caddy in
 * `<proxy>/data/caddy/certificates/<issuer>/<host>/`. The issuer Node of the cluster verifies each
 * certificate (`ingress.certificate.import.v1`) and renews it once the domain resolves to an
 * ingress Node.
 */
class ClusterMoveCertificates
{
    /** The issuer folders of Caddy: Let's Encrypt, and ZeroSSL, its fallback. */
    public const CADDY_ISSUERS = ['acme-v02.api.letsencrypt.org-directory', 'acme.zerossl.com-v2-dv90'];

    /** CertMagic renews a 90-day certificate about 30 days before it expires. */
    public const RENEWAL_DAYS = 30;

    /** Copies the certificate of each HTTPS domain of the cluster resource and logs each result on the move. */
    public static function copy(ClusterMove $move, Server $server): void
    {
        $cluster = $move->cluster;
        $hosts = self::hosts($move);
        if ($cluster === null || $hosts === []) {
            return;
        }
        $reason = self::refusal($cluster, $server);
        if ($reason !== null) {
            $move->addLog("No certificates copied from the v4 proxy: {$reason} The cluster orders them when DNS points to an ingress server.");

            return;
        }
        $issuer = $cluster->nodes()->whereKey($cluster->ingress_tls_issuer_node_id)->first();
        if (! $issuer instanceof Node || $issuer->supportsCapability(NodeCluster::INGRESS_CERTIFICATE_IMPORT_CAPABILITY) !== true) {
            $move->addLog('No certificates copied from the v4 proxy: the certificate issuer of the cluster does not support it. Update Sentinel.');

            return;
        }
        $candidates = $server->proxyType() === ProxyTypes::CADDY->value
            ? self::caddyKeyPairs($server, $hosts)
            : app(TraefikAcmeService::class)->keyPairs(app(GetTraefikCertificates::class)->contents($server) ?? '{}');
        foreach ($hosts as $host) {
            $pair = self::best($candidates, $host);
            if ($pair === null) {
                $move->addLog("The v4 proxy has no valid certificate of {$host}. The cluster orders one when DNS points to an ingress server.");

                continue;
            }
            try {
                $result = SendFluxCommand::run('ingress.certificate.import', [
                    'server_id' => $issuer->uuid,
                    'command_id' => (string) Str::uuid(),
                    'host' => $host,
                    'certificate_pem' => $pair['certificate_pem'],
                    'private_key_pem' => $pair['private_key_pem'],
                ], timeout: 60);
            } catch (Throwable $exception) {
                $move->addLog("The certificate of {$host} could not be copied: ".$exception->getMessage());

                continue;
            }
            $expiresAt = now()->setTimestamp((int) data_get($result, 'not_after_unix'));
            if ($move->certificates_expire_at === null || $expiresAt->lt($move->certificates_expire_at)) {
                $move->update(['certificates_expire_at' => $expiresAt]);
            }
            $move->addLog((data_get($result, 'imported') === true
                ? "Copied the certificate of {$host} from the v4 proxy."
                : "The cluster already has a certificate of {$host} that expires later.")
                ." It expires on {$expiresAt->toDateString()}. Point the DNS record of {$host} to the cluster before {$expiresAt->copy()->subDays(self::RENEWAL_DAYS)->toDateString()}, so the cluster can renew it.");
        }
    }

    /** Why no copy can run, or null. */
    private static function refusal(NodeCluster $cluster, Server $server): ?string
    {
        return match (true) {
            (int) $server->team_id !== (int) $cluster->team_id => 'the v4 server is not in the team of the cluster.',
            ! $cluster->supportsIngressTls() => 'HTTPS is off in the cluster.',
            $server->isTransferredAway() => 'the v4 server was transferred to another instance.',
            ! in_array($server->proxyType(), [ProxyTypes::TRAEFIK->value, ProxyTypes::CADDY->value], true) => 'the v4 server has no Coolify proxy.',
            default => null,
        };
    }

    /**
     * The HTTPS hosts of the cluster resource of the move.
     *
     * @return list<string>
     */
    private static function hosts(ClusterMove $move): array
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
            ->filter(fn (array $route): bool => ($route['scheme'] ?? 'https') !== 'http')
            ->map(fn (array $route): string => (string) ($route['host'] ?? ''))
            ->filter(fn (string $host): bool => BuildNodeClusterIngressRoutes::validHost($host))
            ->unique()
            ->sort()
            ->values()
            ->all();
    }

    /**
     * The certificate that covers the host and expires last, when it is valid for at least a day.
     *
     * @param  list<array{names: list<string>, certificate_pem: string, private_key_pem: string}>  $candidates
     * @return array{names: list<string>, certificate_pem: string, private_key_pem: string}|null
     */
    private static function best(array $candidates, string $host): ?array
    {
        $wildcard = '*.'.Str::after($host, '.');

        return collect($candidates)
            ->filter(fn (array $pair): bool => in_array($host, $pair['names'], true) || in_array($wildcard, $pair['names'], true))
            ->map(fn (array $pair): array => [...$pair, 'expires' => (int) data_get(openssl_x509_parse($pair['certificate_pem']) ?: [], 'validTo_time_t', 0)])
            ->filter(fn (array $pair): bool => $pair['expires'] > now()->addDay()->timestamp)
            ->sortByDesc('expires')
            ->map(fn (array $pair): array => collect($pair)->except('expires')->all())
            ->first();
    }

    /**
     * The certificates of the hosts and of their wildcard parents from the Caddy data directory.
     *
     * @param  list<string>  $hosts
     * @return list<array{names: list<string>, certificate_pem: string, private_key_pem: string}>
     */
    private static function caddyKeyPairs(Server $server, array $hosts): array
    {
        $base = rtrim($server->proxyPath(), '/').'/data/caddy/certificates';
        $lines = [];
        foreach ($hosts as $host) {
            // The host is a validated hostname, so the folder names need no quoting beyond the base.
            foreach ([$host => $host, 'wildcard_.'.Str::after($host, '.') => '*.'.Str::after($host, '.')] as $folder => $name) {
                foreach (self::CADDY_ISSUERS as $issuer) {
                    $file = escapeshellarg("{$base}/{$issuer}/{$folder}/{$folder}");
                    $lines[] = "if [ -f {$file}.crt ] && [ -f {$file}.key ]; then echo '### {$name}'; cat {$file}.crt {$file}.key; fi";
                }
            }
        }
        $output = (string) instant_remote_process(['sh -c '.escapeshellarg(implode('; ', $lines).'; true')], $server, false);
        $pairs = [];
        foreach (preg_split('/^### /m', $output) as $section) {
            $name = trim(Str::before($section, "\n"));
            preg_match_all('/-----BEGIN CERTIFICATE-----.+?-----END CERTIFICATE-----/s', $section, $certificates);
            preg_match('/-----BEGIN ([A-Z ]*PRIVATE KEY)-----.+?-----END \1-----/s', $section, $key);
            if ($name !== '' && $certificates[0] !== [] && isset($key[0])) {
                $pairs[] = ['names' => [$name], 'certificate_pem' => implode("\n", $certificates[0])."\n", 'private_key_pem' => $key[0]."\n"];
            }
        }

        return $pairs;
    }
}
