<?php

namespace App\Jobs;

use App\Models\ClusterMove;
use App\Services\ClusterMove\ClusterMoveForward;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;
use Illuminate\Support\Facades\Log;
use Throwable;

/**
 * Deletes the stopped v4 resource and its volumes 7 days after its move to a cluster (decision
 * 0041). Until then, Move back starts it again.
 */
class PurgeMovedV4ResourcesJob implements ShouldQueue
{
    use Queueable;

    public function handle(): void
    {
        ClusterMove::query()
            ->where('status', ClusterMove::COMPLETED)
            ->where('purge_after', '<=', now())
            ->get()
            ->each(function (ClusterMove $move): void {
                try {
                    $resource = $move->source;
                    ClusterMoveForward::end($move, 'the v4 resource is deleted '.ClusterMove::KEEP_DAYS.' days after the move.');
                    if ($resource !== null && ! $resource->trashed()) {
                        $resource->delete();
                        DeleteResourceJob::dispatch($resource, deleteVolumes: true, deleteConnectedNetworks: true, deleteConfigurations: true, dockerCleanup: true, deleteBackups: false);
                    }
                    $move->update(['status' => ClusterMove::PURGED]);
                    $move->addLog('Deleted the v4 resource and its volumes.');
                } catch (Throwable $exception) {
                    Log::warning('Could not delete a moved v4 resource.', ['move' => $move->uuid, 'error' => $exception->getMessage()]);
                }
            });
    }
}
