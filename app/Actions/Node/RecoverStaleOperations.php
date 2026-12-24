<?php

namespace App\Actions\Node;

use App\Enums\NodeOperationStatus;
use App\Jobs\DeployNodeWorkloadJob;
use App\Jobs\ManageNodeWorkloadJob;
use App\Jobs\MoveNodeWorkloadJob;
use App\Models\NodeCluster;
use App\Models\NodeOperation;
use App\Support\NodeOperationHeartbeat;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Cache;
use Lorisleiva\Actions\Concerns\AsAction;
use Throwable;

/**
 * Closes Node operations whose worker stopped before completion. It never sends a command again:
 * workload operations are verified against fresh inventory, and everything else waits for the
 * next schedule, the desired-state reconciler, or a user decision.
 */
class RecoverStaleOperations
{
    use AsAction;

    private const ACTIVE_STATUSES = [
        NodeOperationStatus::QUEUED,
        NodeOperationStatus::DISPATCHED,
        NodeOperationStatus::RUNNING,
        NodeOperationStatus::VERIFYING,
        NodeOperationStatus::UNCERTAIN,
    ];

    private const WORKLOAD_COMMANDS = ['workload.deploy.v1', 'workload.lifecycle.v1'];

    /** Dispatch attempts after which a stale workload operation is closed instead of sent again. */
    private const MAX_REPLAYS = 3;

    private const NETWORK_COMMANDS = [
        'network.wireguard.key.ensure.v1',
        'network.wireguard.reconcile.v1',
        'network.firewall.reconcile.v1',
        'discovery.corrosion.reconcile.v1',
        'ingress.reconcile.v1',
        'builder.reconcile.v1',
    ];

    private const COORDINATED_ERRORS = [
        'workload.move.v1' => 'The move stopped before completion. Check the workload on both servers.',
        'network.cluster.leave.v1' => 'The server network cleanup stopped before completion. Check the network state on the server.',
        'sentinel.upgrade.v1' => 'The Sentinel upgrade stopped before completion. Check the Sentinel version on the server.',
        'image.copy.v1' => 'The image copy stopped before completion. The next deploy copies the image again.',
    ];

    /** @var array<int, bool> Whether a fresh inventory is available, by Node ID. */
    private array $inventoryRefreshed = [];

    public function handle(): int
    {
        $staleBefore = now()->subMinutes(config('constants.node.operation_stale_after_minutes', 20));
        $recovered = 0;

        NodeOperation::query()
            ->whereIn('status', self::ACTIVE_STATUSES)
            ->where('updated_at', '<', $staleBefore)
            ->with(['node', 'revision'])
            ->chunkById(100, function ($operations) use (&$recovered): void {
                foreach ($operations as $operation) {
                    // The worker blocks on a long call and promised its next heartbeat, or its job still waits in the queue.
                    if (NodeOperationHeartbeat::isBusy($operation->id)) {
                        continue;
                    }
                    if ($this->recover($operation)) {
                        $recovered++;
                    }
                }
            });
        $this->releaseStuckClusters($staleBefore);

        // An uncertain workload operation has no worker left, for example after a Flux restart.
        // Confirm it before the stale limit when the requested state already runs; otherwise it
        // waits for the stale limit, so a slow command on the Node can still finish.
        NodeOperation::query()
            ->where('status', NodeOperationStatus::UNCERTAIN)
            ->whereIn('command_type', self::WORKLOAD_COMMANDS)
            ->where('updated_at', '>=', $staleBefore)
            ->where('updated_at', '<', now()->subMinute())
            ->with(['node', 'revision'])
            ->chunkById(100, function ($operations) use (&$recovered): void {
                foreach ($operations as $operation) {
                    if ($this->confirmConverged($operation)) {
                        $recovered++;
                    }
                }
            });

        return $recovered;
    }

    private function confirmConverged(NodeOperation $operation): bool
    {
        $verification = $this->verify($operation);
        if (! ($verification['converged'] ?? false)) {
            return false;
        }

        $claimed = ClaimOperation::run(
            $operation,
            NodeOperationStatus::SUCCEEDED,
            result: [...($operation->result ?? []), 'verification' => $verification],
        );
        if ($claimed !== null) {
            $this->retireReplaced($claimed);
        }

        return $claimed !== null;
    }

    /** A rolling deploy of the command path removes the container that it replaced only after its job saw it healthy. */
    private function retireReplaced(NodeOperation $operation): void
    {
        if ($operation->command_type !== 'workload.deploy.v1'
            || data_get($operation->result, 'converged_by') === 'sentinel'
            || data_get($operation->result, 'replaced_container') !== null) {
            return;
        }
        $retired = rescue(fn (): array => DeployNodeWorkloadJob::retireReplaced($operation), []);
        if ($retired !== []) {
            $operation->update(['result' => [...($operation->refresh()->result ?? []), ...$retired]]);
        }
    }

    private function recover(NodeOperation $operation): bool
    {
        return match (true) {
            in_array($operation->command_type, NodeOperation::BACKGROUND_COMMAND_TYPES, true) => $this->close($operation, 'The operation stopped before completion. The next scheduled run replaces it.'),
            in_array($operation->command_type, self::NETWORK_COMMANDS, true) => $this->close($operation, 'The network step stopped before completion. Reconcile the cluster network again.'),
            in_array($operation->command_type, self::WORKLOAD_COMMANDS, true) => $this->recoverWorkload($operation),
            $operation->command_type === 'workload.move.v1' => $this->recoverMove($operation),
            $operation->command_type === UpgradeSentinel::COMMAND_TYPE => $this->recoverSentinelUpgrade($operation),
            default => ClaimOperation::run(
                $operation,
                NodeOperationStatus::FAILED,
                error: self::COORDINATED_ERRORS[$operation->command_type] ?? 'The operation stopped before completion.',
            ) !== null,
        };
    }

