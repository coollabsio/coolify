<?php

namespace App\Actions\Node;

use App\Actions\Node\Build\FetchNodeImage;
use App\Enums\NodeVolumeCopyState;
use App\Models\Node;
use App\Models\NodeOperation;
use App\Models\NodeVolume;
use App\Models\NodeVolumeCopy;
use App\Models\NodeWorkload;
use App\Models\NodeWorkloadRevision;
use App\Models\User;
use App\Services\NodeStack\NodeStackCompose;
use App\Support\ContainerIsolation;
use App\Support\CpuArchitecture;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;

class CreateMoveOperation
{
    use AsAction;

    /**
     * A move takes instance 1 of the workload from the source. With more instances on the source,
     * the user changes the replicas or the selection instead (decision 0042).
     */
    public static function ensureOneInstance(NodeWorkload $workload, Node $source): void
    {
        if ($workload->nodes()->whereKey($source->id)->count() > 1) {
            throw new RuntimeException("Server {$source->name} runs more than one replica of this {$workload->kindLabel()}, so it cannot move. Change the replicas or the selection instead.");
        }
    }

    /**
     * @param  bool  $recovery  A recovery move from an offline server (decision 0014): nothing runs on the source, and the
     *                          source container is removed when the server comes back. Only a workload without volume data
     *                          can recover, because Coolify never restores data from a backup.
     */
    public function handle(Node $source, Node $target, NodeWorkloadRevision $revision, ?User $requestedBy = null, bool $recovery = false): NodeOperation
    {
        $source->refresh();
        $target->refresh();
        $source->ensureCapability('workload.lifecycle.v1');
        $target->ensureCapability('workload.deploy.v1');
        if ($source->id !== $target->id && $recovery !== NotifyNodeReachability::isOffline($source)) {
            throw new RuntimeException($recovery
                ? "Server {$source->name} is online again. Move the {$revision->workload->kindLabel()} normally, so that Coolify copies its current data."
                : "Server {$source->name} is offline. Move the {$revision->workload->kindLabel()} from its page.");
        }

        return DB::transaction(function () use ($source, $target, $revision, $requestedBy, $recovery): NodeOperation {
            if ($source->id === $target->id
                || $source->team_id !== $target->team_id
                || $source->node_cluster_id === null
                || $source->node_cluster_id !== $target->node_cluster_id
                || ! $target->role->runsWorkloads()) {
                throw new RuntimeException('Select another server in the same mesh.');
            }

            $workload = NodeWorkload::query()
                ->whereKey($revision->node_workload_id)
                ->where('team_id', $source->team_id)
                ->whereHas('nodes', fn ($nodes) => $nodes->whereKey($source->id))
                ->lockForUpdate()
                ->firstOrFail();
            $revision = NodeWorkloadRevision::query()
                ->whereKey($revision->id)
                ->where('node_workload_id', $workload->id)
                ->firstOrFail();
            self::ensureOneInstance($workload, $source);
            // The services that share stack volumes with this one move with it (decision 0024).
            $group = self::group($workload, $source, $revision);
            foreach ($group as $member) {
                // The target deployment copies a local image from the source (decision 0030). A restore
                // on the same server keeps it.
                $reason = FetchNodeImage::moveBlockedReason($source, $target, $member['revision'], $recovery);
                if ($reason !== null) {
                    $name = $group->count() > 1 ? "The service {$member['workload']->stack_service}" : 'This '.$member['workload']->kindLabel();
                    throw new RuntimeException("{$name} cannot move. {$reason}");
                }
                if ($member['revision']->mountsContainerSocket()) {
                    // The move deploys the socket on the target server.
                    NodeStackCompose::ensureMayMountContainerSocket($requestedBy, (int) $workload->team_id, $group->count() > 1 ? "The service {$member['workload']->stack_service}" : 'This '.$member['workload']->kindLabel());
                }
                // The move deploys the isolation options of the team-admin tier on the target server (decisions 0032 and 0036).
                ContainerIsolation::ensureMayUseAdminTier($requestedBy, (int) $workload->team_id, (array) data_get($member['revision']->configuration, 'runtime_options', []), $member['workload']->stack_service !== null ? "The service {$member['workload']->stack_service}" : 'This '.$member['workload']->kindLabel());
                $mismatch = CpuArchitecture::mismatch($target, ReadImageArchitectures::forRevision($member['revision']));
                if ($mismatch !== null) {
                    throw new RuntimeException(($group->count() > 1 ? "The service {$member['workload']->stack_service} cannot move. " : '').$mismatch.' Select a server with one of these architectures.');
                }
            }
            if (NodeOperation::movingWorkloadIds($group->pluck('workload.id')->all()) !== []) {
                throw new RuntimeException($group->count() > 1 ? 'A service of this volume group already has an active move.' : 'This workload already has an active move.');
            }
            $workloads = $group->pluck('workload');
            if ($recovery) {
                self::ensureRecoverable($workloads, $source);
            } else {
                $volumes = self::volumesToTransfer($workloads, $source, $target);
                // A backup with Stop during backup starts the source container again after it reads the volume.
                if (NodeVolume::idsWithRunningBackup($volumes->modelKeys()) !== []) {
                    throw new RuntimeException('A backup of a volume of this '.$workload->kindLabel().' runs now. Move it after the backup finishes.');
                }
            }
            $members = $group->slice(1)->map(fn (array $member): array => [
                'workload_id' => $member['workload']->id,
                'workload_uuid' => $member['workload']->uuid,
                'revision_id' => $member['revision']->id,
            ])->values()->all();

            return CreateOperation::run(
                $source,
                'workload.move.v1',
                "move:{$source->uuid}:{$target->uuid}:{$workload->uuid}:".Str::uuid(),
                $workload,
                $revision,
                [
                    'revision_uuid' => $revision->uuid,
                    'target_node_uuid' => $target->uuid,
                    ...($recovery ? ['recovery' => true] : []),
                    ...($members === [] ? [] : ['group' => $members]),
                ],
                $requestedBy,
            );
        });
    }

