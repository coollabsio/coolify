<?php

namespace App\Livewire\Project\Service;

use App\Actions\ResourceStorage\FileStorageMount;
use App\Models\Application;
use App\Models\LocalFileVolume;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneInfluxdb;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\StandaloneSqlite;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Attributes\On;
use Livewire\Attributes\Validate;
use Livewire\Component;

class FileStorage extends Component
{
    use AuthorizesRequests;

    public LocalFileVolume $fileStorage;

    public ServiceApplication|StandaloneRedis|StandalonePostgresql|StandaloneMongodb|StandaloneMysql|StandaloneMariadb|StandaloneKeydb|StandaloneDragonfly|StandaloneClickhouse|StandaloneInfluxdb|StandaloneSqlite|ServiceDatabase|Application $resource;

    public string $fs_path;

    public ?string $workdir = null;

    public bool $permanently_delete = true;

    #[Locked]
    public bool $isReadOnly = false;

    #[Locked]
    public bool $isDetachedFromCompose = false;

    public bool $hasEnabledBackup = false;

    public ?string $backupUrl = null;

    #[Validate(['nullable'])]
    public ?string $content = null;

    #[Validate(['required', 'boolean'])]
    public bool $isBasedOnGit = false;

    #[Validate(['required', 'boolean'])]
    public bool $isPreviewSuffixEnabled = true;

    /**
     * Version of the saved fields that the form shows (see FileStorageMount::savedVersion()). A save stops when the
     * record changed after the load.
     */
    #[Locked]
    public ?string $loadedVersion = null;

    protected $rules = [
        'fileStorage.is_directory' => 'required',
        'fileStorage.fs_path' => 'required',
        'fileStorage.mount_path' => 'required',
        'content' => 'nullable',
        'isBasedOnGit' => 'required|boolean',
        'isPreviewSuffixEnabled' => 'required|boolean',
    ];

    public function mount()
    {
        $this->resource = $this->fileStorage->service;
        if (str($this->fileStorage->fs_path)->startsWith('.')) {
            $this->workdir = $this->resource->service?->workdir();
            $this->fs_path = str($this->fileStorage->fs_path)->after('.');
        } else {
            $this->workdir = null;
            $this->fs_path = $this->fileStorage->fs_path;
        }

        // Display only. Actions read the saved status of the record, because a parse can detach it after mount.
        $this->isDetachedFromCompose = $this->fileStorage->is_detached_from_compose;
        $this->isReadOnly = $this->fileStorage->shouldBeReadOnlyInUI() || $this->fileStorage->is_too_large || $this->isDetachedFromCompose;
        $this->syncData();
        $this->refreshBackupStatus();
    }

    #[On('refreshVolumeBackups')]
    public function refreshBackupStatus(): void
    {
        $status = FileStorageMount::make()->backupStatus($this->resource, $this->fileStorage);
        $this->hasEnabledBackup = $status['hasEnabledBackup'];
        $this->backupUrl = $status['backupUrl'];
    }

    private function syncData(): void
    {
        $this->content = auth()->user()?->can('update', $this->resource) ? $this->fileStorage->content : null;
        $this->isBasedOnGit = $this->fileStorage->is_based_on_git;
        $this->isPreviewSuffixEnabled = $this->fileStorage->is_preview_suffix_enabled ?? true;
        $this->loadedVersion = FileStorageMount::savedVersion($this->fileStorage);
    }

    /**
     * Loads the saved fields again when the record changed after this component loaded them, for example through the API.
     */
    private function reloadIfChangedElsewhere(): bool
    {
        if ($this->loadedVersion === FileStorageMount::savedVersion($this->fileStorage)) {
            return false;
        }

        $this->syncData();
        $this->dispatch('error', 'This file mount changed somewhere else. Coolify loaded the saved version. Make your change again.');

        return true;
    }

