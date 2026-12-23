<?php

namespace App\Actions\Database;

use App\Helpers\SslHelper;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Regenerates the SSL certificate of a standalone database with the CA certificate of its server (the connection
 * part of the General page: Livewire HasDatabaseStatusInfo::regenerateSslCertificate() and the Svelte section).
 * The database uses the new certificate after a restart.
 */
class RegenerateDatabaseSslCertificate
{
    use AsAction;

    /**
     * @return string|null The error message for the user, or null on success.
     */
    public function handle(Model $database): ?string
    {
        $existingCert = $database->sslCertificates()->first();

        if (! $existingCert) {
            return 'No existing SSL certificate found for this database.';
        }

        $server = $database->destination->server;
        $caCert = $server->sslCertificates()->where('is_ca_certificate', true)->first();

        if (! $caCert) {
            $server->generateCaCertificate();
            $caCert = $server->sslCertificates()->where('is_ca_certificate', true)->first();
        }

        if (! $caCert) {
            return 'No CA certificate found for this database. Please generate a CA certificate for this server in the server/advanced page.';
        }

        SslHelper::generateSslCertificate(
            commonName: $existingCert->common_name,
            subjectAlternativeNames: $existingCert->subject_alternative_names ?? [],
            resourceType: $existingCert->resource_type,
            resourceId: $existingCert->resource_id,
            serverId: $existingCert->server_id,
            caCert: $caCert->ssl_certificate,
            caKey: $caCert->ssl_private_key,
            configurationDir: $existingCert->configuration_dir,
            mountPath: $existingCert->mount_path,
            isPemKeyFileRequired: $existingCert->requiresPemKeyFile(),
        );

        auditLog('ui.database.ssl_certificate_regenerated', [
            'team_id' => $server->team_id,
            'database_uuid' => $database->uuid,
            'database_name' => $database->name,
            'database_type' => $database->type(),
            'server_uuid' => $server->uuid,
        ]);

        return null;
    }
}
