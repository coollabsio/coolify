<?php

namespace App\Jobs;

use App\Actions\Node\ApplyNodeClusterNetworkRevision;
use App\Actions\Node\Build\FetchNodeImage;
use App\Actions\Node\ClaimOperation;
use App\Actions\Node\CreateDeploymentOperation;
use App\Actions\Node\CreateLifecycleOperation;
use App\Actions\Node\CreateMoveOperation;
use App\Actions\Node\DeleteNodeVolumes;
use App\Actions\Node\EnsureNodeWorkloadAddress;
use App\Actions\Node\FetchContainers;
use App\Actions\Node\QueueNodeClusterNetworkRevision;
use App\Actions\Node\ReceiveNodeVolumes;
use App\Actions\Node\ServeNodeVolumes;
use App\Actions\Node\TransitionOperation;
use App\Enums\NodeOperationStatus;
use App\Enums\NodeVolumeCopyState;
use App\Enums\NodeWorkloadAction;
use App\Exceptions\NodeClusterNetworkNotAppliedException;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\NodeOperation;
use App\Models\NodeVolume;
use App\Models\NodeVolumeCopy;
use App\Models\NodeWorkload;
use App\Models\NodeWorkloadRevision;
use App\Models\User;
use App\Support\NodeImages;
use App\Support\NodeOperationHeartbeat;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Bus\PendingDispatch;
use Illuminate\Foundation\Queue\Queueable;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Queue\SerializesModels;
use Illuminate\Support\Carbon;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Sleep;
use RuntimeException;
use Throwable;

/**
 * Moves a workload to another Node of its cluster: make before break. A workload with ingress
 * routes or a stack first gets the firewall allow for its target address on every reachable Node,
 * and its source keeps serving until ingress and the stack DNS names learned the target.
 *
 * A workload with volumes moves break before make (decision 0007): the data is copied while the
 * source runs, the source stops, a final pass copies the changes, the volumes switch to the
 * target, and the target starts. Checkpoints in the operation result tell cleanUp() what to undo.
 */
class MoveNodeWorkloadJob implements ShouldQueue
{
    use Queueable, SerializesModels;

    /** How long the reachable Nodes may take to apply the network revision that allows the target. */
    public const NETWORK_WAIT_SECONDS = ApplyNodeClusterNetworkRevision::WAIT_SECONDS;

    /** Longest wait for a target deployment that another worker runs. */
    public const DEPLOYMENT_WAIT_SECONDS = 660;

    /**
     * How long the source keeps serving after the target became ready. The target Sentinel
     * publishes the endpoint to Corrosion at once, Corrosion replicates it to the other Nodes
     * within about a second, and each ingress renderer reads it on its next pass (every 5 s).
     */
    public const INGRESS_SETTLE_SECONDS = 10;

    /** Time kept after the target deployment for the ingress settle and the source removal. */
    public const REMOVAL_RESERVE_SECONDS = 240;

    /** A stateful move copies all data before the downtime, so its worker may run for hours. Below the Horizon worker timeout. */
    public const STATEFUL_TIMEOUT = 21600;

    /** Time kept after the copy for the stop, the network wait, the target deployment, and the source removal. */
    public const STATEFUL_RESERVE_SECONDS = 1800;

    public const TRANSFER_POLL_SECONDS = 2;

    /** How often the copy progress is written to the operation for the UI. */
    public const TRANSFER_PROGRESS_SECONDS = 10;

    /** Attempts of one copy pass. A Sentinel restart fails a running pass; the next attempt sends only what is missing. */
    public const TRANSFER_PASS_ATTEMPTS = 3;

    /** The final copy and the checksum verify after the source stops, as a multiple of the duration of the warm copy. */
    public const FINAL_AND_VERIFY_FACTOR = 1.5;

    public const RETAIN_SOURCE_DAYS = 7;

    /** How long the source may take for a clean shutdown before the final copy. Databases flush their data on stop. */
    public const SOURCE_STOP_TIMEOUT_SECONDS = 120;

    public int $tries = 1;

    /** Network wait, an inline target deployment, the ingress settle, and the source removal; below the stale operation limit. */
    public int $timeout = 1080;

    public function __construct(public int $operationId)
    {
        // A stateful move touches its operation while it copies, so the stale operation limit does not apply.
        $operation = NodeOperation::query()->with(['workload', 'revision'])->find($operationId);
        $workloadIds = $operation === null ? [] : array_filter([$operation->node_workload_id, ...$operation->groupWorkloadIds()]);
        if ($workloadIds !== [] && NodeWorkload::query()->withoutGlobalScopes()->whereKey($workloadIds)->get()->contains(fn (NodeWorkload $workload): bool => $workload->hasVolumesWithData())) {
            $this->timeout = self::STATEFUL_TIMEOUT;
        } elseif ($operation !== null && NodeImages::isLocalImage($operation->revision?->image)) {
            // The target deployment copies the local image from a peer first (decision 0030).
            $this->timeout += FetchNodeImage::MAX_SECONDS;
        }
    }

