<?php

namespace App\Actions\Database;

use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Deletes one execution of a database backup schedule: its local file (unless already gone), optionally its S3
 * copies, and the record. Livewire\Project\Database\BackupExecutions and the Svelte instance backup page
 * (Web\Settings\BackupController) use this action. The caller authorizes `delete` on the database, checks the
 * password, and loads the execution through the schedule.
 */
class DeleteDatabaseBackupExecution
{
    use AsAction;

    /**
     * @throws \RuntimeException when the backup server is unavailable or the file cannot be deleted
     */
    public function handle(ScheduledDatabaseBackupExecution $execution, ?Server $server, bool $deleteFromS3): void
    {
        if ($execution->filename && ! $execution->local_storage_deleted) {
            if (! $server) {
                throw new \RuntimeException('The backup server is unavailable.');
            }

            deleteBackupsLocally($execution->filename, $server, throwError: true);
        }

        if ($deleteFromS3) {
            $execution->deleteS3Copies();
        }

        $execution->delete();
    }
}
