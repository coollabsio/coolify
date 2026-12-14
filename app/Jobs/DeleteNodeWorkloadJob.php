<?php

namespace App\Jobs;

use App\Actions\Node\CreateLifecycleOperation;
use App\Actions\Node\DeleteNodeVolumes;
use App\Actions\Node\QueueNodeClusterNetworkRevision;
use App\Actions\Node\RemoveNodePreview;
use App\Actions\Node\ScaleNodeWorkload;
use App\Actions\Shared\DeleteScheduledVolumeBackup;
use App\Enums\NodeOperationStatus;
use App\Enums\NodeWorkloadAction;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\NodeFirewallRule;
use App\Models\NodeOperation;
use App\Models\NodeVolume;
use App\Models\NodeWorkload;
use App\Models\ScheduledVolumeBackup;
use App\Models\Team;
use App\Models\User;
use App\Notifications\Internal\GeneralNotification;
use Illuminate\Contracts\Queue\ShouldBeUnique;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;
use RuntimeException;
use Throwable;

/**
 * Deletes a cluster application like v4 deletes a resource: first its container on every
 * server, then its records. When a server cannot remove the container, nothing is deleted and
 * the team is notified, like a v4 service whose server is unreachable. The application then
 * keeps the desired state `removed`, so a server that reconnects removes the container itself.
 */
class DeleteNodeWorkloadJob implements ShouldBeUnique, ShouldQueue
{
    use Queueable;

    /** Exception code of a failure that `handle()` already reported to the team. */
    private const REPORTED_FAILURE = 1;

    /** How long a removal waits for a running deploy or lifecycle action of the application. */
    private const WAIT_FOR_OPERATIONS_SECONDS = 1800;

    /** Waiting for an active operation releases the job; any exception fails it. */
    public int $maxExceptions = 1;

    /** Removals run one server after another, so every server gets the lifecycle job budget. */
    public int $timeout = 900;

    public function __construct(
        public int $workloadId,
        public ?int $requestedById = null,
        public bool $deleteFromCoolifyOnly = false,
        public bool $deleteVolumes = true,
    ) {
        $this->onQueue('high');
        $workload = NodeWorkload::query()->find($workloadId);
        // Each preview runs on one server and is removed first (decision 0025).
        $servers = ($workload?->nodes()->count() ?? 0) + ($workload?->previews()->withoutGlobalScopes()->count() ?? 0);
        $this->timeout = max($this->timeout, $servers * (new ManageNodeWorkloadJob(0))->timeout + 120);
    }

    /** A second deletion of the same application would fail on the active removal and notify a false failure. */
    public function uniqueId(): string
    {
        return (string) $this->workloadId;
    }

    public function uniqueFor(): int
    {
        return $this->timeout + self::WAIT_FOR_OPERATIONS_SECONDS + 60;
    }

    public function retryUntil(): Carbon
    {
        return now()->addSeconds(self::WAIT_FOR_OPERATIONS_SECONDS);
    }

    public function handle(): void
    {
        $workload = NodeWorkload::query()->with('nodes')->find($this->workloadId);
        if ($workload === null) {
            return;
        }
        // A close event of a pull request can follow its push at once, so the removal waits for the deploy.
        if (! $this->deleteFromCoolifyOnly && self::hasActiveOperation($workload)) {
            $this->release(15);

            return;
        }
        $requestedBy = $this->requestedById === null ? null : User::query()->find($this->requestedById);
        $this->deletePreviews($workload);

        if (! $this->deleteFromCoolifyOnly) {
            $failures = $this->removeContainers($workload, $requestedBy);
            if ($failures !== []) {
                $this->reportFailure($workload, $failures);

                throw new RuntimeException("Application {$workload->name} could not be deleted: ".implode(' ', $failures), self::REPORTED_FAILURE);
            }
            if ($this->deleteVolumes) {
                $this->deleteVolumes($workload);
            }
        }

        $this->deleteBackupSchedules($workload);
        $this->deleteRecords($workload, $requestedBy);
    }

