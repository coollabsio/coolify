<?php

namespace App\Actions\Server;

use App\Jobs\DockerCleanupJob;
use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Run cleanup" of the Docker Cleanup page of a server (Livewire\Server\DockerCleanup::manualCleanup() and
 * Web\Server\ServerDockerCleanupController::run()). The caller authorizes `update` on the server.
 */
class StartDockerCleanup
{
    use AsAction;

    public const STARTED_MESSAGE = 'Manual cleanup job started. Depending on the amount of data, this might take a while.';

    public function handle(Server $server, bool $deleteUnusedVolumes, bool $deleteUnusedNetworks): void
    {
        DockerCleanupJob::dispatch($server, true, $deleteUnusedVolumes, $deleteUnusedNetworks);
        auditLog('ui.server.docker_cleanup_started', [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
            'delete_unused_volumes' => $deleteUnusedVolumes,
            'delete_unused_networks' => $deleteUnusedNetworks,
        ]);
    }
}
