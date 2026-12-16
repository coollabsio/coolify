<?php

namespace App\Actions\Database;

use App\Models\ScheduledDatabaseBackup;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Clean failed backups" and "Clean deleted entries" of the executions list of a database backup schedule: deletes
 * execution records only, never backup files. Livewire\Project\Database\BackupExecutions and the Svelte instance
 * backup page (Web\Settings\BackupController) use this action. The caller authorizes `delete` on the database.
 */
class CleanupDatabaseBackupExecutions
{
    use AsAction;

    /**
     * Deletes the failed executions.
     */
    public function handle(ScheduledDatabaseBackup $backup): void
    {
        $backup->executions()->where('status', 'failed')->delete();
    }

    /**
     * Deletes the executions whose local file is already gone. Returns how many it deleted.
     */
    public static function deletedLocally(ScheduledDatabaseBackup $backup): int
    {
        $count = $backup->executions()->where('local_storage_deleted', true)->count();
        if ($count > 0) {
            $backup->executions()->where('local_storage_deleted', true)->delete();
        }

        return $count;
    }
}
