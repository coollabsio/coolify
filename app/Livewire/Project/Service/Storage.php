<?php

namespace App\Livewire\Project\Service;

use App\Livewire\Concerns\AuditsStorageChanges;
use App\Livewire\Project\Shared\Storages\All as StorageList;
use App\Models\Application;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\Server;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Support\ValidationPatterns;
use App\Traits\ListensToTeamChannel;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Illuminate\Validation\Rule;
use Livewire\Attributes\Locked;
use Livewire\Component;

class Storage extends Component
{
    use AuditsStorageChanges;
    use AuthorizesRequests;
    use ListensToTeamChannel;

    public $resource;

    public $fileStorage;

    public $isSwarm = false;

    public string $name = '';

    public ?string $existing_volume = null;

    /** @var array<int, string> */
    public array $existingVolumes = [];

    public bool $existingVolumesLoaded = false;

    public string $mount_path = '';

    public string $file_storage_path = '';

    /**
     * Optional host path of a new file mount; empty means the resource directory.
     */
    public string $file_storage_source = '';

    public ?string $file_storage_content = null;

    public string $host_file_storage_source = '';

    public string $host_file_storage_destination = '';

    public string $file_storage_directory_source = '';

    public string $file_storage_directory_destination = '';

    public string $activeTab = 'volumes';

    /**
     * The tabs whose panes are rendered. The view shows the active pane, so a loaded tab opens without a request.
     *
     * @var list<string>
     */
    public array $loadedTabs = [];

    public int $cachedVolumeCount = 0;

    public int $cachedFileCount = 0;

    public int $cachedDirectoryCount = 0;

    /**
     * External Compose volumes that this resource mounts as written and that have no storage entry yet,
     * so the page shows them read-only (see loadExternalVolumes()).
     *
     * @var list<array{key: string, dockerName: string, service: string, mountPaths: list<string>}>
     */
    #[Locked]
    public array $externalVolumes = [];

    public function getListeners()
    {
        return [
            'storageCountsChanged' => 'refreshStorages',
            'addNewVolume',
            ...$this->teamChannelListeners([
                'FileStorageChanged' => 'refreshStoragesFromEvent',
            ]),
        ];
    }

    public function mount()
    {
        if (str($this->resource->getMorphClass())->contains('Standalone')) {
            $this->file_storage_directory_source = database_configuration_dir()."/{$this->resource->uuid}";
        } else {
            $this->file_storage_directory_source = application_configuration_dir()."/{$this->resource->uuid}";
        }

        if ($this->resource->getMorphClass() === Application::class) {
            $this->resource->loadMissing('destination.server', 'environment.project');
            if ($this->resource->destination?->server?->isSwarm()) {
                $this->isSwarm = true;
            }
        }

        // Counts only on mount — child All (volumes) / file list load their own payloads.
        $this->loadVolumeCount();
        $this->loadFileStorageMetaCounts();
        $this->loadExternalVolumes();
        $this->activeTab = $this->resolveDefaultTab();
        $this->loadedTabs = [$this->activeTab];
        $this->fileStorage = collect();
        $this->loadFileStorageForLoadedTabs();
        $this->name = $this->generateDefaultVolumeName();
    }

    public function refreshStoragesFromEvent()
    {
        $this->refreshStorages();
        $this->dispatch('warning', 'File storage changed. Usually it means that the file / directory is already defined on the server, so Coolify set it up for you properly on the UI.');
    }

    public function refreshStorages()
    {
        $hadVolumes = $this->cachedVolumeCount > 0;

        // Avoid loading full volume models onto this parent (child All owns that snapshot).
        $this->resource->unsetRelation('persistentStorages');
        $this->loadVolumeCount();
        $this->loadFileStorageMetaCounts();
        $this->loadExternalVolumes();
        $this->loadFileStorageForLoadedTabs();

        if (in_array('volumes', $this->loadedTabs, true) && $hadVolumes && $this->cachedVolumeCount > 0) {
            $this->dispatch('refreshVolumeList')->to(StorageList::class);
        }
    }

    public function setActiveTab(string $tab): void
    {
        if (! $this->openTab($tab)) {
            return;
        }

        $this->loadFileStorageForLoadedTabs();
    }

    /**
     * Renders the pane of a tab without showing it, so the tab opens at once later. The tabs call it on hover.
     */
    public function preloadTab(string $tab): void
    {
        if (! $this->isTab($tab) || in_array($tab, $this->loadedTabs, true)) {
            $this->skipRender();

            return;
        }

        $this->loadedTabs[] = $tab;
        $this->loadFileStorageForLoadedTabs();
    }

    private function openTab(string $tab): bool
    {
        if (! $this->isTab($tab)) {
            return false;
        }

        $this->activeTab = $tab;
        if (! in_array($tab, $this->loadedTabs, true)) {
            $this->loadedTabs[] = $tab;
        }

        return true;
    }

