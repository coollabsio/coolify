<?php

namespace App\Actions\Database;

use App\Models\ScheduledDatabaseBackup;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Enable backup" / "Disable backup" of a database backup schedule. App\Livewire\Concerns\ManagesDatabaseBackup and
 * the Svelte instance backup page (Web\Settings\BackupController) use this action. The caller authorizes
 * `manageBackups` on the database.
 */
class ToggleDatabaseBackupSchedule
{
    use AsAction;

    /**
     * Turns the schedule on or off and returns the new state.
     */
    public function handle(ScheduledDatabaseBackup $backup): bool
    {
        $backup->enabled = ! $backup->enabled;
        $changedFields = auditChangedFields($backup);
        $backup->save();

        $database = $backup->database;
        auditLog('ui.database.backup_schedule_updated', [
            'team_id' => $database?->team()?->id,
            'database_uuid' => $database?->uuid,
            'database_name' => $database?->name,
            'backup_uuid' => $backup->uuid,
            'changed_fields' => $changedFields,
        ]);

        return (bool) $backup->enabled;
    }
}
