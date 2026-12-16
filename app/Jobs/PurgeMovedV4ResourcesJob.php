<?php

namespace App\Jobs;

use App\Models\ClusterMove;
use App\Models\Team;
use App\Notifications\Node\ClusterMoveDnsPending;
use App\Services\ClusterMove\ClusterMoveForward;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;
use Illuminate\Support\Facades\Log;
use Throwable;

/**
 * Deletes the stopped v4 resource and its volumes after its move to a cluster (decision 0041): 7 days
 * after the move, or, while the v4 proxy still forwards domains whose DNS did not change, up to 30
 * days after the move (ClusterMove::deletesAt()). Until then, Move back starts it again. While the
 * forward runs, the team gets a notification when the delete waits, before the delete, and before
 * the certificates that the move copied expire.
 */
class PurgeMovedV4ResourcesJob implements ShouldQueue
{
    use Queueable;

    public function handle(): void
    {
        ClusterMove::query()
            ->where('status', ClusterMove::COMPLETED)
            ->whereNotNull('purge_after')
            ->get()
            ->each(function (ClusterMove $move): void {
                try {
                    if ($move->deletesAt()->lte(now())) {
                        $this->purge($move);

                        return;
                    }
                    if ($move->hasActiveForward()) {
                        $this->notifyWhileForwarding($move);
                    }
                } catch (Throwable $exception) {
                    Log::warning('Could not delete a moved v4 resource.', ['move' => $move->uuid, 'error' => $exception->getMessage()]);
                }
            });
    }

    private function purge(ClusterMove $move): void
    {
        $resource = $move->source;
        ClusterMoveForward::end($move, 'the v4 resource is deleted.');
        if ($resource !== null && ! $resource->trashed()) {
            $resource->delete();
            DeleteResourceJob::dispatch($resource, deleteVolumes: true, deleteConnectedNetworks: true, deleteConfigurations: true, dockerCleanup: true, deleteBackups: false);
        }
        $move->update(['status' => ClusterMove::PURGED]);
        $move->addLog('Deleted the v4 resource and its volumes.');
    }

    private function notifyWhileForwarding(ClusterMove $move): void
    {
        $deletesAt = $move->deletesAt();
        if ($move->delete_postponed_at === null && $move->purge_after->lte(now())) {
            $move->update(['delete_postponed_at' => now()]);
            $move->addLog("The v4 proxy still forwards the domains, so Coolify keeps the v4 resource until DNS points to the cluster, at the latest until {$deletesAt->toDateTimeString()}. Click Stop forwarding when DNS is changed.");
            $this->notify($move, ClusterMoveDnsPending::DELETE_POSTPONED);
        }
        if ($move->delete_warned_at === null && $deletesAt->lte(now()->addDays(ClusterMove::DELETE_WARNING_DAYS))) {
            $move->update(['delete_warned_at' => now()]);
            $this->notify($move, ClusterMoveDnsPending::DELETE_SOON);
        }
        if ($move->certificate_warned_at === null && $move->certificates_expire_at?->lte(now()->addDays(ClusterMove::CERTIFICATE_WARNING_DAYS))) {
            $move->update(['certificate_warned_at' => now()]);
            $this->notify($move, ClusterMoveDnsPending::CERTIFICATES_EXPIRE);
        }
    }

    private function notify(ClusterMove $move, string $kind): void
    {
        $hosts = collect(ClusterMoveForward::routes($move))->pluck('host')->unique()->values()->all();
        Team::query()->find($move->team_id)?->notify(new ClusterMoveDnsPending($move, $kind, $hosts));
    }
}