    private function isTab(string $tab): bool
    {
        return in_array($tab, ['volumes', 'files', 'directories'], true);
    }

    private function resolveDefaultTab(): string
    {
        if ($this->volumeCount > 0) {
            return 'volumes';
        }

        if ($this->fileCount > 0) {
            return 'files';
        }

        if ($this->directoryCount > 0) {
            return 'directories';
        }

        return 'volumes';
    }

    private function loadVolumeCount(): void
    {
        $this->cachedVolumeCount = $this->resource->persistentStorages()->count();
    }

    /**
     * Loads the external volumes that the current Compose file of the resource declares and that the
     * resource mounts as written and that have no storage entry yet. A deployment gives them an external
     * storage entry (see saveComposeExternalVolumeStorage()), and the volume list shows it.
     *
     * Not included:
     * - an external volume for which the resource still has the old storage entry with the generated
     *   name. The parsers keep that old volume, and the storage list shows the entry with a note.
     * - the external volumes of a legacy Compose application (parser version 1 or 2). These parsers
     *   keep the old volume names, and the deployment log shows a warning.
     */
    private function loadExternalVolumes(): void
    {
        $this->externalVolumes = [];
        if (! Gate::allows('view', $this->resource)) {
            return;
        }

        if ($this->resource instanceof Application) {
            if ($this->resource->build_pack !== 'dockercompose' || (int) $this->resource->compose_parsing_version < 3) {
                return;
            }
            $compose = $this->resource->docker_compose_raw;
            $uuid = $this->resource->uuid;
            $serviceName = null;
            $values = composeVolumeSourceVariables($this->resource);
        } elseif ($this->resource instanceof ServiceApplication || $this->resource instanceof ServiceDatabase) {
            $compose = $this->resource->service?->docker_compose_raw;
            $uuid = $this->resource->service?->uuid;
            $serviceName = $this->resource->name;
            $values = $this->resource->service ? composeVolumeSourceVariables($this->resource->service) : [];
        } else {
            return;
        }

        $storages = $this->resource->persistentStorages()->get(['name', 'mount_path', 'is_external']);
        $storageNames = $storages->pluck('name')->all();
        $externalMountPaths = $storages->where('is_external', true)->pluck('mount_path')->all();
        $this->externalVolumes = collect(composeExternalVolumeMounts($compose, $values))
            ->when($serviceName !== null, fn ($mounts) => $mounts->where('service', $serviceName))
            ->reject(fn (array $mount): bool => in_array("{$uuid}_".Str::slug($mount['key'], '-'), $storageNames, true))
            // A deployment gives the volume an external storage entry, which the volume list shows with its backup.
            ->reject(fn (array $mount): bool => array_diff(array_map(fn (string $path): string => str($path)->start('/')->value(), $mount['mountPaths']), $externalMountPaths) === [])
            ->values()
            ->all();
    }

    /**
     * Counts only — avoids loading file contents into the Livewire snapshot on the volumes tab.
     */
    private function loadFileStorageMetaCounts(): void
    {
        $this->cachedFileCount = $this->resource->fileStorages()->where('is_directory', false)->count();
        $this->cachedDirectoryCount = $this->resource->fileStorages()->where('is_directory', true)->count();
    }

    /**
     * Loads the file and directory mounts of the loaded tabs. Only the files tab loads file content.
     */
    private function loadFileStorageForLoadedTabs(): void
    {
        $loadsFiles = in_array('files', $this->loadedTabs, true);
        $loadsDirectories = in_array('directories', $this->loadedTabs, true);
        if (! $loadsFiles && ! $loadsDirectories) {
            // Keep the snapshot small while only the volumes tab is loaded.
            $this->fileStorage = collect();

            return;
        }

        $query = $this->resource->fileStorages();
        if (! $loadsFiles || ! $loadsDirectories) {
            $query->where('is_directory', $loadsDirectories);
        }

        $this->fileStorage = $query->get()->each(function (LocalFileVolume $fs): void {
            if ($fs->is_directory) {
                $fs->content = null;

                return;
            }

            if (strlen((string) $fs->content) > LocalFileVolume::MAX_CONTENT_SIZE) {
                $fs->content = LocalFileVolume::TOO_LARGE_PLACEHOLDER;
            }
        });
    }

    public function getFilesProperty()
    {
        return collect($this->fileStorage)->where('is_directory', false);
    }

    public function getDirectoriesProperty()
    {
        return collect($this->fileStorage)->where('is_directory', true);
    }

    /**
     * The reason why the resource cannot get a volume mount, or null if it can.
     */
    public function getVolumeUnavailableReasonProperty(): ?string
    {
        return $this->resource instanceof Application ? $this->resource->persistentStorageUnavailableReason() : null;
    }

