<?php

namespace App\Livewire\Project\Database;

use App\Actions\Database\DeleteScheduledDatabaseBackup;
use App\Actions\Database\SaveDatabaseBackupSchedule;
use App\Livewire\Concerns\ManagesDatabaseBackup;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ServiceDatabase;
use Exception;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Auth;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Locked;
use Livewire\Attributes\Validate;
use Livewire\Component;

class BackupEdit extends Component
{
    use AuthorizesRequests;
    use ManagesDatabaseBackup;

    public ScheduledDatabaseBackup $backup;

    public string $section = 'general';

    #[Locked]
    public $availableS3Storages;

    #[Locked]
    public $parameters;

    #[Validate(['required', 'boolean'])]
    public bool $delete_associated_backups_locally = false;

    #[Validate(['required', 'boolean'])]
    public bool $delete_associated_backups_s3 = false;

    #[Validate(['required', 'boolean'])]
    public bool $delete_associated_backups_sftp = false;

    #[Validate(['required', 'boolean'])]
    public bool $backupEnabled = false;

    #[Validate(['required', 'string'])]
    public string $frequency = '';

    #[Validate(['string'])]
    public string $timezone = '';

    #[Validate(['required', 'integer'])]
    public int $databaseBackupRetentionAmountLocally = 0;

    #[Validate(['required', 'integer'])]
    public ?int $databaseBackupRetentionDaysLocally = 0;

    #[Validate(['required', 'numeric', 'min:0'])]
    public ?float $databaseBackupRetentionMaxStorageLocally = 0;

    #[Validate(['required', 'integer'])]
    public ?int $databaseBackupRetentionAmountS3 = 0;

    #[Validate(['required', 'integer'])]
    public ?int $databaseBackupRetentionDaysS3 = 0;

    #[Validate(['required', 'numeric', 'min:0'])]
    public ?float $databaseBackupRetentionMaxStorageS3 = 0;

    #[Validate(['required', 'boolean'])]
    public bool $saveS3 = false;

    #[Validate(['required', 'boolean'])]
    public bool $disableLocalBackup = false;

    /** @var array<int, int|string> */
    #[Validate(['array'])]
    public array $s3StorageIds = [];

    #[Validate(['nullable', 'string'])]
    public ?string $databasesToBackup = null;

    #[Validate(['required', 'boolean'])]
    public bool $dumpAll = false;

    #[Validate(['required', 'int', 'min:60', 'max:36000'])]
    public int|string $timeout = 3600;

    #[Validate(['required', 'integer', 'min:0', 'max:365'])]
    public int $missingBackupNotificationDays = 0;

    public function mount()
    {
        try {
            $this->authorize('view', $this->backup->database);
            $this->availableS3Storages = S3Storage::query()
                ->whereKey($this->availableS3StorageIds()->all())
                ->orderBy('name')
                ->get();
            $this->parameters = get_route_parameters();
            $this->syncData();
        } catch (Exception $e) {
            return handleError($e, $this);
        }
    }

    public function hydrate(): void
    {
        // Livewire restores a deleted backup as an empty model. Requests that arrive after the delete
        // (before the redirect completes) must not render it.
        if (! $this->backup->exists) {
            $this->skipRender();
        }
    }

    /**
     * @return array<int, string> Names of the backup fields the save changed.
     */
    private function syncData(bool $toModel = false): array
    {
        if ($toModel) {
            try {
                return $this->saveFormToModel();
            } catch (\Throwable $e) {
                // A rejected save must not leave form values on the model: a later action of the same request saves it.
                $this->backup->refresh();

                throw $e;
            }
        }

        $this->backupEnabled = $this->backup->enabled;
        $this->frequency = $this->backup->frequency;
        $this->timezone = data_get($this->backup->server(), 'settings.server_timezone', 'Instance timezone');
        $this->databaseBackupRetentionAmountLocally = $this->backup->database_backup_retention_amount_locally;
        $this->databaseBackupRetentionDaysLocally = $this->backup->database_backup_retention_days_locally;
        $this->databaseBackupRetentionMaxStorageLocally = $this->backup->database_backup_retention_max_storage_locally;
        $this->databaseBackupRetentionAmountS3 = $this->backup->database_backup_retention_amount_s3;
        $this->databaseBackupRetentionDaysS3 = $this->backup->database_backup_retention_days_s3;
        $this->databaseBackupRetentionMaxStorageS3 = $this->backup->database_backup_retention_max_storage_s3;
        $this->saveS3 = $this->backup->save_s3;
        $this->disableLocalBackup = $this->backup->disable_local_backup ?? false;
        $selectedIds = $this->backup->selectedS3Storages()->pluck('id');
        $this->s3StorageIds = ($selectedIds->isNotEmpty() ? $selectedIds : $this->availableS3StorageIds()->take(1))->all();
        $this->databasesToBackup = $this->backup->databases_to_backup;
        $this->dumpAll = $this->backup->dump_all;
        $this->timeout = $this->backup->timeout;
        $this->missingBackupNotificationDays = $this->backup->missing_backup_notification_days;

        return [];
    }

