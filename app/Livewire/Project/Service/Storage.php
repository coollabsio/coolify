<?php

namespace App\Livewire\Project\Service;

use App\Actions\ResourceStorage\AddDirectoryMount;
use App\Actions\ResourceStorage\AddFileMount;
use App\Actions\ResourceStorage\AddHostFileMount;
use App\Actions\ResourceStorage\AddVolumeMount;
use App\Livewire\Project\Shared\Storages\All as StorageList;
use App\Models\Application;
use App\Models\LocalFileVolume;
use App\Support\ResourceStorageMounts;
use App\Traits\ListensToTeamChannel;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Component;

class Storage extends Component
{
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
        $this->file_storage_directory_source = ResourceStorageMounts::defaultDirectorySource($this->resource);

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
        $this->externalVolumes = ResourceStorageMounts::externalVolumes($this->resource);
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
                $this->existingVolumes = ResourceStorageMounts::existingVolumesOnServer($this->resource);
                $this->existingVolumesLoaded = true;
            }

            $this->validate(AddVolumeMount::rules($this->existing_volume, $this->existingVolumes), AddVolumeMount::messages());

            if ($reason = $this->volumeUnavailableReason) {
                $this->dispatch('error', 'Failed to add volume.', $reason);

                return;
            }

            $volume = AddVolumeMount::run($this->resource, $this->name, $this->mount_path, $this->existing_volume);
            if (! $volume) {
                $this->addError(filled($this->existing_volume) ? 'existing_volume' : 'name', AddVolumeMount::DUPLICATE_NAME);

                return;
            }
            $this->existingVolumes = array_values(array_diff($this->existingVolumes, [$volume->name]));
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

            $this->existingVolumes = ResourceStorageMounts::existingVolumesOnServer($this->resource);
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

            $this->validate(AddFileMount::rules());

            $this->file_storage_path = validateFileMountPath($this->file_storage_path, 'file storage path');

            AddFileMount::run($this->resource, $this->file_storage_path, $this->file_storage_source, $this->file_storage_content);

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

            $this->validate(AddHostFileMount::rules());

            $this->host_file_storage_source = validateHostFileMountPath($this->host_file_storage_source, 'host file source path');
            $this->host_file_storage_destination = validateFileMountPath($this->host_file_storage_destination, 'host file destination path');

            AddHostFileMount::run($this->resource, $this->host_file_storage_source, $this->host_file_storage_destination);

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

            $this->validate(AddDirectoryMount::rules());

            $this->file_storage_directory_source = LocalFileVolume::resolveHostPath(
                $this->fileStorageHostPath(),
                $this->file_storage_directory_source,
                'storage source path'
            );
            $this->file_storage_directory_destination = validateFileMountPath(
                $this->file_storage_directory_destination,
                'storage destination path'
            );

            AddDirectoryMount::run($this->resource, $this->file_storage_directory_source, $this->file_storage_directory_destination);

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
        $this->file_storage_directory_source = ResourceStorageMounts::defaultDirectorySource($this->resource);
    }

    public function fileStorageHostPath(): string
    {
        return ResourceStorageMounts::hostPath($this->resource);
    }

    private function generateDefaultVolumeName(): string
    {
        return ResourceStorageMounts::defaultVolumeName($this->resource);
    }

    public function fileStoragePreviewPath(): string
    {
        return ResourceStorageMounts::filePreviewPath($this->resource, $this->file_storage_path, $this->file_storage_source);
    }

    public function render()
    {
        return view('livewire.project.service.storage');
    }
}
