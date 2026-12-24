<?php

namespace App\Console\Commands;

use App\Services\HorizonNodeDrainer;
use Illuminate\Console\Command;

class DrainHorizonNode extends Command
{
    protected $signature = 'horizon:drain
        {--dry-run : List the running work of this node and change nothing}
        {--timeout=120 : Seconds to wait until each stopped cron job has ended}';

    protected $description = 'Pause Horizon on this Cloud node and move its running deployments, scheduled tasks, and backups to the other node';

    public function handle(HorizonNodeDrainer $drainer): int
    {
        $error = $drainer->preflightError();
        if ($error !== null) {
            $this->error($error);

            return self::FAILURE;
        }

        if ($this->option('dry-run')) {
            $items = $drainer->runningWork();
            if ($items === []) {
                $this->info('No running work on this node.');

                return self::SUCCESS;
            }
            $this->table(['Kind', 'Resource', 'Running'], array_map(fn (array $item) => [$item['kind'], $item['resource'], $item['old_id']], $items));

            return self::SUCCESS;
        }

        $runsGo = $drainer->runsGo();
        if (! $drainer->pauseThisNode()) {
            $this->error($runsGo
                ? 'Horizon and the Go worker of this node did not both report paused. Nothing was moved. Run this command again, or run `php artisan horizon:continue`.'
                : 'The Horizon masters of this node did not report paused. Nothing was moved.');

            return self::FAILURE;
        }
        $this->info($runsGo ? 'Horizon and the Go worker on this node are paused.' : 'Horizon on this node is paused.');
        if ($drainer->hasTheOnlyGoWorker()) {
            $this->warn('No other node runs the Go worker. Another node with the mixed image gives the waiting Go jobs to Horizon. Without such a node, they wait until the Go worker continues.');
        }

        $items = $drainer->drain(max(1, (int) $this->option('timeout')));
        if ($items === []) {
            $this->info('No running work on this node.');
        } else {
            $this->table(['Kind', 'Resource', 'Old', 'New', 'Problem'], array_map(fn (array $item) => [$item['kind'], $item['resource'], $item['old_id'], $item['new_id'] ?? '-', $item['failure'] ?? ''], $items));
        }
        $this->info($runsGo
            ? 'This node stays paused until you run `php artisan horizon:continue`. A restart of Horizon or of the Go worker ends only its own pause.'
            : 'This node stays paused until you run `php artisan horizon:continue` or restart Horizon.');

        $notMoved = array_filter($items, fn (array $item) => $item['new_id'] === null);

        return $notMoved === [] ? self::SUCCESS : self::FAILURE;
    }
}
