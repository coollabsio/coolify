<?php

namespace App\Helpers;

use App\Models\Server;
use App\Models\SslCertificate;
use Carbon\CarbonImmutable;

class SslHelper
{
    private const DEFAULT_ORGANIZATION_NAME = 'Coolify';

    private const DEFAULT_COUNTRY_NAME = 'XX';

    private const DEFAULT_STATE_NAME = 'Default';

    /**
     * Certificate names are limited to plain host names and IP addresses. 64 is the X.509 limit of a common name.
     */
    private const COMMON_NAME_PATTERN = '/\A[A-Za-z0-9*_][A-Za-z0-9 ._*-]{0,63}\z/';

    private const DNS_NAME_PATTERN = '/\A[A-Za-z0-9*_][A-Za-z0-9._*-]{0,252}\z/';

    public static function isValidCommonName(mixed $commonName): bool
    {
        return is_string($commonName) && preg_match(self::COMMON_NAME_PATTERN, $commonName) === 1;
    }

    /**
     * A subject alternative name in the `DNS:<name>` or `IP:<address>` form.
     */
    public static function isValidSubjectAlternativeName(mixed $name): bool
    {
        if (! is_string($name) || ! str_contains($name, ':')) {
            return false;
        }

        [$type, $value] = explode(':', $name, 2);

        return match ($type) {
            'DNS' => preg_match(self::DNS_NAME_PATTERN, $value) === 1,
            'IP' => filter_var($value, FILTER_VALIDATE_IP) !== false,
            default => false,
        };
    }

    /**
     * PHP's OpenSSL functions open a certificate or key that starts with "file://" as a path on the
     * disk of Coolify instead of parsing it. Refuse such a value from a user, a server, or a bundle.
     */
    public static function isFilePath(mixed $pem): bool
    {
        return is_string($pem) && str_starts_with($pem, 'file://');
    }

