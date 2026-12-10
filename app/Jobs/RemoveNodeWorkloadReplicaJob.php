<?php

namespace App\Jobs;

use App\Actions\Node\CreateLifecycleOperation;
use App\Actions\Node\NotifyNodeReachability;
use App\Actions\Node\QueueNodeClusterNetworkRevision;
use App\Enums\NodeWorkloadAction;
use App\Models\Node;
use App\Models\NodeWorkload;
use App\Models\User;
use Illuminate\Contracts\Queue\ShouldBeUnique;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;
use Throwable;

/**
 * Removes one replica of a workload after its number of replicas went down (decision 0042):
 * Sentinel drains the endpoint while the other replicas serve, then removes the container. Then
 * Coolify removes the placement. An offline server gets no command: the desired set that it gets
 * when it connects again no longer has the workload, so Sentinel removes the container then.
 */
class RemoveNodeWorkloadReplicaJob implements ShouldBeUnique, ShouldQueue
{
    use Queueable;

    public int $tries = 1;

    /** The removal waits for the drain and the stop of the container (ManageNodeWorkloadJob). */
    public int $timeout = 900;

    public function __construct(public int $workloadId, public int $nodeId, public ?int $requestedById = null) {}

    public function uniqueId(): string
    {
        return "{$this->workloadId}:{$this->nodeId}";
    }

    public function uniqueFor(): int
    {
        return $this->timeout + 60;
    }

    public function handle(): void
    {
        $workload = NodeWorkload::query()->withoutGlobalScopes()->find($this->workloadId);
        $node = Node::query()->find($this->nodeId);
        // The number of replicas went up again before this job ran, or the replica is gone already.
        if ($workload === null || $node === null || ! $node->workloads()->whereKey($workload->id)->exists()
            || $workload->nodes()->count() <= max(1, (int) $workload->replicas)) {
            return;
        }
        $requestedBy = $this->requestedById === null ? null : User::query()->find($this->requestedById);
        $revision = $workload->deployedRevision() ?? $workload->revisions()->latest('id')->first();
        if ($revision !== null && ! NotifyNodeReachability::isOffline($node)) {
            try {
                $removal = CreateLifecycleOperation::run($node, $revision, NodeWorkloadAction::REMOVE, $requestedBy, updateDesiredState: false);
                (new ManageNodeWorkloadJob($removal->id))->handle();
            } catch (Throwable $exception) {
                // The placement goes anyway. The next desired set of the server removes the container.
                report($exception);
            }
        }
        $node->workloads()->detach($workload);
        SyncNodeWorkloadSetJob::dispatch($node->id);
        if ($node->cluster !== null && $workload->receivesClusterTraffic()) {
            // The address of the replica is gone: drop its firewall allow on every server.
            QueueNodeClusterNetworkRevision::run($node->cluster, $requestedBy);
        }
    }
}
