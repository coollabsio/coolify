<?php

namespace App\Livewire\Concerns;

use App\Actions\Database\QueueDatabaseBackup;
use App\Actions\Database\ToggleDatabaseBackupSchedule;
use App\Models\Application;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ServiceDatabase;
use Illuminate\Http\RedirectResponse;
use Livewire\Features\SupportRedirects\Redirector;

trait ManagesDatabaseBackup
{
    /**
     * Turn the backup schedule on or off and return the new state.
     */
    protected function toggleDatabaseBackup(ScheduledDatabaseBackup $backup): bool
    {
        $this->authorize('manageBackups', $backup->database);

        ToggleDatabaseBackupSchedule::run($backup);
        $this->dispatch('success', $backup->enabled ? 'Backup enabled.' : 'Backup disabled.');

        return $backup->enabled;
    }

    /**
     * Queue a backup run now and redirect to the executions page of the backup.
     */
    protected function queueDatabaseBackup(ScheduledDatabaseBackup $backup): Redirector|RedirectResponse|null
    {
        $this->authorize('manageBackups', $backup->database);

        $error = QueueDatabaseBackup::run($backup);
        if ($error !== null) {
            $this->dispatch('error', $error);

            return null;
        }
        $database = $backup->database;
        $this->dispatch('success', 'Backup queued. It will be available in a few minutes.');

        if ($database instanceof ServiceDatabase && $database->isOfApplication()) {
            return redirect()->route('project.application.backup.index', $this->applicationBackupsRouteParameters($database->application));
        }

        if ($database instanceof ServiceDatabase) {
            return redirect()->route('project.service.database.backup.executions', [
                'project_uuid' => $database->service->project()->uuid,
                'environment_uuid' => $database->service->environment->uuid,
                'service_uuid' => $database->service->uuid,
                'stack_service_uuid' => $database->uuid,
                'backup_uuid' => $backup->uuid,
            ]);
        }

        // Standalone and instance databases show their executions on the same page.
        return null;
    }

    /**
     * The route parameters of the backups page of a Compose application, which lists the backups of its databases.
     *
     * @return array<string, string>
     */
    protected function applicationBackupsRouteParameters(Application $application, ?string $backupUuid = null): array
    {
        return array_filter([
            'project_uuid' => $application->project()->uuid,
            'environment_uuid' => $application->environment->uuid,
            'application_uuid' => $application->uuid,
            'backup_uuid' => $backupUuid,
        ]);
    }
}
