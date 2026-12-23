<?php

namespace App\Actions\Server;

use App\Helpers\SslHelper;
use App\Jobs\RegenerateSslCertJob;
use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Generates a new CA certificate for a server, writes it to the server, and regenerates the database
 * certificates. Livewire\Server\CaCertificate\Show and its Svelte version
 * (Web\Server\ServerCaCertificateController) use this action. The caller authorizes the user
 * (`manageCaCertificate` on the server) first.
 */
class RegenerateServerCaCertificate
{
    use AsAction;

    public function handle(Server $server): void
    {
        SslHelper::generateSslCertificate(
            commonName: 'Coolify CA Certificate',
            serverId: $server->id,
            isCaCertificate: true,
            validityDays: 10 * 365
        );
        auditLog('ui.server.ca_certificate.regenerated', SaveServerCaCertificate::auditContext($server));

        $caCertificate = $server->sslCertificates()->where('is_ca_certificate', true)->first();
        if (! $caCertificate) {
            throw new \RuntimeException('The CA certificate could not be generated.');
        }

        remote_process(SslHelper::caCertificateFileCommands($caCertificate->ssl_certificate), $server);

        dispatch(new RegenerateSslCertJob(
            server_id: $server->id,
            force_regeneration: true
        ));
    }
}
