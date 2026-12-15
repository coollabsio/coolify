<?php

namespace App\Livewire\Project\Shared\Storages;

use App\Actions\Shared\DeleteScheduledVolumeBackup;
use App\Jobs\VolumeBackupJob;
use App\Jobs\VolumeBackupRecoveryJob;
use App\Models\Application;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\S3Storage;
use App\Models\ScheduledVolumeBackup;
use App\Models\Service;
use App\Traits\ListensToTeamChannel;
use App\Traits\PreparesBackupDownloads;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Http\RedirectResponse;
use Illuminate\Routing\Redirector;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Cache;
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
        return [
            'frequency' => ['required', 'string'],
            'enabled' => ['required', 'boolean'],
            'saveToS3' => ['required', 'boolean'],
            'disableLocalBackup' => ['required', 'boolean'],
            'stopDuringBackup' => ['required', 'boolean'],
            's3StorageIds' => ['array'],
            'retentionAmountLocally' => ['required', 'integer', 'min:0', 'max:10000'],
            'retentionDaysLocally' => ['required', 'integer', 'min:0'],
            'retentionMaxStorageLocally' => ['required', 'numeric', 'min:0'],
            'retentionAmountS3' => ['required', 'integer', 'min:0', 'max:10000'],
            'retentionDaysS3' => ['required', 'integer', 'min:0'],
            'retentionMaxStorageS3' => ['required', 'numeric', 'min:0'],
            'timeout' => ['required', 'integer', 'min:60', 'max:36000'],
            'missingBackupNotificationDays' => ['required', 'integer', 'min:0', 'max:365'],
        ];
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
            $this->backup->enabled = $this->enabled;
            $changedFields = auditChangedFields($this->backup);
            $this->backup->save();
            $this->auditScheduleSet($this->backup, $changedFields);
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

        VolumeBackupJob::dispatch($this->backup);
        auditLog('ui.volume_backup.started', [
            'team_id' => $this->resource->team()?->id,
            'resource_uuid' => $this->resource->uuid,
            'resource_name' => $this->resource->name,
            'backup_uuid' => $this->backup->uuid,
        ]);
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
                ...$this->auditContext($backupUuid),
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

        $deletedCount = $this->backup?->executions()
            ->where('status', 'failed')
            ->where('stop_recovery_pending', false)
            ->where('s3_cleanup_pending', false)
            ->where(fn ($query) => $query
                ->whereNull('filename')
                ->orWhere('local_storage_deleted', true))
            ->delete() ?? 0;

        $this->dispatch(
            $deletedCount > 0 ? 'success' : 'info',
            $deletedCount > 0 ? 'Failed backup entries cleaned up.' : 'No safely removable failed backup entries found.',
        );
    }

    public function cleanupDeleted(): void
    {
        $this->authorize('delete', $this->resource);

        $deletedCount = $this->backup?->executions()
            ->where('local_storage_deleted', true)
            ->where('stop_recovery_pending', false)
            ->where('s3_cleanup_pending', false)
            ->where(fn ($query) => $query
                ->where('s3_storage_deleted', true)
                ->orWhereNull('s3_uploaded')
                ->orWhere('s3_uploaded', false))
            ->withoutLiveS3Copies()
            ->delete() ?? 0;

        $this->dispatch(
            $deletedCount > 0 ? 'success' : 'info',
            $deletedCount > 0 ? "Cleaned up {$deletedCount} deleted backup entries." : 'No deleted backup entries found.',
        );
    }

    public function retryRecovery(int $executionId): void
    {
        $this->authorize('manageBackups', $this->resource);

        $execution = $this->backup?->executions()->whereKey($executionId)->first();
        if (! $execution || ! $execution->hasPendingRecovery()) {
            $this->dispatch('error', 'No pending recovery found for this backup execution.');

            return;
        }

        $execution->update([
            'recovery_needs_attention' => false,
        ]);
        Cache::forget(VolumeBackupRecoveryJob::dispatchCacheKey($execution->id));
        VolumeBackupRecoveryJob::dispatch($execution);
        auditLog('ui.volume_backup.recovery_retried', [
            'team_id' => $this->resource->team()?->id,
            'resource_uuid' => $this->resource->uuid,
            'backup_uuid' => $this->backup->uuid,
            'execution_uuid' => $execution->uuid,
        ]);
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

        if ($execution->status === 'running' || $execution->stop_recovery_pending || $execution->s3_cleanup_pending) {
            $this->dispatch('error', 'Wait for the backup and recovery operations to finish before deleting it.');

            return false;
        }

        try {
            $server = $this->backup->server();
            if (! $execution->local_storage_deleted && filled($execution->filename)) {
                if (! $server) {
                    throw new \RuntimeException('The server is unavailable.');
                }

                deleteBackupsLocally($execution->filename, $server, throwError: true);
            }

            if ($this->delete_backup_s3) {
                $execution->deleteS3Copies();
            }

            $execution->delete();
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

        if (! validate_cron_expression($this->frequency)) {
            $this->addError('frequency', 'The frequency must be a valid cron or human expression.');

            return false;
        }

        if ($this->saveToS3 && $this->selectedS3StorageIds()->isEmpty()) {
            $this->addError('s3StorageIds', 'Select at least one usable S3 storage owned by your team.');

            return false;
        }

        $this->disableLocalBackup = $this->saveToS3 && $this->disableLocalBackup;

        return true;
    }

    private function persistBackup(bool $enabled): ScheduledVolumeBackup
    {
        $backup = $this->storage->scheduledBackups()->firstOrNew();
        if ($backup->newS3StorageIds($this->selectedS3StorageIds(), $this->saveToS3)->isNotEmpty()) {
            $this->authorize('useTeamCredentials', $this->resource);
        }
        $backup->fill([
            'team_id' => $this->resourceTeamId(),
            'frequency' => $this->frequency,
            'enabled' => $enabled,
            'save_s3' => $this->saveToS3,
            'disable_local_backup' => $this->disableLocalBackup,
            'stop_during_backup' => $this->stopDuringBackup,
            'retention_amount_locally' => $this->retentionAmountLocally,
            'retention_days_locally' => $this->retentionDaysLocally,
            'retention_max_storage_locally' => $this->retentionMaxStorageLocally,
            'retention_amount_s3' => $this->retentionAmountS3,
            'retention_days_s3' => $this->retentionDaysS3,
            'retention_max_storage_s3' => $this->retentionMaxStorageS3,
            'timeout' => $this->timeout,
            'missing_backup_notification_days' => $this->missingBackupNotificationDays,
        ]);
        $changedFields = auditChangedFields($backup);
        $backup->save();

        $storageIds = $this->selectedS3StorageIds();
        $previousStorageIds = $backup->s3Storages()->pluck('s3_storages.id')->sort()->values()->all();
        $backup->syncS3Storages($storageIds->all());
        $this->s3StorageIds = $storageIds->all();
        if (! $backup->wasRecentlyCreated && $previousStorageIds !== $storageIds->sort()->values()->all()) {
            $changedFields[] = 's3_storages';
        }

        $this->auditScheduleSet($backup, $changedFields);

        return $backup;
    }

    /**
     * Record a created schedule, or the changed field names of an updated one.
     *
     * @param  array<int, string>  $changedFields
     */
    private function auditScheduleSet(ScheduledVolumeBackup $backup, array $changedFields): void
    {
        if (! $backup->wasRecentlyCreated && $changedFields === []) {
            return;
        }

        auditLog('ui.volume_backup.schedule_set', [
            ...$this->auditContext($backup->uuid),
            'created' => $backup->wasRecentlyCreated,
            ...($backup->wasRecentlyCreated ? [] : ['changed_fields' => $changedFields]),
        ]);
    }

    /**
     * @return array{team_id: int|null, resource_type: string, resource_uuid: string, resource_name: string, storage_uuid: string|null, backup_uuid: string}
     */
    private function auditContext(string $backupUuid): array
    {
        return [
            'team_id' => $this->resource->team()?->id,
            'resource_type' => match (true) {
                $this->resource instanceof Service => 'service',
                $this->resource instanceof Application => 'application',
                default => 'database',
            },
            'resource_uuid' => $this->resource->uuid,
            'resource_name' => $this->resource->name,
            'storage_uuid' => $this->storage->uuid,
            'backup_uuid' => $backupUuid,
        ];
    }

    /**
     * The submitted destinations that are selectable S3 storages of the resource's team. Others are dropped.
     *
     * @return Collection<int, int>
     */
    private function selectedS3StorageIds(): Collection
    {
        $submittedIds = collect($this->s3StorageIds)->map(fn ($id): int => (int) $id)->filter()->unique();

        return $this->selectableS3Storages()
            ->whereKey($submittedIds->all())
            ->pluck('id')
            ->sortBy(fn (int $id): int|false => $submittedIds->search($id))
            ->values();
    }

    /**
     * Usable storages of the resource's team, plus the current destinations. A destination that is unusable for a
     * while stays selected, so saving other settings does not remove it.
     */
    private function selectableS3Storages(): Builder
    {
        $selectedIds = $this->backup?->selectedS3Storages()->pluck('id')->all() ?? [];

        return S3Storage::query()
            ->where('team_id', $this->resourceTeamId())
            ->where(fn (Builder $query) => $query->where('is_usable', true)->orWhereIn('id', $selectedIds));
    }

    private function resourceTeamId(): int
    {
        return $this->resource->environment->project->team_id;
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
