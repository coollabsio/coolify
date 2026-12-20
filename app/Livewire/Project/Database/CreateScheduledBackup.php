<?php

namespace App\Livewire\Project\Database;

use App\Livewire\Concerns\ManagesDatabaseBackup;
use App\Models\Application;
use App\Models\ScheduledDatabaseBackup;
use App\Models\Service;
use App\Models\ServiceDatabase;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Attributes\Validate;
use Livewire\Component;

class CreateScheduledBackup extends Component
{
    use AuthorizesRequests;
    use ManagesDatabaseBackup;

    #[Validate(['required', 'string'])]
    public $frequency;

    #[Locked]
    public $database = null;

    #[Locked]
    public ?Service $service = null;

    /** A Docker Compose application whose Compose file has database containers. */
    #[Locked]
    public ?Application $application = null;

    public ?string $selectedDatabaseUuid = null;

    public bool $enabled = true;

    public function mount(): void
    {
        if ($this->owner()) {
            $this->authorize('view', $this->owner());
            $this->selectedDatabaseUuid = $this->availableDatabases()->first()?->uuid;
        }
    }

    public function submit()
    {
        try {
            $database = $this->selectedDatabase();
            if (! $database) {
                $this->addError('selectedDatabaseUuid', 'Select a database of this resource that supports scheduled backups.');

                return;
            }

            $this->authorize('manageBackups', $database);

            if (! $database->isBackupSolutionAvailable()) {
                $this->dispatch('error', 'Scheduled backups are not supported for this database type.');

                return;
            }

            $this->validate();

            $isValid = validate_cron_expression($this->frequency);
            if (! $isValid) {
                $this->dispatch('error', 'Invalid Cron / Human expression.');

                return;
            }

            $payload = [
                'enabled' => true,
                'frequency' => $this->frequency,
                'save_s3' => false,
                's3_storage_id' => null,
                'database_id' => $database->id,
                'database_type' => $database->getMorphClass(),
                'team_id' => $database->team()->id,
            ];

            if ($database->type() === 'standalone-postgresql') {
                $payload['databases_to_backup'] = $database->postgres_db;
            } elseif ($database->type() === 'standalone-mysql') {
                $payload['databases_to_backup'] = $database->mysql_database;
            } elseif ($database->type() === 'standalone-mariadb') {
                $payload['databases_to_backup'] = $database->mariadb_database;
            } elseif ($database->type() === 'standalone-clickhouse') {
                $payload['databases_to_backup'] = $database->clickhouse_db;
            } elseif ($database->type() === 'standalone-influxdb') {
                $payload['databases_to_backup'] = $database->influxdb_bucket;
            }

            // Odoo keeps its data in databases that the user creates in Odoo, so the database
            // that the container env names (POSTGRES_DB=postgres) stays empty.
            if ($database instanceof ServiceDatabase && $database->service?->service_type === 'odoo') {
                $payload['dump_all'] = true;
            }

            $databaseBackup = ScheduledDatabaseBackup::create($payload);
            auditLog('ui.database.backup_schedule_created', [
                'team_id' => $database->team()?->id,
                'database_uuid' => $database->uuid,
                'database_name' => $database->name,
                'backup_uuid' => $databaseBackup->uuid,
                'frequency' => $databaseBackup->frequency,
                'save_s3' => (bool) $databaseBackup->save_s3,
            ]);
            if ($database instanceof ServiceDatabase && $database->isOfApplication()) {
                $this->redirectRoute('project.application.backup.index', $this->applicationBackupsRouteParameters($database->application, $databaseBackup->uuid), navigate: true);
            } elseif ($database->getMorphClass() === ServiceDatabase::class) {
                $service = $database->service;
                $this->redirectRoute('project.service.volume-backups.index', [
                    'project_uuid' => $service->project()->uuid,
                    'environment_uuid' => $service->environment->uuid,
                    'service_uuid' => $service->uuid,
                    'backup_uuid' => $databaseBackup->uuid,
                ], navigate: true);
            } else {
                $this->redirectRoute('project.database.backup.index', [
                    'project_uuid' => $database->project()->uuid,
                    'environment_uuid' => $database->environment->uuid,
                    'database_uuid' => $database->uuid,
                    'schedule' => $databaseBackup->uuid,
                ], navigate: true);
            }
        } catch (\Throwable $e) {
            return handleError($e, $this);
        } finally {
            $this->frequency = '';
        }
    }

    public function render()
    {
        return view('livewire.project.database.create-scheduled-backup', [
            'databaseOptions' => $this->availableDatabases()->map(fn (ServiceDatabase $database): array => [
                'value' => $database->uuid,
                'label' => $database->human_name ?: $database->name,
            ])->values()->all(),
        ]);
    }

    /**
     * The service stack or Compose application whose databases the user picks from.
     */
    private function owner(): Service|Application|null
    {
        return $this->service ?? $this->application;
    }

    private function availableDatabases()
    {
        if (! $this->owner()) {
            return collect();
        }

        return $this->owner()->databases->filter(fn (ServiceDatabase $database): bool => $database->isBackupSolutionAvailable() && ! $database->is_removed_from_compose);
    }

    private function selectedDatabase()
    {
        if (! $this->owner()) {
            return $this->database;
        }

        return $this->availableDatabases()->firstWhere('uuid', $this->selectedDatabaseUuid);
    }
}
