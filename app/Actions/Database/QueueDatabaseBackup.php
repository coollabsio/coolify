<?php

namespace App\Actions\Database;

use App\Jobs\DatabaseBackupJob;
use App\Models\ScheduledDatabaseBackup;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Back up now" of a database backup schedule. App\Livewire\Concerns\ManagesDatabaseBackup and the Svelte instance
 * backup page (Web\Settings\BackupController) use this action. The caller authorizes `manageBackups` on the database.
 */
class QueueDatabaseBackup
{
    use AsAction;

    /**
     * Queues a backup run. Returns an error message instead when the database is not running (the instance database
     * always counts as running).
     */
    public function handle(ScheduledDatabaseBackup $backup): ?string
    {
        $database = $backup->database;
        if ($reason = self::blockedReason($database)) {
            return $reason;
        }

        DatabaseBackupJob::dispatch($backup);
        auditLog('ui.database.backup_started', [
            'team_id' => $database->team()?->id,
            'database_uuid' => $database->uuid,
            'database_name' => $database->name,
            'backup_uuid' => $backup->uuid,
        ]);

        return null;
    }

    /**
     * Why a backup cannot run now, or null when the database is running (the instance database always counts as
     * running). The REST API uses the same rule for backup_now.
     */
    public static function blockedReason(Model $database): ?string
    {
        $database->refresh();
        if ($database->id !== 0 && ! str($database->status)->startsWith('running')) {
            return 'The database must be running to start a backup.';
        }

        return null;
    }
}
