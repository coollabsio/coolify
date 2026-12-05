<?php

namespace App\Jobs;

use App\Actions\Node\FetchLatestSentinelRelease;
use App\Actions\Node\UpgradeSentinel;
use App\Models\NodeCluster;
use Illuminate\Contracts\Queue\ShouldBeUnique;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;
use Illuminate\Support\Facades\Cache;

/**
 * Rolls the host Sentinel release of versions.json out to every cluster, like the v4 Sentinel auto-update.
 * A cluster whose upgrade failed for this version is retried only after its run state expires (one day),
 * because each failed Node is restored to its previous Sentinel.
 */
class AutoUpgradeSentinelJob implements ShouldBeUnique, ShouldQueue
{
    use Queueable;

    public int $tries = 1;

    public int $timeout = 300;

    public function handle(): void
    {
        $release = FetchLatestSentinelRelease::run();
        if ($release === null) {
            return;
        }

        NodeCluster::query()->each(function (NodeCluster $cluster) use ($release): void {
            $key = UpgradeSentinel::clusterUpgradeCacheKey($cluster->id);
            $run = Cache::get($key);
            $status = data_get($run, 'status');
            if (in_array($status, ['queued', 'running'], true)
                || ($status === 'failed' && data_get($run, 'version') === $release['version'])) {
                return;
            }

            $nodes = UpgradeSentinel::clusterNodesToUpgrade($cluster, $release);
            if ($nodes->isEmpty()) {
                return;
            }

            Cache::put($key, UpgradeSentinel::newClusterRun('queued', $release['version'], $nodes), now()->addDay());
            UpgradeClusterSentinelJob::dispatch($cluster->id);
        });
    }
}