    public function getVolumeCountProperty()
    {
        return $this->cachedVolumeCount;
    }

    public function getFileCountProperty()
    {
        return $this->cachedFileCount;
    }

    public function getDirectoryCountProperty()
    {
        return $this->cachedDirectoryCount;
    }

    public function submitPersistentVolume()
    {
        try {
            $this->authorize('update', $this->resource);

            if (filled($this->existing_volume)) {
                $this->existingVolumes = $this->existingVolumesOnServer();
                $this->existingVolumesLoaded = true;
            }

            $this->validate([
                'name' => ValidationPatterns::volumeNameRules(required: blank($this->existing_volume)),
                'existing_volume' => [
                    ...ValidationPatterns::volumeNameRules(required: false),
                    Rule::in($this->existingVolumes),
                ],
                'mount_path' => ['required', ...ValidationPatterns::volumeMountPathRules()],
            ], array_merge(ValidationPatterns::volumeNameMessages(), ValidationPatterns::volumeMountPathMessages(), [
                'existing_volume.in' => 'The selected volume is not available on this server.',
                'existing_volume.regex' => 'The selected volume has an invalid Docker volume name.',
            ]));

            if ($reason = $this->volumeUnavailableReason) {
                $this->dispatch('error', 'Failed to add volume.', $reason);

                return;
            }

            $name = filled($this->existing_volume)
                ? $this->existing_volume
                : $this->resource->uuid.'-'.$this->name;

            $volume = new LocalPersistentVolume([
                'name' => $name,
                'mount_path' => $this->mount_path,
                'host_path' => null,
                'resource_id' => $this->resource->id,
                'resource_type' => $this->resource->getMorphClass(),
                'is_external' => filled($this->existing_volume),
                'is_preview_suffix_enabled' => blank($this->existing_volume),
            ]);
            if ($volume->hasDuplicateName()) {
                $this->addError(filled($this->existing_volume) ? 'existing_volume' : 'name', 'The name is in use by another volume of this resource.');

                return;
            }
            $volume->save();
            $this->auditStorageChange($this->resource, 'created', $volume);
            $this->existingVolumes = array_values(array_diff($this->existingVolumes, [$name]));
            $this->clearForm();
            $this->openTab('volumes');
            $this->refreshStorages();
            $this->dispatch('configurationChanged');
            $this->dispatch('success', 'Volume added successfully');
            $this->dispatch('closeStorageModal', 'volume');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function loadExistingVolumes(): void
    {
        try {
            $this->authorize('update', $this->resource);

            $this->existingVolumes = $this->existingVolumesOnServer();
        } catch (\Throwable $e) {
            handleError($e, $this);
        } finally {
            $this->existingVolumesLoaded = true;
        }
    }

    public function submitFileStorage()
    {
        try {
            $this->authorize('update', $this->resource);

            $this->validate([
                'file_storage_path' => 'required|string',
                'file_storage_source' => 'nullable|string',
                'file_storage_content' => 'nullable|string',
            ]);

            $this->file_storage_path = validateFileMountPath($this->file_storage_path, 'file storage path');

            if (filled($this->file_storage_source)) {
                $fs_path = LocalFileVolume::resolveHostPath($this->fileStorageHostPath(), $this->file_storage_source, 'file storage source path');
                LocalFileVolume::assertHostPathOnServer($this->fileStorageHostPath(), $fs_path, $this->storageServer(), isDirectory: false);
            } else {
                $fs_path = confineFileMountPath($this->fileStorageHostPath(), $this->file_storage_path, 'file storage path');
            }

            $fileVolume = LocalFileVolume::create([
                'fs_path' => $fs_path,
                'mount_path' => $this->file_storage_path,
                'content' => $this->file_storage_content,
                'is_directory' => false,
                'resource_id' => $this->resource->id,
                'resource_type' => get_class($this->resource),
            ]);
            $this->auditStorageChange($this->resource, 'created', $fileVolume);

            $this->clearForm();
            $this->openTab('files');
            $this->refreshStorages();
            $this->dispatch('configurationChanged');
            $this->dispatch('success', 'File mount added successfully');
            $this->dispatch('closeStorageModal', 'file');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function submitHostFileStorage()
    {
        try {
            $this->authorize('update', $this->resource);

            $this->validate([
                'host_file_storage_source' => 'required|string',
                'host_file_storage_destination' => 'required|string',
            ]);

            $this->host_file_storage_source = validateHostFileMountPath($this->host_file_storage_source, 'host file source path');
            $this->host_file_storage_destination = validateFileMountPath($this->host_file_storage_destination, 'host file destination path');

            $hostFileVolume = LocalFileVolume::create([
                'fs_path' => $this->host_file_storage_source,
                'mount_path' => $this->host_file_storage_destination,
                'content' => null,
                'is_directory' => false,
                'is_host_file' => true,
                'resource_id' => $this->resource->id,
                'resource_type' => get_class($this->resource),
            ]);
            $this->auditStorageChange($this->resource, 'created', $hostFileVolume);

            $this->clearForm();
            $this->openTab('files');
            $this->refreshStorages();
            $this->dispatch('configurationChanged');
            $this->dispatch('success', 'Host file mount added successfully');
            $this->dispatch('closeStorageModal', 'host-file');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function submitFileStorageDirectory()
    {
        try {
            $this->authorize('update', $this->resource);

            $this->validate([
                'file_storage_directory_source' => 'required|string',
                'file_storage_directory_destination' => 'required|string',
            ]);

            $this->file_storage_directory_source = LocalFileVolume::resolveHostPath(
                $this->fileStorageHostPath(),
                $this->file_storage_directory_source,
                'storage source path'
            );
            $this->file_storage_directory_destination = validateFileMountPath(
                $this->file_storage_directory_destination,
                'storage destination path'
            );
            LocalFileVolume::assertHostPathOnServer($this->fileStorageHostPath(), $this->file_storage_directory_source, $this->storageServer(), isDirectory: true);

            $directoryVolume = LocalFileVolume::create([
                'fs_path' => $this->file_storage_directory_source,
                'mount_path' => $this->file_storage_directory_destination,
                'is_directory' => true,
                'resource_id' => $this->resource->id,
                'resource_type' => get_class($this->resource),
            ]);
            $this->auditStorageChange($this->resource, 'created', $directoryVolume);

            $this->clearForm();
            $this->openTab('directories');
            $this->refreshStorages();
            $this->dispatch('configurationChanged');
            $this->dispatch('success', 'Directory mount added successfully');
            $this->dispatch('closeStorageModal', 'directory');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function clearForm()
    {
        $this->name = $this->generateDefaultVolumeName();
        $this->existing_volume = null;
        $this->mount_path = '';
        $this->file_storage_path = '';
        $this->file_storage_source = '';
        $this->file_storage_content = null;
        $this->file_storage_directory_destination = '';
        $this->host_file_storage_source = '';
        $this->host_file_storage_destination = '';

        if (str($this->resource->getMorphClass())->contains('Standalone')) {
            $this->file_storage_directory_source = database_configuration_dir()."/{$this->resource->uuid}";
        } else {
            $this->file_storage_directory_source = application_configuration_dir()."/{$this->resource->uuid}";
        }
    }

    /**
     * The Docker volumes of the resource server that a resource can mount. The volumes of Coolify
     * itself (for example coolify-db and coolify-redis) and the volumes that this resource already
     * mounts are not in the list.
     *
     * @return array<int, string>
     */
    private function existingVolumesOnServer(): array
    {
        $output = instant_remote_process(
            ["docker volume ls --format '{{.Name}}'"],
            $this->storageServer(),
            throwError: false,
        );

        if ($output === null) {
            throw new \Exception('Could not load Docker volumes from the server.');
        }

        return collect(preg_split('/\r\n|\r|\n/', $output))
            ->map(fn (string $volume): string => trim($volume))
            ->filter(fn (string $volume): bool => preg_match(ValidationPatterns::VOLUME_NAME_PATTERN, $volume) === 1)
            ->reject(fn (string $volume): bool => preg_match('/^coolify(?:[-_.]|$)/i', $volume) === 1)
            ->diff($this->resource->persistentStorages()->pluck('name'))
            ->unique()
            ->sort()
            ->values()
            ->all();
    }

    public function fileStorageHostPath(): string
    {
        if (method_exists($this->resource, 'workdir')) {
            return $this->resource->workdir();
        }

        if ($this->resource->getMorphClass() === Application::class) {
            return application_configuration_dir().'/'.$this->resource->uuid;
        }

        if (str($this->resource->getMorphClass())->contains('Standalone')) {
            return database_configuration_dir().'/'.$this->resource->uuid;
        }

        throw new \Exception('No valid resource type for file mount storage type!');
    }

    private function generateDefaultVolumeName(): string
    {
        $name = str($this->resource->name)->slug()->value();

        return ($name ?: 'volume').'-data';
    }

    private function storageServer(): Server
    {
        return $this->resource->service?->server ?? $this->resource->destination->server;
    }

    public function fileStoragePreviewPath(): string
    {
        $source = str($this->file_storage_source)->trim();
        if ($source->isNotEmpty()) {
            return $source->startsWith('/') ? $source->value() : $this->fileStorageHostPath().'/'.preg_replace('#^\./#', '', $source->value());
        }

        $path = str($this->file_storage_path)->trim();

        if ($path->isEmpty()) {
            return $this->fileStorageHostPath().'/';
        }

        return $this->fileStorageHostPath().$path->start('/')->value();
    }

    public function render()
    {
        return view('livewire.project.service.storage');
    }
}
