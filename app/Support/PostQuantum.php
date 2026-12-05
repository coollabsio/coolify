<?php

namespace App\Support;

use Illuminate\Process\Pool;
use Illuminate\Support\Facades\Process;

class PostQuantum
{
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
     * @return list<array{from: string, to: string, key_exchange: ?string, certificate: ?string, ca: ?string, old_tls: ?string, rsa_key_exchange: bool, address: ?string, leaf: ?string}>
     */
    public static function checkDomain(string $domain, ?string $proxyAddress): array
    {
        $visitors = self::checkTls($domain, $domain);
        $proxy = blank($proxyAddress) ? $visitors : self::checkTls($domain, $proxyAddress);
        $inFront = match (true) {
            isCloudflareIp((string) $visitors['address']) => 'Cloudflare',
            $visitors['leaf'] !== null && $proxy['leaf'] !== null && $visitors['leaf'] !== $proxy['leaf'] => $visitors['address'],
            default => null,
        };

        return $inFront === null
            ? [['from' => 'Visitors', 'to' => 'Proxy', ...($visitors['leaf'] === null ? $proxy : $visitors)]]
            : [['from' => 'Visitors', 'to' => $inFront, ...$visitors], ['from' => $inFront, 'to' => 'Proxy', ...$proxy]];
    }

    /** @return array{key_exchange: ?string, certificate: ?string, ca: ?string, old_tls: ?string, rsa_key_exchange: bool, address: ?string, leaf: ?string} */
    public static function checkTls(string $domain, string $address): array
    {
        $connect = ['openssl', 's_client', '-connect', (str_contains($address, ':') ? "[{$address}]" : $address).':443', '-servername', $domain];
        $results = Process::concurrently(function (Pool $pool) use ($connect) {
            $pool->as('current')->timeout(10)->input('')->command($connect);
            $pool->as('old')->timeout(10)->input('')->command([...$connect, '-max_protocol', 'TLSv1.1', '-cipher', 'DEFAULT:@SECLEVEL=0']);
            $pool->as('rsa')->timeout(10)->input('')->command([...$connect, '-tls1_2', '-cipher', 'kRSA:@SECLEVEL=0']);
        });
        $output = $results['current']->output();

        preg_match('/^Negotiated TLS1\.3 group: (\S+)|^(?:Peer|Server) Temp Key: (?:ECDH, )?([^,\s]+)/m', $output, $keyExchange);
        preg_match_all('/^\s*a:PKEY: ([^,;]+)(?:, \(?(\w+))?/m', $output, $certificates, PREG_SET_ORDER);
        $keys = array_map(fn (array $certificate) => match ($certificate[1]) {
            'EC' => 'ECDSA '.self::curveName($certificate[2] ?? ''),
            'RSA' => 'RSA '.($certificate[2] ?? ''),
            default => $certificate[1],
        }, $certificates);
        preg_match('/^Protocol: (TLSv1(?:\.1)?)$/m', $results['old']->output(), $oldTls);
        preg_match('/^Connecting to (\S+)/m', $results['current']->errorOutput(), $connected);
        preg_match('/-----BEGIN CERTIFICATE-----.+?-----END CERTIFICATE-----/s', $output, $leaf);

        return [
            'key_exchange' => self::curveName(($keyExchange[1] ?? '') ?: ($keyExchange[2] ?? null)),
            'certificate' => $keys[0] ?? null,
            'ca' => $keys[1] ?? null,
            'old_tls' => isset($oldTls[1]) && self::connected($results['old']->output()) ? ['TLSv1' => 'TLS 1.0', 'TLSv1.1' => 'TLS 1.1'][$oldTls[1]] : null,
            'rsa_key_exchange' => self::connected($results['rsa']->output()),
            'address' => $connected[1] ?? null,
            'leaf' => isset($leaf[0]) ? md5($leaf[0]) : null,
        ];
    }

    private static function connected(string $output): bool
    {
        return preg_match('/^New, \S+, Cipher is (?!\(NONE\))/m', $output) === 1;
    }

    private static function curveName(?string $name): ?string
    {
        return ['prime256v1' => 'P-256', 'secp384r1' => 'P-384', 'secp521r1' => 'P-521'][$name] ?? $name;
    }
}
