<?php

namespace App\Jobs;

use App\Models\Server;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;

/**
 * Closes the Coolify data directory of a server that already exists, so it does not wait for its next validation,
 * deployment, start, or backup. Each of those closes it too, so a server that is unreachable now gets it later.
 */
class CloseServerDataDirectoryJob implements ShouldQueue
{
    use Queueable;

    public int $tries = 1;

    public int $timeout = 60;

    public bool $deleteWhenMissingModels = true;

    /**
     * The upgrade queues this job for every server at once. The maintenance pool bounds how many run together, so
     * they do not take the workers of deployments, crons, or other jobs.
     */
    public function __construct(public Server $server)
    {
        $this->onQueue(maintenance_queue());
    }

    public function handle(): void
    {
        if ($this->server->isTransferredAway() || ! $this->server->isFunctional()) {
            return;
        }
        $commands = closeDataDirectoryCommands($this->server);
        if ($commands !== []) {
            instant_remote_process($commands, $this->server, false);
        }
    }
}