    /** Stale operation recovery leaves the move alone while this job waits in the queue. */
    protected static function newPendingDispatch($job): PendingDispatch
    {
        NodeOperationHeartbeat::queued($job->operationId);

        return new PendingDispatch($job);
    }

    public function handle(): void
    {
        $operation = NodeOperation::query()->with(['node', 'workload', 'revision'])->findOrFail($this->operationId);
        if ($operation->status->isFinal()) {
            return;
        }
        // Ends the promise of queued(): from now on the move beats or touches its operation while it works.
        NodeOperationHeartbeat::beat([$operation->id]);

        $deadline = now()->addSeconds($this->timeout - self::REMOVAL_RESERVE_SECONDS);
        try {
            $target = Node::query()
                ->where('uuid', data_get($operation->request, 'target_node_uuid'))
                ->where('team_id', $operation->node->team_id)
                ->where('node_cluster_id', $operation->node->node_cluster_id)
                ->firstOrFail();
            $recovery = self::isRecovery($operation);
            $group = self::movingGroup($operation);
            if ($group->count() !== count($operation->groupWorkloadIds()) + 1) {
                throw new RuntimeException('A service of the volume group was deleted after the move was queued. Start the move again.');
            }
            $workloads = $group->pluck('workload');
            if ($recovery) {
                // The workload may have written volume data after the move was queued.
                CreateMoveOperation::ensureRecoverable($workloads, $operation->node);
            }
            $volumes = $recovery
                ? collect()
                : CreateMoveOperation::volumesToTransfer($workloads, $operation->node, $target);
            if ($volumes->isNotEmpty() && $this->timeout < self::STATEFUL_TIMEOUT) {
                throw new RuntimeException('The '.($operation->workload?->kindLabel() ?? 'application').' got a volume after the move was queued. Start the move again.');
            }
            if (ClaimOperation::run($operation, NodeOperationStatus::DISPATCHED) === null) {
                return;
            }
            $operation = TransitionOperation::run($operation, NodeOperationStatus::RUNNING);
            if ($recovery) {
                // Recorded before the target runs, so the old container on the source is removed when it comes back.
                self::checkpoint($operation, ['fence' => 'pending']);
            }
            if ($volumes->isNotEmpty()) {
                self::checkpoint($operation, ['stateful' => true, 'volume_uuids' => $volumes->pluck('uuid')->all()]);
            }

            foreach ($workloads as $workload) {
                if (! $target->workloads()->whereKey($workload->id)->exists()) {
                    // Recorded first, so cleanup after a killed worker knows that the move owns this placement.
                    self::checkpoint($operation, [
                        'target_attached' => true,
                        'target_attached_ids' => array_values(array_unique([...(data_get($operation->refresh()->result, 'target_attached_ids') ?? []), $workload->id])),
                    ]);
                    $target->workloads()->attach($workload, ['instance' => 1]);
                }
            }
            $cluster = $target->cluster;
            $routed = $cluster !== null && $workloads->contains(fn (NodeWorkload $workload): bool => $workload->receivesClusterTraffic());
            if ($routed) {
                // Every ingress Node and every peer of its stack must reach the target address before the target serves traffic.
                // DispatchWorkloadDeployment then finds the address and queues no second revision.
                $workloads->filter(fn (NodeWorkload $workload): bool => $workload->receivesClusterTraffic())
                    ->each(fn (NodeWorkload $workload) => EnsureNodeWorkloadAddress::run($target, $workload));
                $this->waitForNetworkRevision($cluster, $operation->requestedBy);
            }
            if ($volumes->isNotEmpty()) {
                // After the network wait, which needs no data, so the downtime stays short.
                $this->copyVolumes($operation, $target, $volumes, now()->addSeconds($this->timeout - self::STATEFUL_RESERVE_SECONDS));
            }

            // The services of a volume group start in depends_on order (decision 0024).
            $deployments = [];
            foreach (self::inDeployOrder($group) as ['workload' => $workload, 'revision' => $revision]) {
                $deployment = CreateDeploymentOperation::run($target, $revision, $operation->requestedBy, partOfMove: true);
                if ($workload->id === $operation->workload->id) {
                    // At once, so the move log shows the steps of the target deploy while it runs.
                    self::checkpoint($operation, ['deployment_operation_uuid' => $deployment['operation']->uuid]);
                }
                if ($deployment['created']) {
                    // The deployment waits until the target is healthy, so the source serves until then.
                    // It keeps the move fresh, so stale operation recovery does not roll back a running move.
                    (new DeployNodeWorkloadJob($deployment['operation']->id, $deadline, $operation->id))->handle();
                }
                $deploymentOperation = $this->waitForDeployment($deployment['operation'], $deadline);
                $deployments[$workload->id] = $deploymentOperation;
                if ($deploymentOperation->status !== NodeOperationStatus::SUCCEEDED) {
                    // Also when the container started but is not healthy (decision 0007, step 8): cleanUp() starts the
                    // source again and keeps the target data, which the start may have written to, as a retained copy.
                    $name = $group->count() > 1 ? "The service {$workload->stack_service}" : 'The workload';
                    throw new RuntimeException("{$name} did not become ready on the target server. The source remains active. ".($deploymentOperation->error ?? ''));
                }
            }
            $deploymentOperation = $deployments[$operation->workload->id];
            // The target runs the workload now: cleanup keeps its placement.
            $operation->update(['result' => [...($operation->refresh()->result ?? []), 'target_ready' => true]]);
            // A published port forwards to one container (decision 0016). From now on the Nodes
            // forward it to the target, so the removal of the source container drops no connection.
            if ($cluster !== null && $workloads->contains(fn (NodeWorkload $workload): bool => $workload->publishedPorts()->exists())) {
                try {
                    ApplyNodeClusterNetworkRevision::run($cluster, $operation->requestedBy);
                } catch (Throwable $exception) {
                    report($exception);
                }
            }

            if ($routed) {
                Sleep::for(self::INGRESS_SETTLE_SECONDS)->seconds();
            }

            // An offline source gets no command: FenceRecoveredNodeWorkloads removes its container when it comes back.
            $removalOperation = null;
            foreach ($recovery ? [] : $group as ['workload' => $workload, 'revision' => $revision]) {
                $removal = CreateLifecycleOperation::run(
                    $operation->node,
                    $revision,
                    NodeWorkloadAction::REMOVE,
                    $operation->requestedBy,
                    updateDesiredState: false,
                    partOfMove: true,
                );
                (new ManageNodeWorkloadJob($removal->id))->handle();
                $removal->refresh();
                $removalOperation ??= $removal;
                if ($removal->status !== NodeOperationStatus::SUCCEEDED) {
                    if ($volumes->isEmpty()) {
                        throw new RuntimeException('The source workload could not be removed after the target became ready.');
                    }
                    // The data is on the target now, so the source placement must go anyway. The stopped
                    // container stays on the source; the START guard keeps it from running on the old copy.
                    self::checkpoint($operation, ['source_removal' => 'failed: '.mb_substr((string) $removal->error, 0, 500)]);
                }
            }

            foreach ($workloads as $workload) {
                $operation->node->workloads()->wherePivot('instance', 1)->detach($workload);
            }
            if ($operation->node->cluster !== null && $workloads->contains(fn (NodeWorkload $workload): bool => $workload->receivesClusterTraffic())) {
                // The source container IP is gone: drop its firewall allow on every Node.
                QueueNodeClusterNetworkRevision::run($operation->node->cluster, $operation->requestedBy);
            }
            if ($volumes->isNotEmpty()) {
                self::stopTransferService($operation);
            }
            $result = [
                ...($operation->refresh()->result ?? []),
                'target_node_uuid' => $target->uuid,
                'deployment_operation_uuid' => $deploymentOperation->uuid,
                'removal_operation_uuid' => $removalOperation?->uuid,
            ];
            $operation = TransitionOperation::run($operation, NodeOperationStatus::VERIFYING, result: $result);
            TransitionOperation::run($operation, NodeOperationStatus::SUCCEEDED, result: $result);
        } catch (Throwable $exception) {
            self::cleanUp($operation);
            $operation->refresh();
            if (! $operation->status->isFinal()) {
                TransitionOperation::run($operation, NodeOperationStatus::FAILED, error: mb_substr($exception->getMessage().self::rollbackSummary($operation), 0, 2000));
            }
        }
    }

