<?php

namespace App\Support;

use App\Enums\ProxyTypes;
use App\Models\Application;
use App\Models\Server;
use App\Rules\SafeWebhookUrl;
use Illuminate\Contracts\Process\ProcessResult;
use Illuminate\Process\Pool;
use Illuminate\Support\Facades\Process;
use RuntimeException;

class PostQuantum
{
    private const EMPTY_TLS = ['error' => null, 'key_exchange' => null, 'certificate' => null, 'ca' => null, 'old_tls' => null, 'rsa_key_exchange' => false, 'address' => null, 'leaf' => null];

    private const CURVES = ['prime256v1' => 'P-256', 'secp384r1' => 'P-384', 'secp521r1' => 'P-521'];

    public static function isPostQuantum(?string $algorithm): ?bool
    {
        return blank($algorithm) ? null : preg_match('/ml-?kem|ml-?dsa|slh-?dsa|sntrup/i', $algorithm) === 1;
    }

    public static function isInterimCertificate(?string $key): bool
    {
        return preg_match('/P-(384|521)$|^RSA (\d+)$/', (string) $key, $matches) === 1
            && (($matches[2] ?? '') === '' || (int) $matches[2] >= 3072);
    }

    /**
     * The badge of components/post-quantum-algorithm.blade.php: null for an unknown algorithm.
     *
     * @param  'key-exchange'|'certificate'  $type
     * @return array{label: string, type: string}|null
     */
    public static function badge(?string $name, string $type = 'key-exchange'): ?array
    {
        [$label, $color] = match (true) {
            self::isPostQuantum($name) === null => [null, null],
            self::isPostQuantum($name) => ['Post quantum', 'success'],
            $type === 'key-exchange' => ['Classical', 'warning'],
            $type === 'certificate' && self::isInterimCertificate($name) => ['Interim', 'neutral'],
            $type === 'certificate' => ['Classical', 'warning'],
            default => ['Classical', 'neutral'],
        };

        return $label === null ? null : ['label' => $label, 'type' => $color];
    }

    /**
     * The domains of the Post quantum readiness section of an application (at most 10): the checked connections of each
     * HTTPS domain, or null for a domain without HTTPS.
     *
     * @return array<string, list<array<string, mixed>>|null>
     */
    public static function checkApplicationDomains(Application $application): array
    {
        $urls = $application->maintenanceDomains()->pluck('url');
        $domains = $urls->map(fn (string $url) => (string) parse_url($url, PHP_URL_HOST))->filter()->unique()->take(10)->values();
        $httpsDomains = $domains->filter(fn (string $domain) => $urls->contains(fn (string $url) => parse_url($url, PHP_URL_SCHEME) === 'https' && parse_url($url, PHP_URL_HOST) === $domain));
        $checked = self::checkDomains($httpsDomains->values()->all(), $application->destination?->server?->ip);

        return $domains->mapWithKeys(fn (string $domain) => [$domain => $checked[$domain] ?? null])->all();
    }

    /**
     * The proxy row of the Post quantum readiness section: the proxy name and version, or null without a proxy.
     */
    public static function proxyLabel(?Server $server): ?string
    {
        $traefikVersion = ltrim((string) $server?->traefikVersion(), 'v');

        return match ($server?->proxyType()) {
            ProxyTypes::TRAEFIK->value => match ($traefikVersion) {
                '' => 'Traefik',
                'latest' => 'Traefik latest',
                default => "Traefik v{$traefikVersion}",
            },
            ProxyTypes::CADDY->value => $server->configuredCaddyProxyImage() ?? 'Caddy',
            default => null,
        };
    }

    /**
     * @param  list<string>  $domains
     * @return array<string, list<array{from: string, to: string, error: ?string, key_exchange: ?string, certificate: ?string, ca: ?string, old_tls: ?string, rsa_key_exchange: bool, address: ?string, leaf: ?string}>>
     */
    public static function checkDomains(array $domains, ?string $proxyAddress): array
    {
        $proxyAddress = trim((string) $proxyAddress, ' []');
        if ($domains !== [] && $proxyAddress !== '' && isCloud()) {
            $proxyAddress = self::checkedAddress($proxyAddress);
        }

        $connections = [];
        foreach ($domains as $domain) {
            $address = self::checkedAddress($domain);
            if ($address === null) {
                continue;
            }
            $connections["{$domain} visitors"] = [$domain, $address];
            if (filled($proxyAddress)) {
                $connections["{$domain} proxy"] = [$domain, $proxyAddress];
            }
        }
        $results = self::checkTls($connections);

        $checked = [];
        foreach ($domains as $domain) {
            $visitors = $results["{$domain} visitors"] ?? [
                ...self::EMPTY_TLS, 'error' => 'Not checked. Address blocked or unresolved.',
            ];
            $proxy = $results["{$domain} proxy"] ?? $visitors;
            $inFront = match (true) {
                isCloudflareIp((string) $visitors['address']) => 'Cloudflare',
                $visitors['leaf'] !== null && $proxy['leaf'] !== null && $visitors['leaf'] !== $proxy['leaf'] => $visitors['address'],
                default => null,
            };
            $checked[$domain] = $inFront === null
                ? [['from' => 'Visitors', 'to' => 'Proxy', ...($visitors['leaf'] === null ? $proxy : $visitors)]]
                : [['from' => 'Visitors', 'to' => $inFront, ...$visitors], ['from' => $inFront, 'to' => 'Proxy', ...$proxy]];
        }

        return $checked;
    }

