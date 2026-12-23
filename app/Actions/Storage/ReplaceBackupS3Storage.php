<?php

namespace App\Actions\Storage;

use App\Models\Application;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledVolumeBackup;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use Illuminate\Database\Eloquent\Builder;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Replaces a storage in the destinations of a backup schedule with another storage, or removes it, and writes the
 * audit log. S3 backups turn off when no destination remains. The storage "Resources" page (Livewire\Storage\Resources)
 * and its Svelte version (Web\Storage\StorageShowController) use this action. The caller authorizes `update` on both
 * storages and finds the schedule with backupsUsingStorage().
 */
class ReplaceBackupS3Storage
{
    use AsAction;

    public function handle(S3Storage $storage, ScheduledDatabaseBackup|ScheduledVolumeBackup $backup, ?S3Storage $newStorage): void
    {
        $changedFields = $this->replaceStorage($storage, $backup, $newStorage?->id);

        if ($backup instanceof ScheduledDatabaseBackup) {
            $this->auditDatabaseBackupUpdated($storage, $backup, $changedFields);
        } else {
            $this->auditVolumeBackupUpdated($storage, $backup, $changedFields);
        }
    }

    /**
     * Schedules that have this storage among their destinations.
     *
     * @template TModel of ScheduledDatabaseBackup|ScheduledVolumeBackup
     *
     * @param  Builder<TModel>  $query
     * @return Builder<TModel>
     */
    public static function backupsUsingStorage(S3Storage $storage, Builder $query): Builder
    {
        return $query->usingS3Storage($storage->id);
    }

    /**
     * Replaces this storage in the destinations of a schedule, or removes it when no replacement is given. S3 backups
     * turn off when no destination remains.
     *
     * @return array<int, string> Names of the changed backup fields.
     */
    private function replaceStorage(S3Storage $storage, ScheduledDatabaseBackup|ScheduledVolumeBackup $backup, ?int $newStorageId): array
    {
        $storageIds = $backup->selectedS3Storages()
            ->pluck('id')
            ->map(fn (int $id): ?int => $id === $storage->id ? $newStorageId : $id)
            ->filter()
            ->unique()
            ->values();
        $previousPrimaryId = $backup->s3_storage_id;

        $backup->syncS3Storages($storageIds->all());

        $changedFields = ['s3_storages'];
        if ($backup->s3_storage_id !== $previousPrimaryId) {
            $changedFields[] = 's3_storage_id';
        }
        if ($storageIds->isEmpty() && $backup->save_s3) {
            $backup->update(['save_s3' => false]);
            $changedFields[] = 'save_s3';
        }

        return $changedFields;
    }

    /**
     * @param  array<int, string>  $changedFields
     */
    private function auditDatabaseBackupUpdated(S3Storage $storage, ScheduledDatabaseBackup $backup, array $changedFields): void
    {
        if ($changedFields === []) {
            return;
        }

        $database = $backup->database;
        auditLog('ui.database.backup_schedule_updated', [
            'team_id' => $storage->team_id,
            'database_uuid' => $database?->uuid,
            'database_name' => $database?->name,
            'backup_uuid' => $backup->uuid,
            'changed_fields' => $changedFields,
        ]);
    }

    /**
     * @param  array<int, string>  $changedFields
     */
    private function auditVolumeBackupUpdated(S3Storage $storage, ScheduledVolumeBackup $backup, array $changedFields): void
    {
        if ($changedFields === []) {
            return;
        }

        $resource = $backup->targetResource();
        if ($resource instanceof ServiceApplication || $resource instanceof ServiceDatabase) {
            $resource = $resource->service;
        }

        auditLog('ui.volume_backup.schedule_set', [
            'team_id' => $storage->team_id,
            'resource_type' => match (true) {
                $resource instanceof Application => 'application',
                $resource instanceof Service => 'service',
                default => 'database',
            },
            'resource_uuid' => $resource?->uuid,
            'resource_name' => $resource?->name,
            'storage_uuid' => $backup->backupable?->uuid,
            'backup_uuid' => $backup->uuid,
            'changed_fields' => $changedFields,
        ]);
    }
}