    /**
     * Copies the volumes to the target and switches them there: serve on the source, warm pass,
     * stop the source, final pass, verify, switch. Each step writes a checkpoint first, so cleanUp()
     * knows what to undo after any failure.
     *
     * @param  Collection<int, NodeVolume>  $volumes
     */
    private function copyVolumes(NodeOperation $operation, Node $target, Collection $volumes, Carbon $deadline): void
    {
        $source = $operation->node;
        $names = $volumes->map(fn (NodeVolume $volume): string => $volume->podmanName())->values()->all();
        $secret = self::transferSecret($operation);

        self::checkpoint($operation, ['transfer_served' => true]);
        $service = ServeNodeVolumes::run($source, $operation->uuid, $names, (string) $target->wireguard_ip, $secret, now()->addSeconds($this->timeout));

        $required = array_sum(array_column($service['volumes'], 'used_bytes'));
        // Recorded before the check, so other moves into the same server reserve this size too.
        self::checkpoint($operation, ['transfer_bytes' => $required]);
        $available = data_get($target->fresh()?->metadata, 'disk_available_bytes');
        if (! is_numeric($available)) {
            logger()->warning('Volume move skipped the free disk check: the target server reported no free disk.', [
                'operation' => $operation->uuid,
                'target' => $target->uuid,
                'required_bytes' => $required,
            ]);
        } else {
            // The reported free disk is from the last inventory: other moves into the same server
            // that copy now do not show in it yet.
            $reserved = NodeOperation::query()
                ->where('command_type', 'workload.move.v1')
                ->whereIn('status', NodeOperation::ACTIVE_MOVE_STATUSES)
                ->whereKeyNot($operation->id)
                ->get(['id', 'request', 'result'])
                ->filter(fn (NodeOperation $other): bool => data_get($other->request, 'target_node_uuid') === $target->uuid)
                ->sum(fn (NodeOperation $other): int => (int) data_get($other->result, 'transfer_bytes', 0));
            $free = (int) $available - $reserved;
            // 10% headroom: the copy adds metadata.
            if ($free < (int) ceil($required * 1.1)) {
                throw new RuntimeException("Server {$target->name} has ".formatBytes(max(0, $free)).' of free disk'
                    .($reserved > 0 ? ' after other moves to it' : '').', but the volumes use '.formatBytes($required).'. The source remains active.');
            }
        }

        // Recorded before the first pass writes to the target, so cleanup deletes the partial data.
        DB::transaction(function () use ($operation, $volumes, $target): void {
            NodeVolume::query()->whereKey($volumes->modelKeys())->lockForUpdate()->get();
            foreach ($volumes as $volume) {
                NodeVolumeCopy::query()->updateOrCreate(
                    ['node_volume_id' => $volume->id, 'node_id' => $target->id, 'podman_name' => null],
                    ['state' => NodeVolumeCopyState::RECEIVING, 'delete_after' => null],
                );
            }
            self::checkpoint($operation, ['receive_started' => true]);
        });
        $warmStartedAt = now();
        $this->runPass($operation, $target, 'warm', $service, $secret, $names, $deadline);
        // The verify pass reads every byte on both servers, at about the speed of the warm copy, and
        // the final pass copies the changes since. Fail now, while the source still runs, when they cannot fit.
        $warmSeconds = (int) ceil($warmStartedAt->diffInSeconds(now(), true));
        $neededSeconds = (int) ceil($warmSeconds * self::FINAL_AND_VERIFY_FACTOR) + 60;
        if (now()->addSeconds($neededSeconds)->gt($deadline)) {
            throw new RuntimeException('The warm copy of the volumes took '.$warmSeconds.' seconds, so the final copy and the check would not finish before the timeout of the move. The source remains active.');
        }

        // Downtime starts. A fresh inventory decides whether a container runs; a stale one could miss writes.
        // Every service of a volume group stops, so nothing writes a shared volume during the final pass.
        FetchContainers::run($source);
        foreach (self::movingGroup($operation) as ['workload' => $workload, 'revision' => $revision]) {
            $running = $source->containers()
                ->where('node_workload_id', $workload->id)
                ->where('is_managed', true)
                ->whereNotIn('state', ['exited', 'stopped', 'created', 'configured', 'dead'])
                ->exists();
            if (! $running) {
                continue;
            }
            self::checkpoint($operation, [
                'source_stopped' => true,
                'source_stopped_ids' => array_values(array_unique([...(data_get($operation->refresh()->result, 'source_stopped_ids') ?? []), $workload->id])),
            ]);
            $stop = CreateLifecycleOperation::run($source, $revision, NodeWorkloadAction::STOP, $operation->requestedBy, updateDesiredState: false, partOfMove: true, stopTimeoutSeconds: self::SOURCE_STOP_TIMEOUT_SECONDS);
            (new ManageNodeWorkloadJob($stop->id))->handle();
            if ($stop->refresh()->status !== NodeOperationStatus::SUCCEEDED) {
                throw new RuntimeException('The source workload could not be stopped for the final copy. '.($stop->error ?? ''));
            }
        }

        $this->runPass($operation, $target, 'final', $service, $secret, $names, $deadline);
        // Compares every file by checksum while the source is still stopped, so the switch happens only to an exact copy.
        $this->runPass($operation, $target, 'verify', $service, $secret, $names, $deadline);

        DB::transaction(function () use ($operation, $volumes, $source, $target): void {
            $locked = NodeVolume::query()->whereKey($volumes->modelKeys())->lockForUpdate()->get();
            $changed = $locked->first(fn (NodeVolume $volume): bool => $volume->node_id !== $source->id);
            if ($changed !== null || $locked->count() !== $volumes->count()) {
                throw new RuntimeException('A volume changed during the move. The source starts again.');
            }
            NodeVolume::query()->whereKey($locked->modelKeys())->update(['node_id' => $target->id]);
            NodeVolumeCopy::query()->whereIn('node_volume_id', $locked->modelKeys())->whereNull('podman_name')->where('node_id', $target->id)->delete();
            foreach ($locked as $volume) {
                NodeVolumeCopy::query()->updateOrCreate(
                    ['node_volume_id' => $volume->id, 'node_id' => $source->id, 'podman_name' => null],
                    ['state' => NodeVolumeCopyState::RETAINED, 'delete_after' => now()->addDays(self::RETAIN_SOURCE_DAYS)],
                );
            }
            self::checkpoint($operation, ['switched' => true]);
        });
    }

