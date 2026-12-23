<?php

namespace App\Actions\VolumeBackup;

use App\Models\ScheduledVolumeBackup;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Cleanup failed" and "Cleanup deleted" of the executions of a storage backup schedule: deletes execution records
 * only, never archives, and skips records with a pending recovery or S3 cleanup. Livewire
 * Project\Shared\Storages\VolumeBackups and the Svelte backup pages use it. The caller authorizes `delete` on the
 * resource.
 */
class CleanupVolumeBackupExecutions
{
    use AsAction;

    /**
     * Deletes the failed executions without an archive left. Returns how many it deleted.
     */
    public function handle(?ScheduledVolumeBackup $backup): int
    {
        return $backup?->executions()
            ->where('status', 'failed')
            ->where('stop_recovery_pending', false)
            ->where('s3_cleanup_pending', false)
            ->where(fn ($query) => $query
                ->whereNull('filename')
                ->orWhere('local_storage_deleted', true))
            ->delete() ?? 0;
    }

    /**
     * Deletes the executions whose local and S3 archives are gone. Returns how many it deleted.
     */
    public static function deleted(?ScheduledVolumeBackup $backup): int
    {
        return $backup?->executions()
            ->where('local_storage_deleted', true)
            ->where('stop_recovery_pending', false)
            ->where('s3_cleanup_pending', false)
            ->where(fn ($query) => $query
                ->where('s3_storage_deleted', true)
                ->orWhereNull('s3_uploaded')
                ->orWhere('s3_uploaded', false))
            ->withoutLiveS3Copies()
            ->delete() ?? 0;
    }
}
