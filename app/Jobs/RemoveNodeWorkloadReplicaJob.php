<?php

namespace App\Jobs;

use App\Actions\Node\CreateLifecycleOperation;
use App\Actions\Node\NotifyNodeReachability;
use App\Actions\Node\QueueNodeClusterNetworkRevision;
use App\Actions\Node\ScaleNodeWorkload;
use App\Enums\NodeOperationStatus;
use App\Enums\NodeWorkloadAction;
use App\Models\Node;
use App\Models\NodeContainer;
use App\Models\NodeOperation;
use App\Models\NodeWorkload;
use App\Models\User;
use Illuminate\Contracts\Queue\ShouldBeUnique;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;
use Illuminate\Support\Facades\Cache;
use Throwable;

/**
 * Removes one replica `(Node, instance)` of a workload after its number of replicas went down or
 * its server left the selection (decision 0042). It waits while another replica deploys, and keeps
 * the replica when no other one runs; another instance on the same server counts as another
 * replica. Sentinel drains the endpoint while the other replicas serve, then removes the
 * container. Then Coolify removes the placement, and only this one. An offline server gets no
 * command: the desired set that it gets when it connects again no longer has the placement, so
 * Sentinel removes the container then.
 */
class RemoveNodeWorkloadReplicaJob implements ShouldBeUnique, ShouldQueue
{
    use Queueable;

    /** The job waits in the queue (release()) while another replica deploys. */
    public int $tries = 0;

    /** The removal waits for the drain and the stop of the container (ManageNodeWorkloadJob). */
    public int $timeout = 900;

    public const WAIT_SECONDS = 10;

    public function __construct(public int $workloadId, public int $nodeId, public ?int $requestedById = null, public int $instance = 1) {}

    public function uniqueId(): string
    {
        return "{$this->workloadId}:{$this->nodeId}:{$this->instance}";
    }

    public function uniqueFor(): int
    {
        return 3600;
    }

    /** A deploy of another replica ends within about 20 minutes. */
    public function retryUntil(): \DateTimeInterface
    {
        return now()->addMinutes(45);
    }

    public function handle(): void
    {
        $workload = NodeWorkload::query()->withoutGlobalScopes()->find($this->workloadId);
        $node = Node::query()->find($this->nodeId);
        if ($workload === null || $node === null) {
            return;
        }
        $placements = ScaleNodeWorkload::placements($workload);
        $isThis = fn (Node $placement): bool => $placement->id === $node->id && (int) $placement->pivot->instance === $this->instance;
        // The replicas or the selection changed again before this job ran, or the replica is gone already.
        $plan = ScaleNodeWorkload::plan($placements, max(1, (int) $workload->replicas), $workload->selectedNodes()->pluck('nodes.id')->all());
        if (! $plan['remove']->contains($isThis)) {
            return;
        }
        $online = ! NotifyNodeReachability::isOffline($node);
        if ($online) {
            // The new replicas deploy first. Then at least one other replica must run, so the removal drops no traffic.
            $deploying = NodeOperation::query()
                ->where('node_workload_id', $workload->id)
                ->where('command_type', 'workload.deploy.v1')
                ->whereIn('status', [NodeOperationStatus::QUEUED, NodeOperationStatus::DISPATCHED, NodeOperationStatus::RUNNING, NodeOperationStatus::VERIFYING, NodeOperationStatus::UNCERTAIN])
                ->get(['id', 'node_id', 'request'])
                ->contains(fn (NodeOperation $operation): bool => $operation->node_id !== $node->id || $operation->instance() !== $this->instance);
            if ($deploying) {
                $this->release(self::WAIT_SECONDS);

                return;
            }
            // Only the replicas that stay count: the other removals of the same change may run at the same time.
            $others = $plan['keep']->map(fn (Node $placement): string => ScaleNodeWorkload::placementKey($placement));
            $othersRun = NodeContainer::query()
                ->where('node_workload_id', $workload->id)
                ->whereIn('node_id', $plan['keep']->pluck('id')->unique()->values())
                ->where('is_managed', true)
                ->where('state', 'running')
                ->get(['id', 'node_id', 'name'])
                ->contains(fn (NodeContainer $container): bool => $others->contains($container->node_id.':'.$container->instance()));
            if (! $othersRun) {
                // The new replica did not start: the old one keeps serving. The servers page shows the extra replica.
                return;
            }
        }
        // The reconciler must not deploy the replica again between its removal and the detach below.
        Cache::put(self::leavingKey($workload->id, $node->id, $this->instance), true, $this->timeout);
        $requestedBy = $this->requestedById === null ? null : User::query()->find($this->requestedById);
        $revision = $workload->deployedRevision() ?? $workload->revisions()->latest('id')->first();
        if ($revision !== null && $online) {
            try {
                $removal = CreateLifecycleOperation::run($node, $revision, NodeWorkloadAction::REMOVE, $requestedBy, updateDesiredState: false, instance: $this->instance);
                (new ManageNodeWorkloadJob($removal->id))->handle();
            } catch (Throwable $exception) {
                // The placement goes anyway. The next desired set of the server removes the container.
                report($exception);
            }
        }
        ScaleNodeWorkload::detachPlacement($workload, $node, $this->instance);
        Cache::forget(self::leavingKey($workload->id, $node->id, $this->instance));
        SyncNodeWorkloadSetJob::dispatch($node->id);
        if ($node->cluster !== null && $workload->receivesClusterTraffic()) {
            // The address of the replica is gone: drop its firewall allow on every server.
            QueueNodeClusterNetworkRevision::run($node->cluster, $requestedBy);
        }
    }

    /** Set while the replica is removed: ReconcileNodeWorkloads leaves the placement alone. */
    public static function leavingKey(int $workloadId, int $nodeId, int $instance): string
    {
        return "node-workload-replica-leaving:{$workloadId}:{$nodeId}:{$instance}";
    }
}
