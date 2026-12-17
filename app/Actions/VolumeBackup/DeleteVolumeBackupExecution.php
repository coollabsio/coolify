<?php

namespace App\Actions\VolumeBackup;

use App\Models\ScheduledVolumeBackup;
use App\Models\ScheduledVolumeBackupExecution;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;

/**
 * Deletes one storage backup execution: its local archive, optionally its S3 copies, and the record. Livewire
 * Project\Shared\Storages\VolumeBackups and the Svelte backup pages use it. The caller authorizes `delete` on the
 * resource, checks the password, and loads the execution from the schedule.
 */
class DeleteVolumeBackupExecution
{
    use AsAction;

    public const BUSY_MESSAGE = 'Wait for the backup and recovery operations to finish before deleting it.';

    /**
     * Returns false while the execution runs or a recovery is pending. Throws when the archive cannot be deleted.
     */
    public function handle(ScheduledVolumeBackup $backup, ScheduledVolumeBackupExecution $execution, bool $deleteS3): bool
    {
        if ($execution->status === 'running' || $execution->stop_recovery_pending || $execution->s3_cleanup_pending) {
            return false;
        }

        $server = $backup->server();
        if (! $execution->local_storage_deleted && filled($execution->filename)) {
            if (! $server) {
                throw new RuntimeException('The server is unavailable.');
            }

            deleteBackupsLocally($execution->filename, $server, throwError: true);
        }

        if ($deleteS3) {
            $execution->deleteS3Copies();
        }

        $execution->delete();

        return true;
    }
}