    private static function checkedAddress(string $host): ?string
    {
        if (filter_var($host, FILTER_VALIDATE_IP, FILTER_FLAG_IPV6)) {
            $host = "[{$host}]";
        }

        try {
            return SafeWebhookUrl::pinnedAddress("https://{$host}", ['https']);
        } catch (RuntimeException) {
            return null;
        }
    }

    /**
     * @param  array<string, array{0: string, 1: string}>  $connections
     * @return array<string, array{error: ?string, key_exchange: ?string, certificate: ?string, ca: ?string, old_tls: ?string, rsa_key_exchange: bool, address: ?string, leaf: ?string}>
     */
    private static function checkTls(array $connections): array
    {
        $results = Process::concurrently(function (Pool $pool) use ($connections) {
            foreach ($connections as $key => [$domain, $address]) {
                $connect = ['openssl', 's_client', '-connect', (str_contains($address, ':') ? "[{$address}]" : $address).':443', '-servername', $domain];
                $pool->as("{$key} current")->timeout(10)->input('')->command($connect);
                $pool->as("{$key} old")->timeout(10)->input('')->command([...$connect, '-max_protocol', 'TLSv1.1', '-cipher', 'DEFAULT:@SECLEVEL=0']);
                $pool->as("{$key} rsa")->timeout(10)->input('')->command([...$connect, '-tls1_2', '-cipher', 'kRSA:@SECLEVEL=0']);
            }
        });

        return collect($connections)
            ->map(fn (array $connection, string $key) => self::parse($results["{$key} current"], $results["{$key} old"], $results["{$key} rsa"]))
            ->all();
    }

    /** @return array{error: ?string, key_exchange: ?string, certificate: ?string, ca: ?string, old_tls: ?string, rsa_key_exchange: bool, address: ?string, leaf: ?string} */
    private static function parse(ProcessResult $current, ProcessResult $old, ProcessResult $rsa): array
    {
        $output = $current->output();
        preg_match('/^Connecting to (\S+)/m', $current->errorOutput(), $connected);
        $tls = [...self::EMPTY_TLS, 'address' => $connected[1] ?? null];
        if (! str_contains($output, 'CONNECTED(')) {
            return [...$tls, 'error' => 'Could not connect from Coolify'];
        }
        if (! self::connected($output) || str_contains($output, 'CN=TRAEFIK DEFAULT CERT')) {
            return [...$tls, 'error' => 'No certificate for this domain'];
        }

        preg_match('/^Negotiated TLS1\.3 group: (\S+)|^(?:Peer|Server) Temp Key: (?:ECDH, )?([^,\s]+)/m', $output, $keyExchange);
        preg_match_all('/^\s*a:PKEY: ([^,;]+)(?:, \(?(\w+))?/m', $output, $certificates, PREG_SET_ORDER);
        $keys = array_map(fn (array $certificate) => match ($certificate[1]) {
            'EC' => 'ECDSA '.self::curveName($certificate[2] ?? ''),
            'RSA' => 'RSA '.($certificate[2] ?? ''),
            default => $certificate[1],
        }, $certificates);
        preg_match('/^Protocol: (TLSv1(?:\.1)?)$/m', $old->output(), $oldTls);
        preg_match('/-----BEGIN CERTIFICATE-----.+?-----END CERTIFICATE-----/s', $output, $leaf);

        return [
            ...$tls,
            'key_exchange' => self::curveName(($keyExchange[1] ?? '') ?: ($keyExchange[2] ?? null)),
            'certificate' => $keys[0] ?? null,
            'ca' => $keys[1] ?? null,
            'old_tls' => isset($oldTls[1]) && self::connected($old->output()) ? ['TLSv1' => 'TLS 1.0', 'TLSv1.1' => 'TLS 1.1'][$oldTls[1]] : null,
            'rsa_key_exchange' => self::connected($rsa->output()),
            'leaf' => isset($leaf[0]) ? md5($leaf[0]) : null,
        ];
    }

    private static function connected(string $output): bool
    {
        return preg_match('/^New, \S+, Cipher is (?!\(NONE\))/m', $output) === 1;
    }

    private static function curveName(?string $name): ?string
    {
        return self::CURVES[$name] ?? $name;
    }
}
