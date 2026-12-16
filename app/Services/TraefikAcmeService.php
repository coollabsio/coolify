<?php

namespace App\Services;

use App\Helpers\SslHelper;
use RuntimeException;

class TraefikAcmeService
{
    /**
     * @return array<int, array{id: string, resolver: string, main_domain: string, sans: array<int, string>, store: ?string, expires_at: ?string, key_type: ?string}>
     */
    public function certificates(string $contents): array
    {
        $data = $this->decode($contents);
        $certificates = [];

        foreach ($data as $resolver => $resolverData) {
            if (! is_string($resolver) || ! is_array($resolverData)) {
                continue;
            }

            $resolverCertificates = data_get($resolverData, 'Certificates', []);
            if (! is_array($resolverCertificates)) {
                continue;
            }

            foreach ($resolverCertificates as $certificate) {
                if (! is_array($certificate)) {
                    continue;
                }

                $mainDomain = data_get($certificate, 'domain.main');
                if (! is_string($mainDomain) || $mainDomain === '') {
                    continue;
                }

                $certificateSans = data_get($certificate, 'domain.sans', []);
                $sans = array_values(array_filter(
                    is_array($certificateSans) ? $certificateSans : [],
                    fn (mixed $domain): bool => is_string($domain) && $domain !== '',
                ));

                $certificates[] = [
                    'id' => $this->certificateId($resolver, $certificate),
                    'resolver' => $resolver,
                    'main_domain' => $mainDomain,
                    'sans' => $sans,
                    'store' => is_string(data_get($certificate, 'Store')) ? data_get($certificate, 'Store') : null,
                    'expires_at' => $this->expirationDate(data_get($certificate, 'certificate')),
                    'key_type' => $this->keyType(data_get($certificate, 'certificate')),
                ];
            }
        }

        return $certificates;
    }

    /**
     * The certificates of acme.json with their PEM chain and private key, for a copy to a cluster.
     * Entries without a PEM certificate or key are skipped.
     *
     * @return list<array{names: list<string>, certificate_pem: string, private_key_pem: string}>
     */
    public function keyPairs(string $contents): array
    {
        $pairs = [];
        foreach ($this->decode($contents) as $resolverData) {
            $resolverCertificates = is_array($resolverData) ? data_get($resolverData, 'Certificates', []) : [];
            foreach (is_array($resolverCertificates) ? $resolverCertificates : [] as $certificate) {
                $certificatePem = base64_decode((string) data_get($certificate, 'certificate', ''), true);
                $keyPem = base64_decode((string) data_get($certificate, 'key', ''), true);
                if (! is_string($certificatePem) || ! str_contains($certificatePem, '-----BEGIN CERTIFICATE-----')
                    || ! is_string($keyPem) || ! str_contains($keyPem, 'PRIVATE KEY-----')) {
                    continue;
                }
                $names = [data_get($certificate, 'domain.main'), ...(array) data_get($certificate, 'domain.sans', [])];
                $pairs[] = [
                    'names' => array_values(array_filter($names, fn (mixed $name): bool => is_string($name) && $name !== '')),
                    'certificate_pem' => $certificatePem,
                    'private_key_pem' => $keyPem,
                ];
            }
        }

        return $pairs;
    }

    /**
     * Removes the certificates with the given identifiers from every resolver.
     *
     * @param  array<int, string>  $certificateIds
     */
    public function deleteCertificates(string $contents, array $certificateIds): string
    {
        $data = $this->decode($contents);
        $pending = array_fill_keys($certificateIds, true);

        foreach ($data as $resolver => $resolverData) {
            $certificates = is_string($resolver) && is_array($resolverData) ? ($resolverData['Certificates'] ?? null) : null;
            if (! is_array($certificates)) {
                continue;
            }

            $remaining = [];
            foreach ($certificates as $certificate) {
                $id = is_array($certificate) ? $this->certificateId($resolver, $certificate) : null;
                if ($id !== null && isset($pending[$id])) {
                    unset($pending[$id]);

                    continue;
                }

                $remaining[] = $certificate;
            }

            $data[$resolver]['Certificates'] = $remaining;
        }

        if ($certificateIds === [] || $pending !== []) {
            throw new RuntimeException('The selected certificate could not be found.');
        }

        return json_encode($data, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR).PHP_EOL;
    }