    /** A killed move worker never detached the target that it attached, so the workload would run on both servers. A stateful move also rolls back its volumes. */
    private function recoverMove(NodeOperation $operation): bool
    {
        if (data_get($operation->result, 'stateful')) {
            // The rollback job fails the move when it is done; until then the move stays active.
            $operation->touch();
            MoveNodeWorkloadJob::cleanUp($operation, queue: true);

            return true;
        }
        $claimed = ClaimOperation::run($operation, NodeOperationStatus::FAILED, error: self::COORDINATED_ERRORS['workload.move.v1']);
        if ($claimed !== null) {
            MoveNodeWorkloadJob::cleanUp($claimed);
        }

        return $claimed !== null;
    }

    private function recoverWorkload(NodeOperation $operation): bool
    {
        $error = 'The operation stopped before completion. The workload reconciler creates a new operation from the current desired state.';
        if ($operation->status === NodeOperationStatus::QUEUED) {
            return $this->close($operation, $error);
        }

        $verification = $this->verify($operation);
        if ($verification !== null && ! $verification['converged'] && $operation->attempt_count < self::MAX_REPLAYS) {
            return $this->replay($operation);
        }
        if (! ($verification['converged'] ?? false)) {
            return $this->close($operation, $error);
        }

        $result = [...($operation->result ?? []), 'verification' => $verification];
        $claimed = ClaimOperation::run(
            $operation,
            $operation->status === NodeOperationStatus::RUNNING ? NodeOperationStatus::VERIFYING : NodeOperationStatus::SUCCEEDED,
            result: $result,
        );
        if ($claimed?->status === NodeOperationStatus::VERIFYING) {
            $claimed = TransitionOperation::run($claimed, NodeOperationStatus::SUCCEEDED, result: $result);
        }
        if ($claimed !== null) {
            $this->retireReplaced($claimed);
        }

        return $claimed !== null;
    }

    /**
     * Inventory cannot prove that a deploy or restart ran, so send the same operation UUID again.
     * The Sentinel command journal returns the stored result, or runs the command once if it never ran.
     */
    private function replay(NodeOperation $operation): bool
    {
        if ($operation->status !== NodeOperationStatus::UNCERTAIN) {
            $operation = ClaimOperation::run($operation, NodeOperationStatus::UNCERTAIN, error: 'The worker stopped before it received a result. Coolify sends the same command again.');
            if ($operation === null) {
                return false;
            }
        }

        match ($operation->command_type) {
            'workload.deploy.v1' => DeployNodeWorkloadJob::dispatch($operation->id),
            'workload.lifecycle.v1' => ManageNodeWorkloadJob::dispatch($operation->id),
        };

        return true;
    }

    /** @return array<string, mixed>|null */
    private function verify(NodeOperation $operation): ?array
    {
        if (! array_key_exists($operation->node_id, $this->inventoryRefreshed)) {
            try {
                FetchContainers::run($operation->node);
                $this->inventoryRefreshed[$operation->node_id] = true;
            } catch (Throwable) {
                $this->inventoryRefreshed[$operation->node_id] = false;
            }
        }
        if (! $this->inventoryRefreshed[$operation->node_id]) {
            return null;
        }

        try {
            return $operation->command_type === 'workload.deploy.v1'
                ? VerifyDeploymentConvergence::run($operation)
                : VerifyWorkloadLifecycleConvergence::run($operation);
        } catch (Throwable) {
            return null;
        }
    }

    private function close(NodeOperation $operation, string $error): bool
    {
        $status = $operation->status === NodeOperationStatus::QUEUED
            ? NodeOperationStatus::CANCELLED
            : NodeOperationStatus::TIMED_OUT;
        $claimed = ClaimOperation::run($operation, $status, error: $error);
        if ($claimed !== null && in_array($claimed->command_type, self::WORKLOAD_COMMANDS, true)) {
            // Sentinel must not apply the change of the desired set later.
            SyncNodeWorkloadSet::restoreEntry($claimed);
        }

        return $claimed !== null;
    }

    /**
     * An upgrade that stopped after the install left the new binary in place. When the Node is not
     * connected and does not report the new version, the new Sentinel does not run, so the previous
     * one comes back. Before the install (`running`), the previous files are of an older upgrade.
     */
    private function recoverSentinelUpgrade(NodeOperation $operation): bool
    {
        $claimed = ClaimOperation::run($operation, NodeOperationStatus::FAILED, error: self::COORDINATED_ERRORS['sentinel.upgrade.v1']);
        if ($claimed === null || $operation->status !== NodeOperationStatus::VERIFYING || $claimed->node === null) {
            return $claimed !== null;
        }
        $connection = Cache::get($claimed->node->cacheKey());
        $version = data_get($connection, 'sentinel_version') ?? $claimed->node->sentinel_version;
        if (data_get($connection, 'status') !== 'connected' && $version !== data_get($claimed->request, 'version')) {
            RollbackSentinel::dispatch($claimed->node);
            $claimed->update(['error' => $claimed->error.' Coolify restores the previous Sentinel version.']);
        }

        return true;
    }

    /** A reconcile job sets `reconciling` and always finishes within the stale limit, so an older state means the job stopped. */
    private function releaseStuckClusters(Carbon $staleBefore): void
    {
        NodeCluster::query()
            ->where('network_status', 'reconciling')
            ->where('updated_at', '<', $staleBefore)
            ->whereDoesntHave('nodes.operations', fn ($query) => $query
                ->whereIn('command_type', self::NETWORK_COMMANDS)
                ->whereIn('status', self::ACTIVE_STATUSES))
            ->update(['network_status' => 'error']);
    }
}
