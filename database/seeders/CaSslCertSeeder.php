<?php

namespace Database\Seeders;

use App\Helpers\SslHelper;
use App\Models\Server;
use Illuminate\Database\Seeder;

class CaSslCertSeeder extends Seeder
{
    public function run()
    {
        // PHP has no queue with SQLite, so it cannot write the file on the server. Go creates the certificate and the file for the first database with SSL.
        if (config('database.default') === 'sqlite') {
            return;
        }

        Server::chunk(200, function ($servers) {
            foreach ($servers as $server) {
                $existingCaCert = $server->sslCertificates()->where('is_ca_certificate', true)->first();

                if (! $existingCaCert) {
                    $caCert = SslHelper::generateSslCertificate(
                        commonName: 'Coolify CA Certificate',
                        serverId: $server->id,
                        isCaCertificate: true,
                        validityDays: 10 * 365
                    );
                } else {
                    $caCert = $existingCaCert;
                }
                $commands = SslHelper::caCertificateFileCommands($caCert->ssl_certificate);

                remote_process($commands, $server);
            }
        });
    }
}
