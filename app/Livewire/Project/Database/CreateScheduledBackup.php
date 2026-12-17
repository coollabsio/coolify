<?php

namespace App\Livewire\Project\Database;

use App\Actions\Database\CreateDatabaseBackupSchedule;
use App\Models\Service;
use App\Models\ServiceDatabase;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Attributes\Validate;
use Livewire\Component;

class CreateScheduledBackup extends Component
{
    use AuthorizesRequests;

    #[Validate(['required', 'string'])]
    public $frequency;

    #[Locked]
    public $database = null;

    #[Locked]
    public ?Service $service = null;

    public ?string $selectedDatabaseUuid = null;

    public bool $enabled = true;

    public function mount(): void
    {
        if ($this->service) {
            $this->authorize('view', $this->service);
            $this->selectedDatabaseUuid = $this->availableDatabases()->first()?->uuid;
        }
    }

    public function submit()
    {
        try {
            $database = $this->selectedDatabase();
            if (! $database) {
                $this->addError('selectedDatabaseUuid', 'Select a database owned by this service.');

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

            $databaseBackup = CreateDatabaseBackupSchedule::run($database, $this->frequency);
            if ($database->getMorphClass() === ServiceDatabase::class) {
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

    private function availableDatabases()
    {
        if (! $this->service) {
            return collect();
        }

        return $this->service->databases->filter(fn (ServiceDatabase $database): bool => $database->isBackupSolutionAvailable());
    }

    private function selectedDatabase()
    {
        if (! $this->service) {
            return $this->database;
        }

        return $this->availableDatabases()->firstWhere('uuid', $this->selectedDatabaseUuid);
    }
}