    /**
     * Runs one copy pass on the target and polls it. Every poll touches the operation, so stale
     * operation recovery does not take over a long copy.
     *
     * @param  'warm'|'final'|'verify'  $pass
     * @param  array{address: string, port: int}  $service
     * @param  list<string>  $names
     */
    private function runPass(NodeOperation $operation, Node $target, string $pass, array $service, string $secret, array $names, Carbon $deadline): void
    {
        $attempt = 1;
        $connectionErrors = 0;
        $progressWrittenAt = null;
        while (true) {
            if (now()->gte($deadline)) {
                throw new RuntimeException("The {$pass} copy of the volumes did not finish in time.");
            }
            try {
                $state = ReceiveNodeVolumes::run($target, $operation->uuid, $pass, $service['address'], $service['port'], $secret, $names);
                $connectionErrors = 0;
            } catch (ConnectionException $exception) {
                if (++$connectionErrors >= 5) {
                    throw $exception;
                }
                Sleep::for(self::TRANSFER_POLL_SECONDS)->seconds();

                continue;
            }
            $operation->touch();
            if ($state['state'] !== 'running' || $progressWrittenAt === null || $progressWrittenAt->lte(now()->subSeconds(self::TRANSFER_PROGRESS_SECONDS))) {
                // One entry per pass, so the final pass does not hide the size of the warm copy.
                self::checkpoint($operation, ['transfers' => [
                    ...(data_get($operation->result, 'transfers') ?? []),
                    $pass => [
                        'state' => $state['state'],
                        'bytes_done' => $state['bytes_done'],
                        'bytes_total' => $state['bytes_total'],
                        'attempt' => $attempt,
                    ],
                ]]);
                $progressWrittenAt = now();
            }
            if ($state['state'] === 'succeeded') {
                return;
            }
            if ($state['state'] === 'failed') {
                // A difference does not go away when the check runs again.
                if ($pass === 'verify') {
                    throw new RuntimeException('The copy of the volumes does not match the source: '.($state['error'] !== '' ? $state['error'] : 'Sentinel reported no reason.'));
                }
                if ($attempt >= self::TRANSFER_PASS_ATTEMPTS) {
                    throw new RuntimeException("The {$pass} copy of the volumes failed: ".($state['error'] !== '' ? $state['error'] : 'Sentinel reported no reason.'));
                }
                // The next identical call starts the pass again.
                $attempt++;
            }
            Sleep::for(self::TRANSFER_POLL_SECONDS)->seconds();
        }
    }