    /** @param  array<int, string>  $certificateIds */
    public function restoreCertificates(string $contents, string $backup, array $certificateIds): string
    {
        $data = $this->decode($contents);
        foreach ($this->decode($backup) as $resolver => $resolverData) {
            foreach (data_get($resolverData, 'Certificates', []) as $certificate) {
                if (in_array($this->certificateId($resolver, $certificate), $certificateIds, true)) {
                    $data[$resolver]['Certificates'][] = $certificate;
                }
            }
        }

        return json_encode($data, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR).PHP_EOL;
    }

    /**
     * Every host name in the text, such as the hosts of Traefik rules, labels, and resource URLs.
     *
     * @return array<string, true>
     */
    public function hostnames(string $text): array
    {
        preg_match_all('/(?<![a-z0-9-])(?:\*\.)?(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}(?![a-z0-9-])/', strtolower($text), $matches);

        return array_fill_keys($matches[0], true);
    }

    /**
     * True when a host in use matches the main domain or an alternative name of the certificate.
     *
     * @param  array{main_domain: string, sans: array<int, string>}  $certificate
     * @param  array<string, true>  $hostnames
     */
    public function isInUse(array $certificate, array $hostnames): bool
    {
        foreach ([$certificate['main_domain'], ...$certificate['sans']] as $domain) {
            $domain = strtolower($domain);
            if (isset($hostnames[$domain])) {
                return true;
            }

            // A wildcard certificate covers exactly one label below its domain.
            if (str_starts_with($domain, '*.')) {
                $suffix = substr($domain, 1);
                foreach (array_keys($hostnames) as $hostname) {
                    $label = str_ends_with($hostname, $suffix) ? substr($hostname, 0, -strlen($suffix)) : '';
                    if ($label !== '' && ! str_contains($label, '.')) {
                        return true;
                    }
                }
            }
        }

        return false;
    }

    /** @return array<string, mixed> */
    private function decode(string $contents): array
    {
        try {
            $data = json_decode($contents, true, flags: JSON_THROW_ON_ERROR);
        } catch (\JsonException $exception) {
            throw new RuntimeException('The Traefik ACME file contains invalid JSON.', previous: $exception);
        }

        if (! is_array($data)) {
            throw new RuntimeException('The Traefik ACME file contains invalid JSON.');
        }

        return $data;
    }

    /** @param array<string, mixed> $certificate */
    private function certificateId(string $resolver, array $certificate): string
    {
        return hash('sha256', $resolver."\0".json_encode($certificate, JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR));
    }

    private function expirationDate(mixed $encodedCertificate): ?string
    {
        if (! is_string($encodedCertificate) || $encodedCertificate === '') {
            return null;
        }

        // Traefik stores the PEM certificate chain as base64. OpenSSL reads the first certificate.
        $pem = base64_decode($encodedCertificate, true);
        if ($pem === false || SslHelper::isFilePath($pem)) {
            return null;
        }

        $details = openssl_x509_parse($pem);
        $expiresAt = data_get($details, 'validTo_time_t');

        return is_int($expiresAt) ? gmdate('Y-m-d H:i:s', $expiresAt) : null;
    }

    private function keyType(mixed $encodedCertificate): ?string
    {
        $key = is_string($encodedCertificate) ? openssl_pkey_get_public((string) base64_decode($encodedCertificate)) : false;
        $details = $key ? openssl_pkey_get_details($key) : false;

        return match ($details['type'] ?? null) {
            OPENSSL_KEYTYPE_RSA => "RSA {$details['bits']}",
            OPENSSL_KEYTYPE_EC => 'ECDSA '.(['prime256v1' => 'P-256', 'secp384r1' => 'P-384', 'secp521r1' => 'P-521'][$details['ec']['curve_name']] ?? $details['ec']['curve_name']),
            default => null,
        };
    }
}
