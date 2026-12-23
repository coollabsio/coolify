<?php

namespace App\Actions\VolumeBackup;

use App\Jobs\VolumeBackupRecoveryJob;
use App\Models\ScheduledVolumeBackup;
use App\Models\ScheduledVolumeBackupExecution;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\Cache;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Retry recovery" of a storage backup execution whose containers were not restarted or whose S3 copies were not
 * cleaned up. Livewire Project\Shared\Storages\VolumeBackups and the Svelte backup pages use it. The caller
 * authorizes `update` on the resource and loads the execution from the schedule.
 */
class RetryVolumeBackupRecovery
{
    use AsAction;

    /**
     * Queues the recovery. Returns false when the execution has no pending recovery.
     */
    public function handle(ScheduledVolumeBackup $backup, ?ScheduledVolumeBackupExecution $execution, Model $resource): bool
    {
        if (! $execution || ! $execution->hasPendingRecovery()) {
            return false;
        }

        $execution->update([
            'recovery_needs_attention' => false,
        ]);
        Cache::forget(VolumeBackupRecoveryJob::dispatchCacheKey($execution->id));
        VolumeBackupRecoveryJob::dispatch($execution);
        auditLog('ui.volume_backup.recovery_retried', [
            'team_id' => $resource->team()?->id,
            'resource_uuid' => $resource->uuid,
            'backup_uuid' => $backup->uuid,
            'execution_uuid' => $execution->uuid,
        ]);

        return true;
    }
}