    /**
     * Undoes a failed move from its checkpoints. Runs from the job, `failed()`, and stale operation
     * recovery. A move without volumes only releases the target. A stateful move that did not
     * reach the target deployment rolls back: target container removed, volumes back on the
     * source, target data deleted (or kept as a retained copy when a service already started
     * on the target), source started. With `$queue`, the stateful rollback runs in
     * CleanUpNodeWorkloadMoveJob, which also fails the operation at the end; the operation stays
     * active until then, so the reconciler does not act on half-moved volumes.
     */
    public static function cleanUp(NodeOperation $operation, bool $queue = false): void
    {
        $operation->refresh();
        if (! data_get($operation->result, 'stateful')) {
            self::releaseTarget($operation);

            return;
        }
        if ($queue) {
            CleanUpNodeWorkloadMoveJob::dispatch($operation->id);

            return;
        }
        if (data_get($operation->result, 'cleaned_up')) {
            return;
        }
        self::stopTransferService($operation);
        if (data_get($operation->refresh()->result, 'target_ready')) {
            // The target runs on the data already: nothing to roll back. The source placement goes,
            // so no reconciler starts the old container on the retained copy.
            $detached = self::movingGroup($operation)->pluck('workload')
                ->filter(fn (NodeWorkload $workload): bool => $operation->node->workloads()->wherePivot('instance', 1)->detach($workload) > 0);
            if ($operation->node->cluster !== null && $detached->contains(fn (NodeWorkload $workload): bool => $workload->receivesClusterTraffic())) {
                QueueNodeClusterNetworkRevision::run($operation->node->cluster, $operation->requestedBy);
            }
            self::checkpoint($operation, ['cleaned_up' => true]);

            return;
        }

        $result = $operation->result ?? [];
        $source = $operation->node;
        $target = Node::query()
            ->where('uuid', data_get($operation->request, 'target_node_uuid'))
            ->where('team_id', $source->team_id)
            ->first();
        $group = self::movingGroup($operation);
        $volumeIds = NodeVolume::query()
            ->where('team_id', $source->team_id)
            ->whereIn('uuid', data_get($result, 'volume_uuids', []))
            ->pluck('id')
            ->all();
        $names = array_map(fn (string $uuid): string => NodeVolume::PODMAN_PREFIX.$uuid, data_get($result, 'volume_uuids', []));
        $notes = [];

        // 1. The target container must be gone before its volumes can be deleted.
        $targetClean = true;
        $removedAny = false;
        foreach ($group as ['workload' => $workload, 'revision' => $revision]) {
            if ($target === null || ! data_get($result, 'target_attached') || ! self::targetDeployed($operation, $target, $workload)
                || ! $target->workloads()->whereKey($workload->id)->exists()) {
                continue;
            }
            $removedAny = true;
            try {
                $removal = CreateLifecycleOperation::run($target, $revision, NodeWorkloadAction::REMOVE, $operation->requestedBy, updateDesiredState: false, partOfMove: true);
                (new ManageNodeWorkloadJob($removal->id))->handle();
                $removed = $removal->refresh()->status === NodeOperationStatus::SUCCEEDED;
                $note = $removed ? 'removed' : 'failed: '.mb_substr((string) $removal->error, 0, 500);
            } catch (Throwable $exception) {
                $removed = false;
                $note = 'failed: '.mb_substr($exception->getMessage(), 0, 500);
            }
            $targetClean = $targetClean && $removed;
            $notes['target_removal'] = $group->count() > 1 ? [...(array) ($notes['target_removal'] ?? []), $workload->uuid => $note] : $note;
        }
        if ($removedAny) {
            self::checkpoint($operation, ['target_removed' => $targetClean]);
        }

        // 2. The source is the authority again.
        if (data_get($result, 'switched') && $target !== null) {
            DB::transaction(function () use ($operation, $volumeIds, $source, $target): void {
                NodeVolume::query()->whereKey($volumeIds)->lockForUpdate()->get();
                NodeVolume::query()->whereKey($volumeIds)->where('node_id', $target->id)->update(['node_id' => $source->id]);
                NodeVolumeCopy::query()->whereIn('node_volume_id', $volumeIds)->whereNull('podman_name')->where('node_id', $source->id)->delete();
                foreach ($volumeIds as $volumeId) {
                    NodeVolumeCopy::query()->updateOrCreate(
                        ['node_volume_id' => $volumeId, 'node_id' => $target->id, 'podman_name' => null],
                        ['state' => NodeVolumeCopyState::RECEIVING, 'delete_after' => null],
                    );
                }
                self::checkpoint($operation, ['switched_back' => true]);
            });
        }

        // 3. Delete the partial target data. When that is not possible now, the copies become
        // retained copies that expire at once, so the hourly cleanup deletes them later. When a
        // service of the group already started on the target, it may have written to the
        // volumes: the target data stays as a retained copy for the normal retention.
        if ($target !== null && data_get($result, 'receive_started')) {
            $copies = NodeVolumeCopy::query()->whereIn('node_volume_id', $volumeIds)->whereNull('podman_name')->where('node_id', $target->id)->where('state', NodeVolumeCopyState::RECEIVING);
            if (self::targetStarted($operation, $target, $group)) {
                // Marked, so a later move to this server does not overwrite it (CreateMoveOperation::volumesToTransfer).
                $copies->update(['state' => NodeVolumeCopyState::RETAINED, 'delete_after' => now()->addDays(self::RETAIN_SOURCE_DAYS), 'kept_from_failed_move' => true]);
                $notes['target_volumes'] = 'retained';
            } else {
                try {
                    if (! $targetClean) {
                        throw new RuntimeException('the target container was not removed');
                    }
                    DeleteNodeVolumes::run($target, $names);
                    $copies->delete();
                    $notes['target_volumes'] = 'deleted';
                } catch (Throwable $exception) {
                    $copies->update(['state' => NodeVolumeCopyState::RETAINED, 'delete_after' => now()]);
                    $notes['target_volumes'] = 'kept for the hourly cleanup: '.mb_substr($exception->getMessage(), 0, 500);
                }
            }
        }

        // 4. Start the source again if the move stopped it.
        $stoppedIds = data_get($result, 'source_stopped_ids') ?? (data_get($result, 'source_stopped') ? [$operation->node_workload_id] : []);
        foreach (self::inDeployOrder($group) as ['workload' => $workload, 'revision' => $revision]) {
            if (! in_array($workload->id, $stoppedIds, true)) {
                continue;
            }
            try {
                $start = CreateLifecycleOperation::run($source, $revision, NodeWorkloadAction::START, $operation->requestedBy, updateDesiredState: false, partOfMove: true);
                (new ManageNodeWorkloadJob($start->id))->handle();
                $state = $start->refresh()->status->value;
            } catch (Throwable $exception) {
                $state = 'failed: '.mb_substr($exception->getMessage(), 0, 500);
            }
            // The first service that did not start is the summary of the group.
            if (($notes['source_start'] ?? 'succeeded') === 'succeeded') {
                $notes['source_start'] = $state;
            }
        }

        self::checkpoint($operation, ['rollback' => $notes]);
        self::releaseTarget($operation);
        self::checkpoint($operation, ['cleaned_up' => true]);
    }

