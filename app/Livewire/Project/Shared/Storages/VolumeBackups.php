<?php

namespace App\Livewire\Project\Shared\Storages;

use App\Actions\Shared\DeleteScheduledVolumeBackup;
use App\Actions\VolumeBackup\CleanupVolumeBackupExecutions;
use App\Actions\VolumeBackup\DeleteVolumeBackupExecution;
use App\Actions\VolumeBackup\QueueVolumeBackup;
use App\Actions\VolumeBackup\RetryVolumeBackupRecovery;
use App\Actions\VolumeBackup\SaveVolumeBackupSchedule;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\ScheduledVolumeBackup;
use App\Models\Service;
use App\Traits\ListensToTeamChannel;
use App\Traits\PreparesBackupDownloads;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Http\RedirectResponse;
use Illuminate\Routing\Redirector;
use Illuminate\Support\Collection;
use Livewire\Component;
use Livewire\WithPagination;
use Throwable;

class VolumeBackups extends Component
{
    use AuthorizesRequests;
    use ListensToTeamChannel;
    use PreparesBackupDownloads;
    use WithPagination;

    public LocalPersistentVolume|LocalFileVolume $storage;

    public $resource;

    public ?ScheduledVolumeBackup $backup = null;

    public string $section = 'general';

    /** The page shows the backup actions in the top header bar instead. */
    public bool $actionsInHeader = false;

    public string $frequency = 'daily';

    public bool $enabled = false;

    public bool $saveToS3 = false;

    public bool $disableLocalBackup = false;

    public bool $stopDuringBackup = false;

    /** @var array<int, int|string> */
    public array $s3StorageIds = [];

    public int $retentionAmountLocally = 7;

    public int $retentionDaysLocally = 0;

    public float $retentionMaxStorageLocally = 0;

    public int $retentionAmountS3 = 7;

    public int $retentionDaysS3 = 0;

    public float $retentionMaxStorageS3 = 0;

    public string $timezone = '';

    public int $timeout = ScheduledVolumeBackup::DEFAULT_TIMEOUT;

    public int $missingBackupNotificationDays = 0;

    public int $perPage = 10;

    public function getListeners(): array
    {
        if ($this->section !== 'executions') {
            return [];
        }

        return $this->teamChannelListeners(['BackupCreated' => '$refresh']);
    }

    public function updatedPerPage(): void
    {
        $this->perPage = max(1, min(100, $this->perPage));

        $this->resetPage();
    }

    public bool $delete_backup_s3 = false;

    public bool $delete_associated_backups_locally = false;

    public bool $delete_associated_backups_s3 = false;

    public Collection $availableS3Storages;

    protected function rules(): array
    {
        return SaveVolumeBackupSchedule::RULES;
    }

    public function mount(): void
    {
        $this->authorize('view', $this->resource);
        $this->backup = $this->storage->scheduledBackups()->first();
        $this->availableS3Storages = $this->selectableS3Storages()->orderBy('name')->get();
        $server = $this->backup?->server() ?? data_get($this->resource, 'destination.server');
        $this->timezone = data_get($server, 'settings.server_timezone', 'Instance timezone');

        if ($this->backup) {
            $this->frequency = $this->backup->frequency;
            $this->enabled = $this->backup->enabled;
            $this->saveToS3 = $this->backup->save_s3;
            $this->disableLocalBackup = $this->backup->disable_local_backup;
            $this->stopDuringBackup = $this->backup->stop_during_backup;
            $selectedIds = $this->backup->selectedS3Storages()->pluck('id');
            $this->s3StorageIds = ($selectedIds->isNotEmpty() ? $selectedIds : $this->availableS3Storages->take(1)->pluck('id'))->all();
            $this->retentionAmountLocally = $this->backup->retention_amount_locally;
            $this->retentionDaysLocally = $this->backup->retention_days_locally;
            $this->retentionMaxStorageLocally = $this->backup->retention_max_storage_locally;
            $this->retentionAmountS3 = $this->backup->retention_amount_s3;
            $this->retentionDaysS3 = $this->backup->retention_days_s3;
            $this->retentionMaxStorageS3 = $this->backup->retention_max_storage_s3;
            $this->timeout = $this->backup->timeout;
            $this->missingBackupNotificationDays = $this->backup->missing_backup_notification_days;
        } else {
            $this->s3StorageIds = $this->availableS3Storages->take(1)->pluck('id')->all();
        }
    }

    public function save(): void
    {
        $this->authorize('manageBackups', $this->resource);

        if (! $this->validateSettings()) {
            return;
        }

        $this->backup = $this->persistBackup($this->enabled);
        $this->dispatch('success', 'Storage backup schedule saved.');
    }

    public function instantSave(): void
    {
        $this->save();
    }

