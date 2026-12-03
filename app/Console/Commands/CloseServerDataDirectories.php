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
    protected $signature = 'servers:close-data-directory {--dry-run : List the servers without queuing jobs}';

    protected $description = 'Queue closing /data/coolify to other users on every server with the root SSH user';

    public function handle(): int
    {
        $dryRun = (bool) $this->option('dry-run');
        $count = 0;
        Server::query()->chunkById(100, function ($servers) use (&$count, $dryRun) {
            $servers
                ->reject(fn (Server $server) => $server->isTransferredAway() || $server->isNonRoot())
                ->each(function (Server $server) use (&$count, $dryRun) {
                    if ($dryRun) {
                        $this->line("{$server->uuid} {$server->name} ({$server->ip})");
                    } else {
                        CloseServerDataDirectoryJob::dispatch($server);
                    }
                    $count++;
                });
        });
        $this->info($dryRun
            ? "Dry run: would queue closing the data directory on {$count} servers."
            : "Queued closing the data directory on {$count} servers.");

        return self::SUCCESS;
    }
}
