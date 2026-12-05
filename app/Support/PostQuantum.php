<?php

namespace App\Support;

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

    /** @return array{key_exchange: ?string, certificate: ?string} */
    public static function checkTls(string $domain): array
    {
        $output = Process::timeout(15)->input('')
            ->run(['openssl', 's_client', '-connect', "{$domain}:443", '-servername', $domain])
            ->output();

        preg_match('/^Negotiated TLS1\.3 group: (\S+)|^(?:Peer|Server) Temp Key: (?:ECDH, )?([^,\s]+)/m', $output, $keyExchange);
        preg_match_all('/^\s*a:PKEY: ([^,;]+)(?:, \(?(\w+))?/m', $output, $certificates, PREG_SET_ORDER);

        return [
            'key_exchange' => self::curveName(($keyExchange[1] ?? '') ?: ($keyExchange[2] ?? null)),
            'certificate' => collect($certificates)
                ->map(fn (array $certificate) => match ($certificate[1]) {
                    'EC' => 'ECDSA '.self::curveName($certificate[2] ?? ''),
                    'RSA' => 'RSA '.($certificate[2] ?? ''),
                    default => $certificate[1],
                })
                ->sortBy(fn (string $key) => self::isPostQuantum($key) ? 2 : (self::isInterimCertificate($key) ? 1 : 0))
                ->first(),
        ];
    }

    private static function curveName(?string $name): ?string
    {
        return ['prime256v1' => 'P-256', 'secp384r1' => 'P-384', 'secp521r1' => 'P-521'][$name] ?? $name;
    }
}