    public function updatedS3StorageIds(): void
    {
        $this->authorize('manageBackups', $this->resource);

        if (! $this->validateSettings()) {
            return;
        }

        $this->resetErrorBag('s3StorageIds');
        $this->backup = $this->persistBackup($this->enabled);
        $this->dispatch('success', 'S3 storages updated.');
    }

    public function toggleS3(): void
    {
        $this->authorize('manageBackups', $this->resource);

        if (! $this->saveToS3 && $this->selectedS3StorageIds()->isEmpty()) {
            $this->dispatch('error', 'Select a usable S3 storage before enabling S3 backups.');

            return;
        }

        $this->saveToS3 = ! $this->saveToS3;
        $this->disableLocalBackup = $this->saveToS3 && $this->disableLocalBackup;
        if (! $this->validateSettings()) {
            return;
        }

        $this->backup = $this->persistBackup($this->enabled);
        $this->dispatch('success', $this->saveToS3 ? 'S3 backups enabled.' : 'S3 backups disabled.');
    }

    public function toggleEnabled(): void
    {
        $this->authorize('manageBackups', $this->resource);

        if (! $this->backup) {
            if (! $this->validateSettings()) {
                return;
            }

            $this->enabled = true;
            $this->backup = $this->persistBackup(true);
        } else {
            $this->enabled = ! $this->enabled;
            SaveVolumeBackupSchedule::setEnabled($this->backup, $this->storage, $this->resource, $this->enabled);
        }

        $this->dispatch('success', $this->enabled ? 'Storage backups enabled.' : 'Storage backups disabled.');
    }

    public function backupNow(): Redirector|RedirectResponse|null
    {
        $this->authorize('manageBackups', $this->resource);

        if (! $this->backup) {
            if (! $this->validateSettings()) {
                return null;
            }

            $this->enabled = false;
            $this->backup = $this->persistBackup(false);
        }

        QueueVolumeBackup::run($this->backup, $this->resource);
        $this->dispatch('success', 'Storage backup queued.');

        return redirect()->route($this->routeName('executions'), $this->routeParameters());
    }

    public function delete(?string $password = null, array $selectedActions = []): bool|string
    {
        $this->authorize('delete', $this->resource);

        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }

        if (! $this->backup) {
            return false;
        }

