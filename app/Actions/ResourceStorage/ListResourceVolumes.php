<?php

namespace App\Actions\ResourceStorage;

use App\Models\Application;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\ScheduledVolumeBackup;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The volume table of Livewire Project\Shared\Storages\All and of the Svelte persistent storage section: the rows
 * (form state and flags), and the backup badge of each volume. Loads the volumes onto the resource
 * (`persistentStorages`, sorted by id). The caller authorizes `view`.
 */
class ListResourceVolumes
{
    use AsAction;

    /**
     * @return array{forms: array<int, array<string, mixed>>, volumeBackupMeta: array<int, array{enabled: bool, s3: bool, url: ?string}>}
     */
    public function handle(Model $resource, bool $canUpdate, bool $checkUsage = true): array
    {
        $resource->refresh();
        $resource->unsetRelation('persistentStorages');
        $resource->load(['persistentStorages' => fn ($query) => $query->with('standaloneSqlite')->orderBy('id')]);

        foreach ($resource->persistentStorages as $storage) {
            $storage->setRelation('resource', $resource);
        }

        if ($resource instanceof Application) {
            $resource->loadMissing('environment.project');
        }

        $forms = $this->forms($resource, $canUpdate);

        return [
            'forms' => $checkUsage ? $this->staleVolumeContainers($resource, $forms) : $forms,
            'volumeBackupMeta' => $this->volumeBackupMeta($resource),
        ];
    }

    public static function isComposeOrService(Model $resource): bool
    {
        return $resource->type() === 'service' || data_get($resource, 'build_pack') === 'dockercompose';
    }

    public static function showBackupAction(Model $resource): bool
    {
        return $resource instanceof Application
            || $resource instanceof ServiceApplication
            || $resource instanceof ServiceDatabase;
    }

    public static function supportsPreviewSuffix(Model $resource): bool
    {
        return $resource instanceof Application
            && $resource->git_based()
            && filled($resource->git_repository)
            && ! ($resource->build_pack === 'dockercompose' && (int) $resource->compose_parsing_version < 3);
    }

    /**
     * @return array<int, array<string, mixed>>
     */
    private function forms(Model $resource, bool $canUpdate): array
    {
        $isComposeOrService = self::isComposeOrService($resource);
        $forms = [];
        foreach ($resource->persistentStorages->sortBy('id') as $storage) {
            $ignoresDriverOptions = $isComposeOrService && $storage->ignoresComposeDriverOptionsOfDeclaration();
            $forms[$storage->id] = [
                'name' => $storage->name,
                'mountPath' => $storage->mount_path,
                'savedName' => $storage->name,
                'savedMountPath' => $storage->mount_path,
                'isPreviewSuffixEnabled' => (bool) ($storage->is_preview_suffix_enabled ?? true),
                'isReadOnly' => $storage->shouldBeReadOnlyInUI() || ! $canUpdate,
                'isShared' => $storage->isSharedWithAnotherResource(),
                'isExternal' => (bool) $storage->is_external,
                'canDeleteStale' => $canUpdate
                    && ($storage->isServiceResource() || $storage->isDockerComposeResource())
                    && ! $ignoresDriverOptions
                    && ! $storage->isDeclaredInCompose(),
                'canDeleteToApplyDriverOptions' => $canUpdate && $ignoresDriverOptions,
                'replacedExternalVolume' => $isComposeOrService ? $storage->replacedExternalComposeVolume() : null,
                'replacedHostPath' => $isComposeOrService ? $storage->replacedComposeHostPath() : null,
                'ignoresDriverOptions' => $ignoresDriverOptions,
                'usedByContainers' => [],
            ];
        }

        return $forms;
    }