    /**
     * Switches a storage that kept its host path to its new Compose source. The next deployment mounts the path that
     * Docker Compose resolves and writes the storage there; the data at the old path stays where it is.
     */
    public function useVariablePath(): mixed
    {
        $this->authorize('update', $this->resource);

        try {
            $variablePath = $this->fileStorage->variable_fs_path;
            if ($error = FileStorageMount::make()->useVariablePath($this->resource, $this->fileStorage)) {
                $this->dispatch('error', $error);

                return null;
            }
            $this->fs_path = $variablePath;
            $this->dispatch('success', 'The storage uses the new path from the next deployment.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }

        return null;
    }

    public function convertToDirectory()
    {
        try {
            $this->authorize('update', $this->resource);

            FileStorageMount::make()->convert($this->resource, $this->fileStorage, toDirectory: true);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        } finally {
            $this->dispatch('storageCountsChanged')->to(Storage::class);
        }
    }

    public function loadStorageOnServer()
    {
        try {
            $this->authorize('update', $this->resource);

            FileStorageMount::make()->loadFromServer($this->fileStorage);
            $this->syncData();
            $this->dispatch('success', 'File storage loaded from server.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        } finally {
            $this->dispatch('storageCountsChanged')->to(Storage::class);
        }
    }

    public function convertToFile()
    {
        try {
            $this->authorize('update', $this->resource);

            FileStorageMount::make()->convert($this->resource, $this->fileStorage, toDirectory: false);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        } finally {
            $this->dispatch('storageCountsChanged')->to(Storage::class);
        }
    }

    public function delete($password, $selectedActions = [])
    {
        $this->authorize('delete', $this->resource);

        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }

        if ($this->fileStorage->scheduledBackups()->exists()) {
            $this->dispatch('error', 'Delete this directory backup schedule and its archives before deleting the directory.');

            return false;
        }

        try {
            $message = FileStorageMount::make()->remove($this->resource, $this->fileStorage, $selectedActions);
            $this->dispatch('configurationChanged');
            $this->dispatch('success', $message);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        } finally {
            $this->dispatch('storageCountsChanged')->to(Storage::class);
        }

        return true;
    }

    public function submit()
    {
        $this->authorize('update', $this->resource);

        if ($this->fileStorage->is_detached_from_compose) {
            $this->dispatch('error', FileStorageMount::DETACHED_EDIT_MESSAGE);

            return;
        }

        if ($this->fileStorage->is_host_file) {
            $this->dispatch('error', 'Host file mounts are bind-only and cannot be edited from the UI.');

            return;
        }

        if ($this->fileStorage->is_too_large) {
            $this->dispatch('error', 'File on server is too large to edit from the UI.');

            return;
        }

        if ($this->reloadIfChangedElsewhere()) {
            return;
        }

        try {
            $this->validate();
            if ($this->fileStorage->is_directory) {
                $this->content = null;
            }
            FileStorageMount::make()->save($this->resource, $this->fileStorage, $this->content, $this->isBasedOnGit, $this->isPreviewSuffixEnabled);
            $this->loadedVersion = FileStorageMount::savedVersion($this->fileStorage);
            $this->dispatch('success', 'File updated.');
        } catch (\Throwable $e) {
            $this->syncData();

            return handleError($e, $this);
        }
    }

    public function instantSave(): void
    {
        $this->authorize('update', $this->resource);
        if ($this->fileStorage->is_host_file) {
            $this->dispatch('error', 'Host file mounts are bind-only and cannot be edited from the UI.');

            return;
        }

        if ($this->fileStorage->is_too_large) {
            $this->dispatch('error', 'File on server is too large to edit from the UI.');

            return;
        }

        if ($this->reloadIfChangedElsewhere()) {
            return;
        }
        $this->validate();
        FileStorageMount::make()->saveSettings($this->resource, $this->fileStorage, $this->content, $this->isBasedOnGit, $this->isPreviewSuffixEnabled);
        $this->loadedVersion = FileStorageMount::savedVersion($this->fileStorage);
        $this->dispatch('success', 'File updated.');
    }

    public function render()
    {
        return view('livewire.project.service.file-storage', [
            ...FileStorageMount::make()->deletionTexts($this->fileStorage),
            'isYamlFile' => str($this->fileStorage->fs_path)->lower()->endsWith(['.yml', '.yaml']),
        ]);
    }
}