    /**
     * The workload and the other services of its volume group (decision 0024), each with the
     * revision that the move deploys on the target: its latest one. The workload is first. Every
     * service of the group must run on the source, because its stack volumes are there.
     *
     * @return Collection<int, array{workload: NodeWorkload, revision: NodeWorkloadRevision}>
     */
    public static function group(NodeWorkload $workload, Node $source, ?NodeWorkloadRevision $revision = null): Collection
    {
        $members = $workload->volumeGroup();
        if ($members->count() > 1) {
            NodeWorkload::query()->withoutGlobalScopes()->whereKey($members->pluck('id')->all())->lockForUpdate()->get();
        }

        return $members->map(function (NodeWorkload $member) use ($workload, $source, $revision): array {
            if ($member->is($workload)) {
                return ['workload' => $workload, 'revision' => $revision ?? $workload->revisions()->latest('id')->firstOrFail()];
            }
            if (! $member->nodes()->whereKey($source->id)->exists()) {
                throw new RuntimeException("The service {$member->stack_service} shares a volume with {$workload->stack_service}, but it does not run on {$source->name}. Deploy it there first.");
            }
            $memberRevision = $member->revisions()->latest('id')->first();
            if ($memberRevision === null) {
                throw new RuntimeException("Deploy the service {$member->stack_service} first. It shares a volume with {$workload->stack_service}, so it moves with it.");
            }

            return ['workload' => $member, 'revision' => $memberRevision];
        })->values();
    }

    /**
     * The volumes that a stateful move copies from the source: every volume with data on the
     * source of every workload that moves. Throws when a volume is on another Node or a Node
     * cannot take part in the copy.
     *
     * @param  NodeWorkload|Collection<int, NodeWorkload>  $workloads
     * @return Collection<int, NodeVolume>
     */
    public static function volumesToTransfer(NodeWorkload|Collection $workloads, Node $source, Node $target): Collection
    {
        $volumes = self::volumesOn($workloads, $source);
        if ($volumes->isEmpty()) {
            return $volumes;
        }
        foreach (['volume.serve.v1', 'volume.delete.v1', 'volume.transfer.v1', 'workload.stop_timeout.v1'] as $capability) {
            $source->ensureReportedCapability($capability);
        }
        foreach (['volume.receive.v1', 'volume.mounts.v1', 'volume.delete.v1', 'volume.transfer.v1', 'volume.verify.v1'] as $capability) {
            $target->ensureReportedCapability($capability);
        }
        if (blank($target->wireguard_ip)) {
            throw new RuntimeException("Server {$target->name} has no mesh address yet. Wait until the cluster network is ready.");
        }
        // The copy reuses the data on the target and deletes what the source does not have. A retained
        // source copy of an earlier move may be reused, but the data of a failed move may hold writes that exist nowhere else.
        $kept = NodeVolumeCopy::query()
            ->whereIn('node_volume_id', $volumes->modelKeys())
            ->where('node_id', $target->id)
            ->whereNull('podman_name')
            ->where('state', NodeVolumeCopyState::RETAINED)
            ->where('kept_from_failed_move', true)
            ->with('volume')
            ->first();
        if ($kept !== null) {
            throw new RuntimeException("Server {$target->name} has a retained copy of the volume {$kept->volume->name} from a failed move, which may contain writes made there. "
                ."A move to {$target->name} would overwrite it. Save the data that you need from it, then delete the copy in Storage > Retained copies.");
        }

        return $volumes;
    }

    /**
     * Throws when a workload of a recovery move has volume data. The only current copy of the data
     * is on the offline server, and Coolify never restores data from a backup (decision 0014):
     * the workload waits until the server comes back.
     *
     * @param  NodeWorkload|Collection<int, NodeWorkload>  $workloads
     */
    public static function ensureRecoverable(NodeWorkload|Collection $workloads, Node $source): void
    {
        if (self::volumesOn($workloads, $source)->isEmpty()) {
            return;
        }
        $kind = self::workloads($workloads)->first()?->kindLabel() ?? 'application';

        throw new RuntimeException("This {$kind} has volume data on server {$source->name}, which is offline. Coolify does not restore data from backups, so the {$kind} cannot move until {$source->name} is back online.");
    }

    /**
     * Every volume with data of the workloads, each once. Throws when one is on another server than the source.
     *
     * @param  NodeWorkload|Collection<int, NodeWorkload>  $workloads
     * @return Collection<int, NodeVolume>
     */
    public static function volumesOn(NodeWorkload|Collection $workloads, Node $source): Collection
    {
        $ids = self::workloads($workloads)->flatMap(fn (NodeWorkload $workload) => $workload->allVolumes()->modelKeys())->unique()->all();
        $volumes = NodeVolume::query()->whereKey($ids)->whereNotNull('node_id')->with('node')->orderBy('id')->get();
        $elsewhere = $volumes->first(fn (NodeVolume $volume): bool => $volume->node_id !== $source->id);
        if ($elsewhere !== null) {
            throw new RuntimeException("The volume {$elsewhere->name} is on server ".($elsewhere->node?->name ?? 'another server').", not on {$source->name}.");
        }

        return $volumes;
    }

    /**
     * @param  NodeWorkload|Collection<int, NodeWorkload>  $workloads
     * @return Collection<int, NodeWorkload>
     */
    private static function workloads(NodeWorkload|Collection $workloads): Collection
    {
        return $workloads instanceof NodeWorkload ? collect([$workloads]) : $workloads->values();
    }
}
