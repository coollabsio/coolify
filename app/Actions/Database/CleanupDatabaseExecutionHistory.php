<?php

namespace App\Actions\Database;

use App\Models\ScheduledDatabaseBackupExecution;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Clean failed backups" and "Clean deleted entries" of the execution history of one database (the executions of all
 * its schedules): deletes execution records only, never backup files. Livewire\Project\Database\Backup\ExecutionHistory
 * and the Svelte backups page (Web\Database\DatabaseBackupsController) use this action. The caller authorizes
 * `delete` on the database.
 */
class CleanupDatabaseExecutionHistory
{
    use AsAction;

    /**
     * Deletes the failed executions.
     */
    public function handle(Model $database): void
    {
        self::executions($database)->where('status', 'failed')->delete();
    }

    /**
     * Deletes the executions without a local file or a live S3 copy. Returns how many it deleted.
     */
    public static function deletedLocally(Model $database): int
    {
        return self::executions($database)->where('local_storage_deleted', true)->withoutLiveS3Copies()->delete();
    }

    /**
     * @return Builder<ScheduledDatabaseBackupExecution>
     */
    public static function executions(Model $database): Builder
    {
        return ScheduledDatabaseBackupExecution::query()
            ->whereIn('scheduled_database_backup_id', $database->scheduledBackups()->select('id'));
    }
}
