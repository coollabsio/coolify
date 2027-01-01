<?php

namespace App\Support;

use App\Actions\Node\CreateNodeVolume;
use App\Actions\Node\DeleteNodeVolumeCopy;
use App\Actions\Node\DeleteNodeVolumeData;
use App\Actions\Node\EditStackServiceVolumes;
use App\Actions\Node\ManageNodeVolumeBackups;
use App\Actions\Node\RemoveNodeVolume;
use App\Enums\NodeVolumeCopyState;
use App\Models\NodeVolume;
use App\Models\NodeVolumeCopy;
use App\Models\NodeWorkload;
use App\Models\User;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;

/**
 * The volumes of the Persistent Storage page of a cluster application or cluster database, for both UIs: Livewire
 * Project\ClusterApplication\Show and Sections\ClusterStorageSection (Svelte). ClusterFileMounts has the files of the
 * page. The caller authorizes: `update` to add and remove a volume, `delete` to delete data.
 */
final class ClusterStorage
{
    /**
     * @return array{volumes: list<array<string, mixed>>, retainedCopies: list<array<string, mixed>>, multipleServers: bool, stackFromGit: bool, fileMountCount: int, backupsUrl: string}
     */
    public static function data(NodeWorkload $workload): array
    {
        $own = $workload->volumes()->with(['node', 'copies.node'])->get();
        // Stack volumes (decision 0024) show the path and mode of this service and the services that share them.
        $shared = $workload->stackVolumes()->with(['node', 'copies.node', 'mountingWorkloads' => fn ($workloads) => $workloads->withoutGlobalScopes()])->get()
            ->each(fn (NodeVolume $volume) => $volume->setAttribute('mount_path', $volume->pivot->mount_path));
        $volumes = $own->concat($shared)->sortBy([['mount_path', 'asc'], ['id', 'asc']])->values();
        $backups = ManageNodeVolumeBackups::schedulesOf($workload)->where('enabled', true)->get(['uuid', 'backupable_id'])->keyBy('backupable_id');
        $routeParameters = ['project_uuid' => $workload->project->uuid, 'environment_uuid' => $workload->environment->uuid, 'workload_uuid' => $workload->uuid];

        return [
            'volumes' => $volumes->map(fn (NodeVolume $volume): array => [
                'uuid' => $volume->uuid,
                // Volume backups go to S3 only (decision 0009).
                'backupUrl' => isset($backups[$volume->id])
                    ? route('project.cluster-application.backup.show', [...$routeParameters, 'backup_uuid' => $backups[$volume->id]->uuid])
                    : null,
                'name' => $volume->name,
                'mountPath' => $volume->mount_path,
                'server' => $volume->node?->name,
                'detached' => $volume->isDetached(),
                'status' => $volume->inventoryStatus($volume->node?->freshVolumeInventory()),
                'receiving' => $volume->copies->contains('state', NodeVolumeCopyState::RECEIVING),
                'readOnly' => $volume->isStackVolume() && (bool) $volume->pivot?->read_only,
                'sharedWith' => $volume->isStackVolume()
                    ? $volume->mountingWorkloads->reject(fn (NodeWorkload $mounting): bool => $mounting->is($workload))->pluck('stack_service')->values()->all()
                    : null,
            ])->values()->all(),
            'retainedCopies' => $volumes->flatMap(fn (NodeVolume $volume) => $volume->copies
                ->where('state', NodeVolumeCopyState::RETAINED)
                ->map(fn (NodeVolumeCopy $copy): array => [
                    'uuid' => $copy->uuid,
                    'volume' => $volume->name,
                    'mountPath' => $volume->mount_path,
                    'server' => $copy->node?->name,
                    'deleteAfter' => $copy->delete_after,
                ]))->values()->all(),
            // More than one replica, also on one server: a volume has one writer.
            'multipleServers' => $workload->nodes->count() > 1,
            'stackFromGit' => (bool) ($workload->node_stack_id !== null && $workload->stack?->hasGitSource()),
            'fileMountCount' => count($workload->file_mounts ?? []) + count(EditStackServiceVolumes::files($workload)),
            'backupsUrl' => route('project.cluster-application.backups', $routeParameters),
        ];
    }

    /**
     * @return string The success message.
     *
     * @throws ValidationException for `newVolumeName` and `newVolumeMountPath`.
     */
    public static function addVolume(NodeWorkload $workload, ?string $name, ?string $mountPath, User $user): string
    {
        $validated = Validator::make(['newVolumeName' => $name, 'newVolumeMountPath' => $mountPath], [
            'newVolumeName' => CreateNodeVolume::nameRules(),
            'newVolumeMountPath' => ['required', 'string', 'max:4096'],
        ], [
            'newVolumeName.regex' => 'Use letters, numbers, spaces, dots, dashes, and underscores.',
        ])->validate();
        try {
            if ($workload->node_stack_id !== null) {
                EditStackServiceVolumes::add($workload, $validated['newVolumeName'], $validated['newVolumeMountPath'], $user);
            } else {
                CreateNodeVolume::run($workload, $validated['newVolumeName'], $validated['newVolumeMountPath']);
            }
        } catch (ValidationException $exception) {
            throw ValidationException::withMessages(collect($exception->errors())
                ->mapWithKeys(fn (array $messages, string $field): array => [$field === 'newVolumeName' ? 'newVolumeName' : 'newVolumeMountPath' => $messages[0]])
                ->all());
        }

        return $workload->node_stack_id !== null
            ? 'Volume added to the Compose file. Deploy the stack to mount it.'
            : 'Volume added. Redeploy the application to mount it.';
    }

    /**
     * @return string The success message.
     */
    public static function removeVolume(NodeWorkload $workload, string $volumeUuid, User $user): string
    {
        $volume = self::findVolume($workload, $volumeUuid);
        $outcome = $workload->node_stack_id !== null && ! $workload->stack->hasGitSource()
            ? EditStackServiceVolumes::remove($workload, $volume, $user)
            : RemoveNodeVolume::run($volume, $workload);

        return $outcome === 'deleted'
            ? 'Volume removed.'
            : 'Volume removed from the configuration. Redeploy the application to unmount it. Its data stays until you delete it.';
    }

    /**
     * @return string The success message.
     */
    public static function deleteVolumeData(NodeWorkload $workload, string $volumeUuid): string
    {
        DeleteNodeVolumeData::run(self::findVolume($workload, $volumeUuid));

        return 'Volume data deleted.';
    }

    /**
     * @return string The success message.
     */
    public static function deleteVolumeCopy(NodeWorkload $workload, string $copyUuid): string
    {
        DeleteNodeVolumeCopy::run(NodeVolumeCopy::query()
            ->where('uuid', $copyUuid)
            ->where('state', NodeVolumeCopyState::RETAINED)
            ->whereHas('volume', fn (Builder $volume) => self::ofWorkload($volume, $workload))
            ->firstOrFail());

        return 'Retained copy deleted.';
    }

    private static function findVolume(NodeWorkload $workload, string $volumeUuid): NodeVolume
    {
        return self::ofWorkload(NodeVolume::query(), $workload)->where('uuid', $volumeUuid)->firstOrFail();
    }

    /** The volumes of the workload, and the volumes of its stack that it mounts. */
    private static function ofWorkload(Builder $volumes, NodeWorkload $workload): Builder
    {
        return $volumes
            ->where(fn (Builder $query) => $query
                ->where('node_workload_id', $workload->id)
                ->orWhereHas('mounts', fn (Builder $mounts) => $mounts->where('node_workload_id', $workload->id)))
            ->where('team_id', $workload->team_id);
    }
}
