<?php

namespace App\Actions\Server;

use App\Helpers\SslHelper;
use App\Jobs\RegenerateSslCertJob;
use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Replaces the CA certificate of a server with a custom PEM certificate. Livewire\Server\CaCertificate\Show and
 * its Svelte version (Web\Server\ServerCaCertificateController) use this action. The caller authorizes the user
 * (`manageCaCertificate` on the server) first.
 */
class SaveServerCaCertificate
{
    use AsAction;

    /**
     * @return string the cleaned certificate (re-exported by OpenSSL)
     *
     * @throws \Exception with the message for the user when the certificate is not valid
     */
    public function handle(Server $server, ?string $certificateContent): string
    {
        if (! $certificateContent) {
            throw new \Exception('Certificate content cannot be empty.');
        }
        if (SslHelper::isFilePath($certificateContent)) {
            throw new \Exception('Invalid certificate format.');
        }

        $parsedCert = openssl_x509_read($certificateContent);
        if (! $parsedCert) {
            throw new \Exception('Invalid certificate format.');
        }

        if (! openssl_x509_export($parsedCert, $cleanedCertificate)) {
            throw new \Exception('Failed to process certificate.');
        }

        $caCertificate = $server->sslCertificates()->where('is_ca_certificate', true)->first();
        if ($caCertificate) {
            if (! openssl_x509_check_private_key($cleanedCertificate, $caCertificate->ssl_private_key)) {
                throw new \Exception('This certificate does not match the CA private key of this server. Coolify signs database certificates with that key, so clients would fail with a certificate signature error.');
            }

            $caCertificate->ssl_certificate = $cleanedCertificate;
            $caCertificate->save();
            auditLog('ui.server.ca_certificate.updated', self::auditContext($server));

            remote_process(SslHelper::caCertificateFileCommands($caCertificate->ssl_certificate), $server);

            dispatch(new RegenerateSslCertJob(
                server_id: $server->id,
                force_regeneration: true
            ));
        }

        return $cleanedCertificate;
    }

    /**
     * Identifies the server only. Certificate and key contents must never reach the audit log.
     *
     * @return array<string, mixed>
     */
    public static function auditContext(Server $server): array
    {
        return [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
        ];
    }
}