    /**
     * Saves the form with SaveDatabaseBackupSchedule and shows its corrections and the S3 field error in the form.
     *
     * @return array<int, string> Names of the backup fields the save changed.
     */
    private function saveFormToModel(): array
    {
        $action = SaveDatabaseBackupSchedule::make();
        try {
            $changedFields = $action->handle($this->backup, [
                'enabled' => $this->backupEnabled,
                'frequency' => $this->frequency,
                'database_backup_retention_amount_locally' => $this->databaseBackupRetentionAmountLocally,
                'database_backup_retention_days_locally' => $this->databaseBackupRetentionDaysLocally,
                'database_backup_retention_max_storage_locally' => $this->databaseBackupRetentionMaxStorageLocally,
                'database_backup_retention_amount_s3' => $this->databaseBackupRetentionAmountS3,
                'database_backup_retention_days_s3' => $this->databaseBackupRetentionDaysS3,
                'database_backup_retention_max_storage_s3' => $this->databaseBackupRetentionMaxStorageS3,
                'save_s3' => $this->saveS3,
                'disable_local_backup' => $this->disableLocalBackup,
                's3_storage_ids' => $this->s3StorageIds,
                'databases_to_backup' => $this->databasesToBackup,
                'dump_all' => $this->dumpAll,
                'timeout' => $this->timeout,
                'missing_backup_notification_days' => $this->missingBackupNotificationDays,
            ], Auth::user());
        } catch (\Throwable $e) {
            $this->applySavedForm($action);
            if ($e instanceof ValidationException && isset($e->errors()['s3_storage_ids'])) {
                // The S3 check names the field; a failed validate() is only shown as the error toast of the caller.
                $this->addError('s3StorageIds', $e->errors()['s3_storage_ids'][0]);
            }
            if ($e instanceof AuthorizationException) {
                $this->saveS3 = (bool) $this->backup->save_s3;
                $this->s3StorageIds = $this->backup->selectedS3Storages()->pluck('id')->all();
            }

            throw $e;
        }
        $this->applySavedForm($action);

        return $changedFields;
    }

    /**
     * The form after a save: the S3 destinations, S3, and local copy as the action corrected them, and
     * the error bag that a passed validate() clears.
     */
    private function applySavedForm(SaveDatabaseBackupSchedule $action): void
    {
        if ($action->normalized !== null) {
            $this->s3StorageIds = $action->normalized['s3_storage_ids'];
            $this->saveS3 = $action->normalized['save_s3'];
            $this->disableLocalBackup = $action->normalized['disable_local_backup'];
        }
        if ($action->validated) {
            $this->resetErrorBag();
        }
    }

    public function delete($password, $selectedActions = [])
    {
        $database = $this->backup->database;
        $this->authorize('delete', $database);

        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }

        try {
            $server = null;
            if ($database instanceof ServiceDatabase) {
                $server = $database->server();
            } elseif ($database->destination && $database->destination->server) {
                $server = $database->destination->server;
            }

            $backupUuid = $this->backup->uuid;
            DeleteScheduledDatabaseBackup::run(
                $this->backup,
                $server,
                deleteLocalBackups: $this->delete_associated_backups_locally,
                deleteS3Backups: $this->delete_associated_backups_s3,
            );
            $this->skipRender();
            auditLog('ui.database.backup_schedule_deleted', [
                'team_id' => $database->team()?->id,
                'database_uuid' => $database->uuid,
                'database_name' => $database->name,
                'backup_uuid' => $backupUuid,
            ]);

            if ($database instanceof ServiceDatabase && $database->isOfApplication()) {
                return redirectRoute($this, 'project.application.backup.index', $this->applicationBackupsRouteParameters($database->application));
            } elseif ($database instanceof ServiceDatabase) {
                return redirectRoute($this, 'project.service.database.backups', [
                    'project_uuid' => $database->service->project()->uuid,
                    'environment_uuid' => $database->service->environment->uuid,
                    'service_uuid' => $database->service->uuid,
                    'stack_service_uuid' => $database->uuid,
                ]);
            } else {
                return redirectRoute($this, 'project.database.backup.index', [
                    'project_uuid' => $this->parameters['project_uuid'],
                    'environment_uuid' => $this->parameters['environment_uuid'],
                    'database_uuid' => $this->parameters['database_uuid'],
                ]);
            }
        } catch (Exception $e) {
            $this->dispatch('error', 'Failed to delete backup: '.$e->getMessage());

            return handleError($e, $this);
        }
    }

    public function instantSave()
    {
        try {
            $this->authorize('manageBackups', $this->backup->database);

            $this->auditBackupScheduleUpdated($this->syncData(true));
            $this->dispatch('success', 'Backup updated successfully.');
        } catch (\Throwable $e) {
            $this->dispatch('error', $e->getMessage());
        }
    }

    public function toggleEnabled(): void
    {
        try {
            $this->backupEnabled = $this->toggleDatabaseBackup($this->backup);
        } catch (\Throwable $e) {
            $this->dispatch('error', $e->getMessage());
        }
    }

    public function updatedS3StorageIds(): void
    {
        $this->instantSave();
    }

    public function toggleS3(): void
    {
        if (! $this->saveS3 && $this->selectedAvailableS3StorageIds()->isEmpty()) {
            $this->dispatch('error', 'Select a usable S3 storage before enabling S3 backups.');

            return;
        }

        $this->saveS3 = ! $this->saveS3;
        $this->disableLocalBackup = $this->saveS3 && $this->disableLocalBackup;
        $this->instantSave();
    }

    /**
     * @param  array<int, string>  $changedFields
     */
    private function auditBackupScheduleUpdated(array $changedFields): void
    {
        if ($changedFields === []) {
            return;
        }

        $database = $this->backup->database;
        auditLog('ui.database.backup_schedule_updated', [
            'team_id' => $database?->team()?->id,
            'database_uuid' => $database?->uuid,
            'database_name' => $database?->name,
            'backup_uuid' => $this->backup->uuid,
            'changed_fields' => $changedFields,
        ]);
    }

    /**
     * @return Collection<int, int>
     */
    private function selectedAvailableS3StorageIds(): Collection
    {
        $availableIds = $this->availableS3StorageIds();

        return collect($this->s3StorageIds)
            ->map(fn ($id): int => (int) $id)
            ->filter(fn (int $id): bool => $availableIds->contains($id))
            ->unique()
            ->values();
    }

    private function availableS3StorageIds(): Collection
    {
        $database = $this->backup->database;
        $teamId = $database?->team()?->id;

        if ($teamId === null) {
            return collect();
        }

        // Current destinations stay selectable while unusable, so saving other settings does not remove them.
        $selectedIds = $this->backup->selectedS3Storages()->pluck('id')->all();

        return S3Storage::query()
            ->where('team_id', $teamId)
            ->where(fn (Builder $query) => $query->where('is_usable', true)->orWhereIn('id', $selectedIds))
            ->pluck('id');
    }

    public function submit()
    {
        try {
            $this->authorize('manageBackups', $this->backup->database);

            $this->auditBackupScheduleUpdated($this->syncData(true));
            $this->dispatch('success', 'Backup updated successfully.');
        } catch (\Throwable $e) {
            $this->dispatch('error', $e->getMessage());
        }
    }

    public function render()
    {
        return view('livewire.project.database.backup-edit', [
            'checkboxes' => [
                ['id' => 'delete_associated_backups_locally', 'label' => __('database.delete_backups_locally')],
                ['id' => 'delete_associated_backups_s3', 'label' => 'All backups will be permanently deleted (associated with this backup job) from every S3 storage of this schedule.'],
                // ['id' => 'delete_associated_backups_sftp', 'label' => 'All backups associated with this backup job from this database will be permanently deleted from the selected SFTP Storage.']
            ],
        ]);
    }
}