    /**
     * Whether the move is a recovery from an offline server (decision 0014). A recovery has no
     * volume data to copy, and the old container is removed when the server comes back.
     */
    public static function isRecovery(NodeOperation $operation): bool
    {
        return data_get($operation->request, 'recovery') !== null;
    }

    /** The text that a failed stateful move adds to its error after cleanUp(). */
    public static function rollbackSummary(NodeOperation $operation): string
    {
        $result = $operation->refresh()->result ?? [];
        if (! data_get($result, 'stateful') || data_get($result, 'target_ready')) {
            return '';
        }
        $kind = $operation->workload?->kindLabel() ?? 'application';
        $targetName = Node::query()->where('uuid', data_get($operation->request, 'target_node_uuid'))->value('name');
        $retained = data_get($result, 'rollback.target_volumes') === 'retained'
            ? ' The data on server '.($targetName ?? 'of the target')
                .' may contain writes from the start there, so it is kept as a retained copy for '.self::RETAIN_SOURCE_DAYS.' days (Storage > Retained copies).'
                .' Delete it there before you move the '.$kind.' to '.($targetName ?? 'that server').' again.'
            : '';

        return match (true) {
            str_starts_with((string) data_get($result, 'rollback.source_start', 'succeeded'), 'failed') => ' The volumes stay on the source server, but the '.$kind.' could not be started there. Start it again.',
            (bool) data_get($result, 'source_stopped') => ' The volumes stay on the source server, and the '.$kind.' was started there again.',
            default => ' The volumes stay on the source server.',
        }.$retained;
    }

