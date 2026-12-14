<?php

namespace App\Actions\Node;

use App\Jobs\MoveNodeWorkloadJob;
use App\Models\Node;
use App\Models\NodeOperation;
use App\Models\NodeWorkload;
use App\Models\User;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;

/**
 * Moves a cluster application from one of its servers to another server of the same cluster
 * (decision 0014). The user must be allowed to place resources on the target. A move from an
 * offline server is a recovery move. It is possible only without volume data, because Coolify
 * never restores data from a backup. A server that runs more than one replica of the workload
 * cannot be the source (decision 0042). The caller authorizes `update` on the workload.
 */
class MoveNodeWorkload
{
    use AsAction;

    /**
     * @return array{operation: NodeOperation, source: Node, target: Node, recovery: bool, has_volumes: bool, group: Collection<int, string>}
     */
    public function handle(NodeWorkload $workload, string $sourceUuid, string $targetUuid, User $user): array
    {
        $source = $workload->nodes()->where('nodes.uuid', $sourceUuid)->firstOrFail();
        CreateMoveOperation::ensureOneInstance($workload, $source);
        $target = Node::query()
            ->where('uuid', $targetUuid)
            ->where('team_id', $workload->team_id)
            ->where('node_cluster_id', $source->node_cluster_id)
            ->whereDoesntHave('workloads', fn ($query) => $query->whereKey($workload->id))
            ->firstOrFail();
        Gate::forUser($user)->authorize('placeResource', $target);
        if (in_array($target->id, $workload->unselectedNodeIds(), true)) {
            throw new RuntimeException("Server {$target->name} is not one of the selected servers of the replicas. Select it on the Servers page first.");
        }
        $revision = $workload->revisions()->latest('id')->firstOrFail();
        $recovery = NotifyNodeReachability::isOffline($source);
        $hasVolumes = $workload->hasVolumesWithData();
        $operation = CreateMoveOperation::run($source, $target, $revision, $user, recovery: $recovery);
        MoveNodeWorkloadJob::dispatch($operation->id);

        return [
            'operation' => $operation,
            'source' => $source,
            'target' => $target,
            'recovery' => $recovery,
            'has_volumes' => $hasVolumes,
            // The services that share a volume with this one move with it (decision 0024).
            'group' => MoveNodeWorkloadJob::movingGroup($operation)->slice(1)->pluck('workload.stack_service')->filter()->values(),
        ];
    }
}
