<?php

namespace App\Console\Commands;

use App\Jobs\CloseServerDataDirectoryJob;
use App\Models\Server;
use Illuminate\Console\Command;

/**
 * Queues one job per server, so a slow or unreachable server never blocks the caller. Self-hosted instances run it
 * at each start (app:init); on Cloud, run it by hand after the upgrade.
 */
class CloseServerDataDirectories extends Command
{
    protected $signature = 'servers:close-data-directory';

    protected $description = 'Queue closing /data/coolify to other users on every server with the root SSH user';

    public function handle(): int
    {
        $queued = 0;
        Server::query()->chunkById(100, function ($servers) use (&$queued) {
            $servers
                ->reject(fn (Server $server) => $server->isTransferredAway() || $server->isNonRoot())
                ->each(function (Server $server) use (&$queued) {
                    CloseServerDataDirectoryJob::dispatch($server);
                    $queued++;
                });
        });
        $this->info("Queued closing the data directory on {$queued} servers.");

        return self::SUCCESS;
    }
}