    /**
     * Finds the containers that still use a stale volume. Docker Compose can keep such a volume
     * in a container after the line was removed from the Compose file. After the entry is
     * deleted, the next deployment starts that container without the data (#6875).
     *
     * @param  array<int, array<string, mixed>>  $forms
     * @return array<int, array<string, mixed>>
     */
    private function staleVolumeContainers(Model $resource, array $forms): array
    {
        $staleNames = collect($forms)->filter(fn (array $form) => $form['canDeleteStale'])->pluck('name');
        if ($staleNames->isEmpty()) {
            return $forms;
        }
        $server = $resource instanceof Application
            ? $resource->destination->server
            : $resource->service->server;
        try {
            $output = (string) instant_remote_process([remoteCommandWithTimeout("docker ps -a --no-trunc --format '{{.Names}} {{.Mounts}}'", 30)], $server, false, timeout: 45, maxAttempts: 1);
        } catch (\Throwable) {
            return $forms;
        }
        $containers = collect(preg_split('/\R/', trim($output)))->filter()->mapWithKeys(function (string $line) {
            [$name, $mounts] = array_pad(explode(' ', $line, 2), 2, '');

            return [$name => explode(',', $mounts)];
        });
        foreach ($forms as $id => $form) {
            if ($form['canDeleteStale']) {
                $forms[$id]['usedByContainers'] = $containers
                    ->filter(fn (array $mounts) => in_array($form['name'], $mounts, true))
                    ->keys()
                    ->values()
                    ->all();
            }
        }

        return $forms;
    }

    /**
     * @return array<int, array{enabled: bool, s3: bool, url: ?string}>
     */
    private function volumeBackupMeta(Model $resource): array
    {
        $meta = [];

        if (! self::showBackupAction($resource)) {
            return $meta;
        }

        $storages = $resource->persistentStorages;
        if ($storages->isEmpty()) {
            return $meta;
        }

        $volumeMorph = (new LocalPersistentVolume)->getMorphClass();
        $directoryMorph = (new LocalFileVolume)->getMorphClass();
        $volumeIds = $storages->pluck('id');

        $volumeBackups = ScheduledVolumeBackup::query()
            ->where('backupable_type', $volumeMorph)
            ->whereIn('backupable_id', $volumeIds)
            ->get()
            ->keyBy('backupable_id');

        $directoryIds = LocalFileVolume::query()
            ->where('resource_id', $resource->id)
            ->where('resource_type', $resource->getMorphClass())
            ->where('is_directory', true)
            ->where('is_host_file', false)
            ->pluck('id');

        $totalResourceBackups = ScheduledVolumeBackup::query()
            ->where(function ($query) use ($volumeMorph, $volumeIds, $directoryMorph, $directoryIds): void {
                $query->where(function ($query) use ($volumeMorph, $volumeIds): void {
                    $query->where('backupable_type', $volumeMorph)
                        ->whereIn('backupable_id', $volumeIds);
                })->orWhere(function ($query) use ($directoryMorph, $directoryIds): void {
                    $query->where('backupable_type', $directoryMorph)
                        ->whereIn('backupable_id', $directoryIds);
                });
            })
            ->count();

        $service = $resource instanceof Application ? null : $resource->service;
        $parameters = $service ? [
            'project_uuid' => $service->project()->uuid,
            'environment_uuid' => $service->environment->uuid,
            'service_uuid' => $service->uuid,
        ] : [
            'project_uuid' => $resource->project()->uuid,
            'environment_uuid' => $resource->environment->uuid,
            'application_uuid' => $resource->uuid,
        ];

        foreach ($storages as $storage) {
            $backup = $volumeBackups->get($storage->id);
            $enabled = (bool) ($backup?->enabled);
            $url = null;

            if ($enabled && $backup) {
                $routePrefix = $service ? 'project.service.volume-backups' : 'project.application.backup';
                $url = $totalResourceBackups > 1
                    ? route($routePrefix.'.index', [...$parameters, 'search' => $storage->name])
                    : route($routePrefix.'.show', [...$parameters, 'backup_uuid' => $backup->uuid]);
            }

            $meta[(int) $storage->id] = [
                'enabled' => $enabled,
                's3' => $enabled && (bool) $backup?->save_s3,
                'url' => $url,
            ];
        }

        return $meta;
    }
}