    /**
     * The one-time rsync secret of a transfer. It is derived from the operation, so a retry or the
     * cleanup gets the same value without storing it.
     */
    public static function transferSecret(NodeOperation $operation): string
    {
        return substr(hash_hmac('sha256', $operation->uuid, (string) config('app.key')), 0, 64);
    }

    private static function stopTransferService(NodeOperation $operation): void
    {
        if (! data_get($operation->refresh()->result, 'transfer_served') || data_get($operation->result, 'transfer_stopped')) {
            return;
        }
        try {
            ServeNodeVolumes::make()->stop($operation->node, $operation->uuid);
            self::checkpoint($operation, ['transfer_stopped' => true]);
        } catch (Throwable $exception) {
            // Sentinel also stops the service at its expiry and when it starts.
            self::checkpoint($operation, ['transfer_stop' => 'failed: '.mb_substr($exception->getMessage(), 0, 500)]);
        }
    }

    /** @param array<string, mixed> $values */
    private static function checkpoint(NodeOperation $operation, array $values): void
    {
        $operation->update(['result' => [...($operation->refresh()->result ?? []), ...$values]]);
    }

    /**
     * Publishes a network revision and waits until every Node that it was queued for applied it,
     * up to the ingress step. Nodes that go offline meanwhile are no longer waited for.
     */
    private function waitForNetworkRevision(NodeCluster $cluster, ?User $user): void
    {
        try {
            ApplyNodeClusterNetworkRevision::run($cluster, $user);
        } catch (NodeClusterNetworkNotAppliedException $exception) {
            $failed = $exception->failedNode;
            throw new RuntimeException($failed !== null
                ? "Server {$failed->name} could not apply the network for the target: {$failed->network_error} The source remains active."
                : 'The cluster network did not allow the target within '.self::NETWORK_WAIT_SECONDS.' seconds. Waiting for: '
                    .implode(', ', $exception->pendingNames).'. The source remains active.');
        }
    }

    /**
     * Waits for a target deployment that another worker runs, for example a deploy that was
     * already active on the target. An uncertain deployment has no worker left, so the wait
     * ends at once; otherwise it ends at the deadline, before the job timeout.
     */
    private function waitForDeployment(NodeOperation $deployment, Carbon $deadline): NodeOperation
    {
        for ($poll = 0; $poll < self::DEPLOYMENT_WAIT_SECONDS && now()->lt($deadline); $poll++) {
            $deployment->refresh();
            if (! $deployment->status->isActive()) {
                return $deployment;
            }
            Sleep::for(1)->second();
        }

        return $deployment->refresh();
    }

    /**
     * Detaches the target placement that the move attached before the target became ready, so
     * the reconciler does not deploy the workload on both servers. A container that the move
     * already deployed there gets a REMOVE first. Runs from the job, `failed()`, and stale
     * operation recovery.
     */
    public static function releaseTarget(NodeOperation $operation): void
    {
        $operation->refresh();
        if (! data_get($operation->result, 'target_attached') || data_get($operation->result, 'target_ready') || $operation->workload === null) {
            return;
        }
        $target = Node::query()
            ->where('uuid', data_get($operation->request, 'target_node_uuid'))
            ->where('team_id', $operation->node->team_id)
            ->first();
        if ($target === null) {
            return;
        }
        $attached = data_get($operation->result, 'target_attached_ids') ?? [$operation->workload->id];
        $released = false;
        foreach (self::movingGroup($operation) as ['workload' => $workload, 'revision' => $revision]) {
            if (! in_array($workload->id, $attached, true)) {
                continue;
            }
            if (! data_get($operation->result, 'target_removed') && $target->workloads()->whereKey($workload->id)->exists()) {
                self::queueTargetRemoval($operation, $target, $workload, $revision);
            }
            if ($target->workloads()->wherePivot('instance', 1)->detach($workload) > 0 && $workload->receivesClusterTraffic()) {
                $released = true;
            }
        }
        if ($released && $target->cluster !== null) {
            // Withdraw the firewall allow for the address that the target no longer uses.
            QueueNodeClusterNetworkRevision::run($target->cluster, $operation->requestedBy);
        }
    }

