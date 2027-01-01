<?php

namespace App\Actions\VolumeBackup;

use App\Models\Application;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\ScheduledVolumeBackup;
use App\Models\Service;
use Illuminate\Support\Collection;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "New scheduled backup" of an application or a service: creates the backup schedule of a volume or directory, or
 * updates the frequency of its existing schedule (each target has one). Livewire Project\Application\Backup\Create,
 * Project\Service\VolumeBackup\Create, and the Svelte backup pages use it. The caller authorizes `update` on the
 * resource, validates the frequency, and resolves the target with target().
 */
class CreateVolumeBackupSchedule
{
    use AsAction;

    public function handle(Application|Service $resource, LocalPersistentVolume|LocalFileVolume $target, string $frequency): ScheduledVolumeBackup
    {
        $backup = $target->scheduledBackups()->firstOrNew();
        $backup->fill([
            'team_id' => $resource->environment->project->team_id,
            'frequency' => $frequency,
            'enabled' => true,
        ]);
        $changedFields = auditChangedFields($backup);
        $backup->save();
        if ($backup->wasRecentlyCreated || $changedFields !== []) {
            auditLog('ui.volume_backup.schedule_set', [
                'team_id' => $backup->team_id,
                'resource_type' => $resource instanceof Service ? 'service' : 'application',
                'resource_uuid' => $resource->uuid,
                'resource_name' => $resource->name,
                'storage_uuid' => $target->uuid,
                'backup_uuid' => $backup->uuid,
                'created' => $backup->wasRecentlyCreated,
                ...($backup->wasRecentlyCreated ? [] : ['changed_fields' => $changedFields]),
            ]);
        }

        return $backup;
    }

    /**
     * True when the application has a volume or a directory mount that a schedule can back up (targets()).
     */
    public static function hasTargets(Application $application): bool
    {
        return $application->persistentStorages()->exists()
            || $application->fileStorages()->where('is_directory', true)->where('is_host_file', false)->exists();
    }

    /**
     * The volumes and directories of the resource that can get a schedule, as `{key, type, name}` (key
     * `volume:<id>` or `directory:<id>`). A service lists those of its applications and databases.
     *
     * @return Collection<int, array{key: string, type: string, name: string}>
     */
    public static function targets(Application|Service $resource): Collection
    {
        if ($resource instanceof Application) {
            $volumes = $resource->persistentStorages()
                ->reorder('name')
                ->get()
                ->map(fn (LocalPersistentVolume $volume): array => [
                    'key' => 'volume:'.$volume->id,
                    'type' => 'Volume',
                    'name' => $volume->name,
                ]);
            $directories = $resource->fileStorages()
                ->where('is_directory', true)
                ->where('is_host_file', false)
                ->reorder('fs_path')
                ->get()
                ->map(fn (LocalFileVolume $directory): array => [
                    'key' => 'directory:'.$directory->id,
                    'type' => 'Directory',
                    'name' => $directory->fs_path,
                ]);

            return collect($volumes->concat($directories)->all())->values();
        }

        $targets = collect();
        foreach ($resource->applications()->get()->concat($resource->databases()->get()) as $child) {
            $label = str($child->name)->headline();
            $targets->push(...$child->persistentStorages()->reorder('name')->get()->map(fn (LocalPersistentVolume $volume): array => [
                'key' => 'volume:'.$volume->id,
                'type' => $label,
                'name' => str($volume->name)->after($resource->uuid.'_')->value(),
            ]));
            $targets->push(...$child->fileStorages()
                ->where('is_directory', true)
                ->where('is_host_file', false)
                ->reorder('fs_path')
                ->get()
                ->map(fn (LocalFileVolume $directory): array => [
                    'key' => 'directory:'.$directory->id,
                    'type' => $label,
                    'name' => $directory->fs_path.' (directory)',
                ]));
        }

        return $targets->values();
    }

    /**
     * The volume or directory of a target key that belongs to the resource, or null.
     */
    public static function target(Application|Service $resource, ?string $targetKey): LocalPersistentVolume|LocalFileVolume|null
    {
        [$type, $id] = array_pad(explode(':', (string) $targetKey, 2), 2, null);
        if (! ctype_digit((string) $id)) {
            return null;
        }

        if ($resource instanceof Application) {
            return match ($type) {
                'volume' => $resource->persistentStorages()->whereKey((int) $id)->first(),
                'directory' => $resource->fileStorages()
                    ->whereKey((int) $id)
                    ->where('is_directory', true)
                    ->where('is_host_file', false)
                    ->first(),
                default => null,
            };
        }

        if (! in_array($type, ['volume', 'directory'], true)) {
            return null;
        }
        $target = ($type === 'volume' ? LocalPersistentVolume::query() : LocalFileVolume::query())->find((int) $id);
        if (! $target || ($type === 'directory' && (! $target->is_directory || $target->is_host_file))) {
            return null;
        }

        return $target->resource?->service_id === $resource->id ? $target : null;
    }
}