    /**
     * A deploy, lifecycle action, or move of the workload or of a preview is not finished, or a
     * backup of one of their volumes runs: a backup with Stop during backup starts the container again.
     */
    public static function hasActiveOperation(NodeWorkload $workload): bool
    {
        $ids = $workload->previews()->withoutGlobalScopes()->pluck('id')->push($workload->id);
        $active = NodeOperation::query()
            ->whereIn('node_workload_id', $ids)
            ->whereIn('command_type', ['workload.deploy.v1', 'workload.lifecycle.v1', 'workload.move.v1'])
            ->whereIn('status', [NodeOperationStatus::QUEUED, NodeOperationStatus::DISPATCHED, NodeOperationStatus::RUNNING, NodeOperationStatus::VERIFYING, NodeOperationStatus::UNCERTAIN])
            ->exists();
        if ($active || NodeOperation::movingWorkloadIds($ids->all()) !== []) {
            return true;
        }
        $volumeIds = NodeVolume::query()->whereIn('node_workload_id', $ids)->pluck('id')
            ->concat($workload->stackVolumes()->pluck('node_volumes.id'))
            ->unique()->values()->all();

        return NodeVolume::idsWithRunningBackup($volumeIds) !== [];
    }

    /**
     * The previews go first, with their volumes, so none keeps running without its parent. A
     * preview that cannot be deleted stops the delete of the parent; its own failure is reported.
     */
    private function deletePreviews(NodeWorkload $workload): void
    {
        foreach ($workload->previews()->withoutGlobalScopes()->get() as $preview) {
            RemoveNodePreview::cancelBuilds($preview);
            (new self($preview->id, $this->requestedById, $this->deleteFromCoolifyOnly, deleteVolumes: true))->handle();
        }
    }

    /**
     * Deletes the volume backup schedules, which the volume rows do not cascade to. Like v4, the
     * S3 archives go with the volumes; with the volumes kept, only the schedules go.
     */
    private function deleteBackupSchedules(NodeWorkload $workload): void
    {
        $schedules = ScheduledVolumeBackup::query()
            ->where('backupable_type', (new NodeVolume)->getMorphClass())
            ->whereIn('backupable_id', $workload->volumes()->pluck('id'))
            ->get();
        foreach ($schedules as $schedule) {
            try {
                if ($this->deleteVolumes && ! $this->deleteFromCoolifyOnly) {
                    DeleteScheduledVolumeBackup::run($schedule, deleteLocalArchives: false);

                    continue;
                }
            } catch (Throwable $exception) {
                Log::warning('Cluster volume backup archives could not be deleted.', ['workload_uuid' => $workload->uuid, 'backup_uuid' => $schedule->uuid, 'error' => $exception->getMessage()]);
            }
            $schedule->delete();
        }
    }

    /**
     * Removes the container on each server and waits for the result.
     *
     * @return list<string> One message per server that did not remove the container.
     */
    private function removeContainers(NodeWorkload $workload, ?User $requestedBy): array
    {
        $revision = $workload->revisions()->latest('id')->first();
        if ($revision === null) {
            return [];
        }

        $failures = [];
        // One removal for each replica, also for each instance on one server (decision 0042).
        foreach ($workload->nodes->sortBy(fn (Node $node): array => [$node->id, (int) $node->pivot->instance]) as $node) {
            $instance = (int) $node->pivot->instance;
            $label = ScaleNodeWorkload::placementLabel($node, $instance);
            try {
                $operation = CreateLifecycleOperation::run($node, $revision, NodeWorkloadAction::REMOVE, $requestedBy, instance: $instance);
                (new ManageNodeWorkloadJob($operation->id))->handle();
                $operation->refresh();
                if ($operation->status !== NodeOperationStatus::SUCCEEDED) {
                    $failures[] = "{$label}: ".($operation->error ?? 'The container could not be removed.');
                }
            } catch (Throwable $exception) {
                $failures[] = "{$label}: {$exception->getMessage()}";
            }
        }

        return $failures;
    }

    /**
     * Deletes the volumes and their copies after the containers are gone, like v4 deletes the
     * volumes of a resource. A Node that cannot delete its volume keeps the data as an orphan
     * volume, which its server page lists, and the team is notified.
     */
    private function deleteVolumes(NodeWorkload $workload): void
    {
        $names = [];
        $workload->volumes()->with(['node', 'copies.node'])->get()->each(function (NodeVolume $volume) use (&$names): void {
            if ($volume->node !== null) {
                $names[$volume->node->id] ??= ['node' => $volume->node, 'names' => []];
                $names[$volume->node->id]['names'][] = $volume->podmanName();
            }
            foreach ($volume->copies as $copy) {
                $names[$copy->node->id] ??= ['node' => $copy->node, 'names' => []];
                $names[$copy->node->id]['names'][] = $copy->setRelation('volume', $volume)->podmanName();
            }
        });

        $failures = [];
        foreach ($names as ['node' => $node, 'names' => $nodeNames]) {
            try {
                DeleteNodeVolumes::run($node, array_values(array_unique($nodeNames)));
            } catch (Throwable $exception) {
                $failures[] = "{$node->name}: {$exception->getMessage()}";
            }
        }
        if ($failures === []) {
            return;
        }

        Log::warning('Cluster application volumes could not be deleted.', ['workload_uuid' => $workload->uuid, 'failures' => $failures]);
        Team::query()->find($workload->team_id)?->notify(new GeneralNotification(
            "The volumes of the deleted application '{$workload->name}' could not be deleted on every server. "
            .'They remain as orphan volumes on the server page. Error: '.implode(' ', $failures),
            success: false,
        ));
    }