    /**
     * Queues a REMOVE of the target container while the target is still assigned, because
     * CreateLifecycleOperation needs the assignment and no reconciler manages the container
     * after the detach. The lifecycle job sends the command with the container name, so it
     * still runs after the detach. When the Node is offline or rejects the operation, the
     * target is detached anyway and the outcome is recorded on the move.
     */
    private static function queueTargetRemoval(NodeOperation $operation, Node $target, NodeWorkload $workload, ?NodeWorkloadRevision $revision): void
    {
        if (! self::targetDeployed($operation, $target, $workload) || $revision === null) {
            return;
        }

        $outcome = ['target_removal' => 'skipped: the target server is offline'];
        if ($target->is_usable && $target->hasRecentFluxHeartbeat()) {
            try {
                $removal = CreateLifecycleOperation::run(
                    $target,
                    $revision,
                    NodeWorkloadAction::REMOVE,
                    $operation->requestedBy,
                    updateDesiredState: false,
                    partOfMove: true,
                );
                ManageNodeWorkloadJob::dispatch($removal->id);
                $outcome = ['target_removal' => 'queued', 'target_removal_operation_uuid' => $removal->uuid];
            } catch (Throwable $exception) {
                $outcome = ['target_removal' => 'failed: '.mb_substr($exception->getMessage(), 0, 500)];
            }
        }
        $operation->update(['result' => [...($operation->refresh()->result ?? []), ...$outcome]]);
    }

    /**
     * Whether a service of the group started on the target during the move, so it may have
     * written to the volumes there: the same check as the deploy loop of handle().
     *
     * @param  Collection<int, array{workload: NodeWorkload, revision: ?NodeWorkloadRevision}>  $group
     */
    private static function targetStarted(NodeOperation $operation, Node $target, Collection $group): bool
    {
        return NodeOperation::query()
            ->where('node_id', $target->id)
            ->whereIn('node_workload_id', $group->pluck('workload.id')->all())
            ->where('command_type', 'workload.deploy.v1')
            ->where('created_at', '>=', $operation->created_at)
            ->get(['id', 'status', 'result'])
            ->contains(fn (NodeOperation $deployment): bool => $deployment->status === NodeOperationStatus::SUCCEEDED
                || in_array(data_get($deployment->result, 'verification.state'), ['running', 'exited'], true));
    }

    /** Whether the move may have created a target container: a deploy since the move started, or a container in the inventory. */
    private static function targetDeployed(NodeOperation $operation, Node $target, NodeWorkload $workload): bool
    {
        return NodeOperation::query()
            ->where('node_id', $target->id)
            ->where('node_workload_id', $workload->id)
            ->where('command_type', 'workload.deploy.v1')
            ->where('created_at', '>=', $operation->created_at)
            ->exists()
            || $target->containers()->where('node_workload_id', $workload->id)->where('is_managed', true)->exists();
    }

    /**
     * The workloads that the move moves, each with the revision that it deploys on the target:
     * the workload of the operation first, then the other services of its volume group
     * (decision 0024). A deleted service is left out.
     *
     * @return Collection<int, array{workload: NodeWorkload, revision: ?NodeWorkloadRevision}>
     */
    public static function movingGroup(NodeOperation $operation): Collection
    {
        $operation->loadMissing(['workload', 'revision', 'node']);
        $group = collect($operation->workload === null ? [] : [['workload' => $operation->workload, 'revision' => $operation->revision]]);
        foreach ((array) data_get($operation->request, 'group', []) as $member) {
            $workload = NodeWorkload::query()->withoutGlobalScopes()->where('team_id', $operation->node->team_id)->find((int) data_get($member, 'workload_id'));
            if ($workload !== null) {
                $group->push(['workload' => $workload, 'revision' => $workload->revisions()->whereKey((int) data_get($member, 'revision_id'))->first()]);
            }
        }

        return $group->values();
    }

    /**
     * The members of a volume group in the `depends_on` order of their stack, so a service starts
     * after the services that it waits for.
     *
     * @param  Collection<int, array{workload: NodeWorkload, revision: ?NodeWorkloadRevision}>  $group
     * @return Collection<int, array{workload: NodeWorkload, revision: ?NodeWorkloadRevision}>
     */
    public static function inDeployOrder(Collection $group): Collection
    {
        $stack = $group->count() > 1 ? $group->first()['workload']->stack()->withoutGlobalScopes()->first() : null;
        if ($stack === null) {
            return $group;
        }
        try {
            $order = array_flip($stack->deployOrder());
        } catch (RuntimeException) {
            return $group;
        }

        return $group->sortBy(fn (array $member): int => $order[$member['workload']->stack_service] ?? PHP_INT_MAX)->values();
    }

    public function failed(?Throwable $exception): void
    {
        $operation = NodeOperation::query()->find($this->operationId);
        if ($operation === null) {
            return;
        }
        if (data_get($operation->result, 'stateful') && ! $operation->status->isFinal()) {
            // The rollback runs in its own worker and fails the operation when it is done.
            self::cleanUp($operation, queue: true);

            return;
        }
        self::cleanUp($operation);
        if (! $operation->refresh()->status->isFinal()) {
            TransitionOperation::run($operation, NodeOperationStatus::FAILED, error: 'The workload move worker stopped before completion.');
        }
    }
}