    public static function generateSslCertificate(
        string $commonName,
        array $subjectAlternativeNames = [],
        ?string $resourceType = null,
        ?int $resourceId = null,
        ?int $serverId = null,
        int $validityDays = 365,
        ?string $caCert = null,
        ?string $caKey = null,
        bool $isCaCertificate = false,
        ?string $configurationDir = null,
        ?string $mountPath = null,
        bool $isPemKeyFileRequired = false,
        ?int $nodeClusterId = null,
    ): SslCertificate {
        $organizationName = self::DEFAULT_ORGANIZATION_NAME;
        $countryName = self::DEFAULT_COUNTRY_NAME;
        $stateName = self::DEFAULT_STATE_NAME;
        $tempConfig = null;

        if (self::isFilePath($caCert) || self::isFilePath($caKey)) {
            throw new \RuntimeException('SSL Certificate generation failed: The CA certificate and the CA key must be PEM text, not a file path.');
        }

        try {
            if (! self::isValidCommonName($commonName)) {
                throw new \InvalidArgumentException('Invalid certificate common name.');
            }

            $privateKey = openssl_pkey_new([
                'private_key_type' => OPENSSL_KEYTYPE_EC,
                // Electron clients such as MongoDB Compass (BoringSSL) cannot use a P-521 server key.
                'curve_name' => $isCaCertificate ? 'secp521r1' : 'prime256v1',
            ]);

            if ($privateKey === false) {
                throw new \RuntimeException('Failed to generate private key: '.openssl_error_string());
            }

            if (! openssl_pkey_export($privateKey, $privateKeyStr)) {
                throw new \RuntimeException('Failed to export private key: '.openssl_error_string());
            }

            if (! is_null($serverId) && ! $isCaCertificate) {
                $server = Server::find($serverId);
                if ($server) {
                    $ip = $server->getIp;
                    if ($ip) {
                        $type = filter_var($ip, FILTER_VALIDATE_IP, FILTER_FLAG_IPV4 | FILTER_FLAG_IPV6)
                            ? 'IP'
                            : 'DNS';
                        $subjectAlternativeNames = array_unique(
                            array_merge($subjectAlternativeNames, ["$type:$ip"])
                        );
                    }
                }
            }

            $basicConstraints = $isCaCertificate ? 'critical, CA:TRUE, pathlen:0' : 'critical, CA:FALSE';
            $keyUsage = $isCaCertificate ? 'critical, keyCertSign, cRLSign' : 'critical, digitalSignature, keyAgreement';

            $subjectAltNameSection = '';
            $extendedKeyUsageSection = '';

            if (! $isCaCertificate) {
                $extendedKeyUsageSection = "\nextendedKeyUsage = serverAuth, clientAuth";

                $subjectAlternativeNames = array_values(
                    array_unique(
                        array_merge(["DNS:$commonName"], $subjectAlternativeNames)
                    )
                );

                foreach ($subjectAlternativeNames as $name) {
                    if (! self::isValidSubjectAlternativeName($name)) {
                        throw new \InvalidArgumentException('Invalid subject alternative name.');
                    }
                }

                $formattedSubjectAltNames = array_map(
                    function ($index, $san) {
                        [$type, $value] = explode(':', $san, 2);

                        return "{$type}.".($index + 1)." = $value";
                    },
                    array_keys($subjectAlternativeNames),
                    $subjectAlternativeNames
                );

                $subjectAltNameSection = "subjectAltName = @subject_alt_names\n\n[ subject_alt_names ]\n"
                    .implode("\n", $formattedSubjectAltNames);
            }

            $config = <<<CONF
                [ req ]
                prompt = no
                distinguished_name = distinguished_name
                req_extensions = req_ext

                [ distinguished_name ]
                CN = $commonName
                
                [ req_ext ]
                basicConstraints = $basicConstraints
                keyUsage = $keyUsage
                {$extendedKeyUsageSection}

                [ v3_req ]
                basicConstraints = $basicConstraints
                keyUsage = $keyUsage
                {$extendedKeyUsageSection}
                subjectKeyIdentifier = hash
                {$subjectAltNameSection}
            CONF;

            $tempConfig = tmpfile();
            fwrite($tempConfig, $config);
            $tempConfigPath = stream_get_meta_data($tempConfig)['uri'];

            $csr = openssl_csr_new([
                'commonName' => $commonName,
                'organizationName' => $organizationName,
                'countryName' => $countryName,
                'stateOrProvinceName' => $stateName,
            ], $privateKey, [
                'digest_alg' => 'sha512',
                'config' => $tempConfigPath,
                'req_extensions' => 'req_ext',
            ]);

            if ($csr === false) {
                throw new \RuntimeException('Failed to generate CSR: '.openssl_error_string());
            }

            $certificate = openssl_csr_sign(
                $csr,
                $caCert ?? null,
                $caKey ?? $privateKey,
                $validityDays,
                [
                    'digest_alg' => 'sha512',
                    'config' => $tempConfigPath,
                    'x509_extensions' => 'v3_req',
                ],
                random_int(1, PHP_INT_MAX)
            );

            if ($certificate === false) {
                throw new \RuntimeException('Failed to sign certificate: '.openssl_error_string());
            }

            if (! openssl_x509_export($certificate, $certificateStr)) {
                throw new \RuntimeException('Failed to export certificate: '.openssl_error_string());
            }

            SslCertificate::query()
                ->where('resource_type', $resourceType)
                ->where('resource_id', $resourceId)
                ->where('server_id', $serverId)
                ->where('node_cluster_id', $nodeClusterId)
                ->delete();

            $sslCertificate = SslCertificate::create([
                'ssl_certificate' => $certificateStr,
                'ssl_private_key' => $privateKeyStr,
                'resource_type' => $resourceType,
                'resource_id' => $resourceId,
                'server_id' => $serverId,
                'node_cluster_id' => $nodeClusterId,
                'configuration_dir' => $configurationDir,
                'mount_path' => $mountPath,
                'valid_until' => CarbonImmutable::now()->addDays($validityDays),
                'is_ca_certificate' => $isCaCertificate,
                'common_name' => $commonName,
                'subject_alternative_names' => $subjectAlternativeNames,
            ]);

            if ($configurationDir && $mountPath && $resourceType && $resourceId) {
                $model = app($resourceType)->find($resourceId);

                $model->fileStorages()
                    ->where('resource_type', $model->getMorphClass())
                    ->where('resource_id', $model->id)
                    ->get()
                    ->filter(function ($storage) use ($mountPath) {
                        return in_array($storage->mount_path, [
                            $mountPath.'/server.crt',
                            $mountPath.'/server.key',
                            $mountPath.'/server.pem',
                        ]);
                    })
                    ->each(function ($storage) {
                        $storage->delete();
                    });

                if ($isPemKeyFileRequired) {
                    $fileStorage = $model->fileStorages()->make([
                        'fs_path' => $configurationDir.'/ssl/server.pem',
                        'mount_path' => $mountPath.'/server.pem',
                        'content' => $certificateStr."\n".$privateKeyStr,
                        'is_directory' => false,
                        'resource_type' => $resourceType,
                        'resource_id' => $resourceId,
                    ]);
                    $fileStorage->chmod = '600';
                    $fileStorage->save();
                } else {
                    $fileStorage = $model->fileStorages()->make([
                        'fs_path' => $configurationDir.'/ssl/server.crt',
                        'mount_path' => $mountPath.'/server.crt',
                        'content' => $certificateStr,
                        'is_directory' => false,
                        'resource_type' => $resourceType,
                        'resource_id' => $resourceId,
                    ]);
                    $fileStorage->chmod = '644';
                    $fileStorage->save();

                    $fileStorage = $model->fileStorages()->make([
                        'fs_path' => $configurationDir.'/ssl/server.key',
                        'mount_path' => $mountPath.'/server.key',
                        'content' => $privateKeyStr,
                        'is_directory' => false,
                        'resource_type' => $resourceType,
                        'resource_id' => $resourceId,
                    ]);
                    $fileStorage->chmod = '600';
                    $fileStorage->save();
                }
            }

            return $sslCertificate;
        } catch (\Throwable $e) {
            throw new \RuntimeException('SSL Certificate generation failed: '.$e->getMessage(), 0, $e);
        } finally {
            if (is_resource($tempConfig)) {
                fclose($tempConfig);
            }
        }
    }

    /**
     * Commands that write the CA certificate to the shared CA file on the server.
     *
     * The file is rewritten in place: containers bind-mount it, and a deleted or replaced file
     * leaves them with the old inode, which they cannot read (#6081). Only a directory that
     * Docker created at this path for a missing mount source is removed.
     *
     * @return array<int, string>
     */
    public static function caCertificateFileCommands(string $certificate): array
    {
        $caCertDirectory = config('constants.coolify.base_config_path').'/ssl';
        $caCertFile = "$caCertDirectory/coolify-ca.crt";
        $base64Cert = base64_encode($certificate);

        return [
            "mkdir -p $caCertDirectory",
            "chown 9999:root $caCertDirectory",
            "chmod 700 $caCertDirectory",
            "find $caCertDirectory -mindepth 1 -maxdepth 1 -name coolify-ca.crt -type d -exec rm -rf {} +",
            "echo '{$base64Cert}' | base64 -d | tee $caCertFile > /dev/null",
            "chmod 644 $caCertFile",
        ];
    }
}