    private function deleteRecords(NodeWorkload $workload, ?User $requestedBy): void
    {
        // Clusters whose network intent references the workload: ingress routes, internal names, and firewall rules.
        $clusterIds = collect($workload->hasIngressRoutes() || filled($workload->internal_dns_name) ? $workload->clusterIds() : [])
            ->merge(NodeFirewallRule::query()
                ->where('source_workload_id', $workload->id)
                ->orWhere('destination_workload_id', $workload->id)
                ->pluck('node_cluster_id'))
            ->map(fn ($id): int => (int) $id)
            ->unique()
            ->values()
            ->all();

        // EnsureNodeWorkloadDnsNames locks the cluster, then the workloads of the cluster. The delete
        // locks the workload row, and the deleted event then updates the cluster row. Locking the
        // clusters first keeps the same order, so parallel deletes and deploys do not deadlock.
        $lockedClusterIds = collect($workload->clusterIds())
            ->merge($clusterIds)
            ->merge($workload->publishedPorts()->pluck('node_cluster_id'))
            ->map(fn ($id): int => (int) $id)
            ->unique()
            ->sort()
            ->values()
            ->all();

        DB::transaction(function () use ($workload, $lockedClusterIds): void {
            NodeCluster::query()->whereKey($lockedClusterIds)->orderBy('id')->lockForUpdate()->get();
            $workload->nodes()->detach();
            NodeFirewallRule::query()
                ->where('source_workload_id', $workload->id)
                ->orWhere('destination_workload_id', $workload->id)
                ->delete();
            $workload->environment_variables()->delete();
            $workload->environment_variables_preview()->delete();
            // Revisions cascade with the workload; operations and container inventory keep their
            // history with a null workload (see the node_operations and node_containers foreign keys).
            $workload->delete();
        });

        // The placements are already detached, so the model event cannot find these clusters.
        NodeCluster::query()
            ->whereKey($clusterIds)
            ->get()
            ->each(fn (NodeCluster $cluster) => QueueNodeClusterNetworkRevision::run($cluster, $requestedBy));
    }

    /**
     * The worker stopped mid-removal: hand the in-flight removal to stale recovery like the
     * lifecycle job does, and tell the team that the application was not deleted.
     */
    public function failed(?Throwable $exception): void
    {
        $workload = NodeWorkload::query()->with('nodes')->find($this->workloadId);
        if ($workload === null || ($exception instanceof RuntimeException && $exception->getCode() === self::REPORTED_FAILURE)) {
            return;
        }
        NodeOperation::query()
            ->where('node_workload_id', $workload->id)
            ->where('command_type', 'workload.lifecycle.v1')
            ->whereIn('status', [NodeOperationStatus::QUEUED, NodeOperationStatus::DISPATCHED, NodeOperationStatus::RUNNING, NodeOperationStatus::VERIFYING])
            ->where('request->action', NodeWorkloadAction::REMOVE->value)
            ->pluck('id')
            ->each(fn (int $operationId) => (new ManageNodeWorkloadJob($operationId))->failed($exception));

        $this->reportFailure($workload, ['The deletion worker stopped before completion. '.($exception?->getMessage() ?? '')]);
    }

    /** @param list<string> $failures */
    private function reportFailure(NodeWorkload $workload, array $failures): void
    {
        Log::warning('Cluster application deletion stopped because a container could not be removed.', [
            'workload_uuid' => $workload->uuid,
            'failures' => $failures,
        ]);

        $servers = $workload->nodes->pluck('name')->unique()->implode("', '");
        Team::query()->find($workload->team_id)?->notify(new GeneralNotification(
            "Application deletion failed for '{$workload->name}'. Its container may still exist on server '{$servers}'. "
            ."You can retry the deletion or select 'Remove from Coolify only' in the deletion dialog. Error: ".implode(' ', $failures),
            success: false,
        ));
    }
}
