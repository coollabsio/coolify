<?php

namespace App\Actions\VolumeBackup;

use App\Models\Application;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\S3Storage;
use App\Models\ScheduledVolumeBackup;
use App\Models\Service;
use App\Models\User;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the settings of the backup schedule of a volume or directory (the general page of a storage backup):
 * creates the schedule on the first save, syncs its S3 storages, and writes the audit log. Livewire
 * Project\Shared\Storages\VolumeBackups and the Svelte backup pages (Web\Resource\VolumeBackupController) use it.
 * The caller authorizes `update` on the resource and validates the settings (RULES, then validationError()).
 */
class SaveVolumeBackupSchedule
{
    use AsAction;

    /** The validation rules of the settings, keyed like the Livewire properties. */
    public const RULES = [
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

    /**
     * Saves the schedule with the validated settings and returns it.
     *
     * @param  array{frequency: string, saveToS3: bool, disableLocalBackup: bool, stopDuringBackup: bool, s3StorageIds: array<int, int|string>, retentionAmountLocally: int, retentionDaysLocally: int, retentionMaxStorageLocally: float, retentionAmountS3: int, retentionDaysS3: int, retentionMaxStorageS3: float, timeout: int, missingBackupNotificationDays: int}  $settings
     */
    public function handle(LocalPersistentVolume|LocalFileVolume $storage, Model $resource, array $settings, bool $enabled, ?User $user = null): ScheduledVolumeBackup
    {
        $backup = $storage->scheduledBackups()->firstOrNew();
        $storageIds = self::selectedS3StorageIds($storage, $resource, $settings['s3StorageIds']);
        if ($backup->newS3StorageIds($storageIds, (bool) $settings['saveToS3'])->isNotEmpty()) {
            Gate::forUser($user ?? auth()->user())->authorize('useTeamCredentials', $resource);
        }
        $backup->fill([
            'team_id' => self::resourceTeamId($resource),
            'frequency' => $settings['frequency'],
            'enabled' => $enabled,
            'save_s3' => $settings['saveToS3'],
            'disable_local_backup' => $settings['disableLocalBackup'],
            'stop_during_backup' => $settings['stopDuringBackup'],
            'retention_amount_locally' => $settings['retentionAmountLocally'],
            'retention_days_locally' => $settings['retentionDaysLocally'],
            'retention_max_storage_locally' => $settings['retentionMaxStorageLocally'],
            'retention_amount_s3' => $settings['retentionAmountS3'],
            'retention_days_s3' => $settings['retentionDaysS3'],
            'retention_max_storage_s3' => $settings['retentionMaxStorageS3'],
            'timeout' => $settings['timeout'],
            'missing_backup_notification_days' => $settings['missingBackupNotificationDays'],
        ]);
        $changedFields = auditChangedFields($backup);
        $backup->save();

        $previousStorageIds = $backup->s3Storages()->pluck('s3_storages.id')->sort()->values()->all();
        $backup->syncS3Storages($storageIds->all());
        if (! $backup->wasRecentlyCreated && $previousStorageIds !== $storageIds->sort()->values()->all()) {
            $changedFields[] = 's3_storages';
        }

        self::auditScheduleSet($backup, $storage, $resource, $changedFields);

        return $backup;
    }

    /**
     * The checks after the rules: the frequency and, with S3 on, a selected usable storage. Returns the field and the
     * message of the first failure, or null.
     *
     * @param  array<int, int|string>  $s3StorageIds
     * @return array{0: string, 1: string}|null
     */
    public static function validationError(LocalPersistentVolume|LocalFileVolume $storage, Model $resource, string $frequency, bool $saveToS3, array $s3StorageIds): ?array
    {
        if (! validate_cron_expression($frequency)) {
            return ['frequency', 'The frequency must be a valid cron or human expression.'];
        }

        if ($saveToS3 && self::selectedS3StorageIds($storage, $resource, $s3StorageIds)->isEmpty()) {
            return ['s3StorageIds', 'Select at least one usable S3 storage owned by your team.'];
        }

        return null;
    }

    /**
     * Turns an existing schedule on or off.
     */
    public static function setEnabled(ScheduledVolumeBackup $backup, LocalPersistentVolume|LocalFileVolume $storage, Model $resource, bool $enabled): void
    {
        $backup->enabled = $enabled;
        $changedFields = auditChangedFields($backup);
        $backup->save();
        self::auditScheduleSet($backup, $storage, $resource, $changedFields);
    }

    /**
     * The submitted destinations that are selectable S3 storages of the resource's team. Others are dropped.
     *
     * @param  array<int, int|string>  $submittedIds
     * @return Collection<int, int>
     */
    public static function selectedS3StorageIds(LocalPersistentVolume|LocalFileVolume $storage, Model $resource, array $submittedIds): Collection
    {
        $submitted = collect($submittedIds)->map(fn ($id): int => (int) $id)->filter()->unique();

        return self::selectableS3Storages($storage, $resource)
            ->whereKey($submitted->all())
            ->pluck('id')
            ->sortBy(fn (int $id): int|false => $submitted->search($id))
            ->values();
    }

    /**
     * Usable storages of the resource's team, plus the current destinations. A destination that is unusable for a
     * while stays selected, so saving other settings does not remove it.
     */
    public static function selectableS3Storages(LocalPersistentVolume|LocalFileVolume $storage, Model $resource): Builder
    {
        $selectedIds = $storage->scheduledBackups()->first()?->selectedS3Storages()->pluck('id')->all() ?? [];

        return S3Storage::query()
            ->where('team_id', self::resourceTeamId($resource))
            ->where(fn (Builder $query) => $query->where('is_usable', true)->orWhereIn('id', $selectedIds));
    }

    /**
     * @return array{team_id: int|null, resource_type: string, resource_uuid: string, resource_name: string, storage_uuid: string|null, backup_uuid: string}
     */
    public static function auditContext(LocalPersistentVolume|LocalFileVolume $storage, Model $resource, string $backupUuid): array
    {
        return [
            'team_id' => $resource->team()?->id,
            'resource_type' => match (true) {
                $resource instanceof Service => 'service',
                $resource instanceof Application => 'application',
                default => 'database',
            },
            'resource_uuid' => $resource->uuid,
            'resource_name' => $resource->name,
            'storage_uuid' => $storage->uuid,
            'backup_uuid' => $backupUuid,
        ];
    }

    /**
     * Records a created schedule, or the changed field names of an updated one.
     *
     * @param  array<int, string>  $changedFields
     */
    private static function auditScheduleSet(ScheduledVolumeBackup $backup, LocalPersistentVolume|LocalFileVolume $storage, Model $resource, array $changedFields): void
    {
        if (! $backup->wasRecentlyCreated && $changedFields === []) {
            return;
        }

        auditLog('ui.volume_backup.schedule_set', [
            ...self::auditContext($storage, $resource, $backup->uuid),
            'created' => $backup->wasRecentlyCreated,
            ...($backup->wasRecentlyCreated ? [] : ['changed_fields' => $changedFields]),
        ]);
    }

    private static function resourceTeamId(Model $resource): int
    {
        return $resource->environment->project->team_id;
    }
}