        try {
            $backupUuid = $this->backup->uuid;
            DeleteScheduledVolumeBackup::run(
                $this->backup,
                deleteLocalArchives: in_array('delete_associated_backups_locally', $selectedActions, true),
                deleteS3Archives: in_array('delete_associated_backups_s3', $selectedActions, true),
            );
            auditLog('ui.volume_backup.schedule_deleted', [
                ...SaveVolumeBackupSchedule::auditContext($this->storage, $this->resource, $backupUuid),
                'delete_local_archives' => in_array('delete_associated_backups_locally', $selectedActions, true),
                'delete_s3_archives' => in_array('delete_associated_backups_s3', $selectedActions, true),
            ]);
            $this->backup = null;
            $this->dispatch('success', 'Storage backup schedule deleted.');
            $this->redirectRoute($this->routeName('index'), $this->routeParameters(includeBackup: false), navigate: true);

            return true;
        } catch (Throwable $exception) {
            $this->dispatch('error', 'Could not delete the backup schedule: '.$exception->getMessage());

            return false;
        }
    }

    public function cleanupFailed(): void
    {
        $this->authorize('delete', $this->resource);

        $deletedCount = CleanupVolumeBackupExecutions::run($this->backup);

        $this->dispatch(
            $deletedCount > 0 ? 'success' : 'info',
            $deletedCount > 0 ? 'Failed backup entries cleaned up.' : 'No safely removable failed backup entries found.',
        );
    }

    public function cleanupDeleted(): void
    {
        $this->authorize('delete', $this->resource);

        $deletedCount = CleanupVolumeBackupExecutions::deleted($this->backup);

        $this->dispatch(
            $deletedCount > 0 ? 'success' : 'info',
            $deletedCount > 0 ? "Cleaned up {$deletedCount} deleted backup entries." : 'No deleted backup entries found.',
        );
    }

    public function retryRecovery(int $executionId): void
    {
        $this->authorize('manageBackups', $this->resource);

        $execution = $this->backup?->executions()->whereKey($executionId)->first();
        if (! $this->backup || ! RetryVolumeBackupRecovery::run($this->backup, $execution, $this->resource)) {
            $this->dispatch('error', 'No pending recovery found for this backup execution.');

            return;
        }

        $this->dispatch('success', 'Backup recovery queued.');
    }

    protected function authorizeBackupDownload(): void
    {
        $this->authorize('manageBackups', $this->resource);
    }

    public function downloadBackup(int $executionId): void
    {
        $this->authorizeBackupDownload();

        $execution = $this->backup?->executions()->whereKey($executionId)->first();
        if (! $execution) {
            $this->dispatch('error', 'Backup execution not found.');

            return;
        }

        try {
            $this->prepareBackupDownload(
                $execution->local_storage_deleted ? null : $this->backup->server(),
                $execution->filename,
                route('download.volume-backup', $execution->id),
            );
        } catch (Throwable $e) {
            handleError($e, $this);
        }
    }

    public function deleteBackup(int $executionId, string $password, array $selectedActions = []): bool|string
    {
        $this->authorize('delete', $this->resource);

        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }

        $execution = $this->backup?->executions()->whereKey($executionId)->first();
        if (! $execution) {
            $this->dispatch('error', 'Backup execution not found.');

            return false;
        }

        try {
            if (! DeleteVolumeBackupExecution::run($this->backup, $execution, $this->delete_backup_s3)) {
                $this->dispatch('error', DeleteVolumeBackupExecution::BUSY_MESSAGE);

                return false;
            }

            $this->delete_backup_s3 = false;
            $this->dispatch('success', 'Backup deleted.');

            return true;
        } catch (Throwable $exception) {
            $this->dispatch('error', 'Failed to delete backup: '.$exception->getMessage());

            return false;
        }
    }

    /**
     * Backup output can contain secrets, so only users who can read the secrets of the resource may read it.
     */
    public function canReadOutput(): bool
    {
        return $this->resource && (auth()->user()?->can('viewSensitive', $this->resource) ?? false);
    }

    public function render()
    {
        $executions = $this->backup?->executions()->with('s3Replicas.s3')->paginate($this->perPage);

        return view('livewire.project.shared.storages.volume-backups', [
            'executions' => $executions ?? collect(),
            'latestExecution' => $this->backup?->executions()->first(),
            's3Downloads' => $this->s3BackupDownloadsEnabled(),
            'deleteScheduleCheckboxes' => [
                ['id' => 'delete_associated_backups_locally', 'label' => 'Delete all local archives created by this schedule.'],
                ['id' => 'delete_associated_backups_s3', 'label' => 'Delete all S3 archives created by this schedule.'],
            ],
        ]);
    }

    private function validateSettings(): bool
    {
        $this->validate();

        $error = SaveVolumeBackupSchedule::validationError($this->storage, $this->resource, $this->frequency, $this->saveToS3, $this->s3StorageIds);
        if ($error !== null) {
            $this->addError(...$error);

            return false;
        }

        $this->disableLocalBackup = $this->saveToS3 && $this->disableLocalBackup;

        return true;
    }

    private function persistBackup(bool $enabled): ScheduledVolumeBackup
    {
        $backup = SaveVolumeBackupSchedule::run($this->storage, $this->resource, [
            'frequency' => $this->frequency,
            'saveToS3' => $this->saveToS3,
            'disableLocalBackup' => $this->disableLocalBackup,
            'stopDuringBackup' => $this->stopDuringBackup,
            's3StorageIds' => $this->s3StorageIds,
            'retentionAmountLocally' => $this->retentionAmountLocally,
            'retentionDaysLocally' => $this->retentionDaysLocally,
            'retentionMaxStorageLocally' => $this->retentionMaxStorageLocally,
            'retentionAmountS3' => $this->retentionAmountS3,
            'retentionDaysS3' => $this->retentionDaysS3,
            'retentionMaxStorageS3' => $this->retentionMaxStorageS3,
            'timeout' => $this->timeout,
            'missingBackupNotificationDays' => $this->missingBackupNotificationDays,
        ], $enabled);
        $this->s3StorageIds = $this->selectedS3StorageIds()->all();

        return $backup;
    }

    /**
     * @return Collection<int, int>
     */
    private function selectedS3StorageIds(): Collection
    {
        return SaveVolumeBackupSchedule::selectedS3StorageIds($this->storage, $this->resource, $this->s3StorageIds);
    }

    private function selectableS3Storages(): Builder
    {
        return SaveVolumeBackupSchedule::selectableS3Storages($this->storage, $this->resource);
    }

    private function routeName(string $section): string
    {
        return $this->resource instanceof Service
            ? "project.service.volume-backups.{$section}"
            : "project.application.backup.{$section}";
    }

    private function routeParameters(bool $includeBackup = true): array
    {
        $parameters = [
            'project_uuid' => $this->resource->project()->uuid,
            'environment_uuid' => $this->resource->environment->uuid,
        ];
        $parameters[$this->resource instanceof Service ? 'service_uuid' : 'application_uuid'] = $this->resource->uuid;
        if ($includeBackup) {
            $parameters['backup_uuid'] = $this->backup?->uuid;
        }

        return $parameters;
    }
}
