<?php

namespace App\Livewire\Storage;

use App\Actions\Storage\ReplaceBackupS3Storage;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledVolumeBackup;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class Resources extends Component
{
    use AuthorizesRequests;

    public S3Storage $storage;

    public array $selectedStorages = [];

    public array $selectedVolumeStorages = [];

    public function mount(): void
    {
        $this->authorize('view', $this->storage);

        $backups = $this->backupsUsingStorage(ScheduledDatabaseBackup::query())
            ->where('save_s3', true)
            ->get();

        foreach ($backups as $backup) {
            $this->selectedStorages[$backup->id] = $this->storage->id;
        }

        $this->backupsUsingStorage(ScheduledVolumeBackup::query())
            ->where('save_s3', true)
            ->each(function (ScheduledVolumeBackup $backup): void {
                $this->selectedVolumeStorages[$backup->id] = $this->storage->id;
            });
    }

    public function disableS3(int $backupId): void
    {
        $this->authorize('update', $this->storage);

        $backup = $this->backupsUsingStorage(ScheduledDatabaseBackup::query())
            ->whereKey($backupId)
            ->firstOrFail();

        ReplaceBackupS3Storage::run($this->storage, $backup, null);
        unset($this->selectedStorages[$backupId]);

        $this->dispatch('success', 'Storage removed.', $backup->save_s3
            ? 'This storage was removed from the schedule destinations.'
            : 'S3 backup has been disabled for this schedule.');
    }

    public function moveBackup(int $backupId): void
    {
        $this->authorize('update', $this->storage);

        $backup = $this->backupsUsingStorage(ScheduledDatabaseBackup::query())
            ->whereKey($backupId)
            ->firstOrFail();
        $newStorageId = $this->selectedStorages[$backupId] ?? null;

        if (! $newStorageId || (int) $newStorageId === $this->storage->id) {
            $this->dispatch('error', 'No change.', 'The backup is already using this storage.');

            return;
        }

        $newStorage = S3Storage::where('id', $newStorageId)
            ->where('team_id', $this->storage->team_id)
            ->first();

        if (! $newStorage) {
            $this->dispatch('error', 'Storage not found.');

            return;
        }

        $this->authorize('update', $newStorage);

        ReplaceBackupS3Storage::run($this->storage, $backup, $newStorage);
        unset($this->selectedStorages[$backupId]);

        $this->dispatch('success', 'Backup moved.', "Moved to {$newStorage->name}.");
    }

    public function disableVolumeS3(int $backupId): void
    {
        $this->authorize('update', $this->storage);

        $backup = $this->backupsUsingStorage(ScheduledVolumeBackup::query())
            ->whereKey($backupId)
            ->firstOrFail();

        ReplaceBackupS3Storage::run($this->storage, $backup, null);
        unset($this->selectedVolumeStorages[$backupId]);

        $this->dispatch('success', 'Storage removed.', $backup->save_s3
            ? 'This storage was removed from the schedule destinations.'
            : 'S3 backup has been disabled for this schedule.');
    }

    public function moveVolumeBackup(int $backupId): void
    {
        $this->authorize('update', $this->storage);

        $backup = $this->backupsUsingStorage(ScheduledVolumeBackup::query())
            ->whereKey($backupId)
            ->firstOrFail();
        $newStorageId = $this->selectedVolumeStorages[$backupId] ?? null;

        if (! $newStorageId || (int) $newStorageId === $this->storage->id) {
            $this->dispatch('error', 'No change.', 'The backup is already using this storage.');

            return;
        }

        $newStorage = S3Storage::query()
            ->where('id', $newStorageId)
            ->where('team_id', $this->storage->team_id)
            ->first();

        if (! $newStorage) {
            $this->dispatch('error', 'Storage not found.');

            return;
        }

        $this->authorize('update', $newStorage);

        ReplaceBackupS3Storage::run($this->storage, $backup, $newStorage);
        unset($this->selectedVolumeStorages[$backupId]);

        $this->dispatch('success', 'Backup moved.', "Moved to {$newStorage->name}.");
    }

    /**
     * Schedules that have this storage among their destinations.
     *
     * @template TModel of ScheduledDatabaseBackup|ScheduledVolumeBackup
     *
     * @param  Builder<TModel>  $query
     * @return Builder<TModel>
     */
    private function backupsUsingStorage(Builder $query): Builder
    {
        return ReplaceBackupS3Storage::backupsUsingStorage($this->storage, $query);
    }

    public function render()
    {
        $backups = $this->backupsUsingStorage(ScheduledDatabaseBackup::query())
            ->where('save_s3', true)
            ->with('database')
            ->get()
            ->groupBy(fn ($backup) => $backup->database_type.'-'.$backup->database_id);

        $allStorages = S3Storage::where('team_id', $this->storage->team_id)
            ->orderBy('name')
            ->get(['id', 'name', 'is_usable']);

        $volumeBackups = $this->backupsUsingStorage(ScheduledVolumeBackup::query())
            ->where('save_s3', true)
            ->with('backupable.resource')
            ->get();

        return view('livewire.storage.resources', [
            'groupedBackups' => $backups,
            'volumeBackups' => $volumeBackups,
            'allStorages' => $allStorages,
        ]);
    }
}
