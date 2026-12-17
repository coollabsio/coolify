<?php

namespace App\Jobs;

use App\Services\ClusterMove\ClusterMoveForward;
use Illuminate\Contracts\Queue\ShouldBeUnique;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;

/**
 * Starts the forward from the v4 proxy of completed moves that have none, and ends each forward
 * when its domains resolve only to the ingress Nodes of the cluster (decision 0041).
 */
class CheckClusterMoveForwardsJob implements ShouldBeUnique, ShouldQueue
{
    use Queueable;

    public int $uniqueFor = 600;

    public function handle(): void
    {
        ClusterMoveForward::check();
    }
}
