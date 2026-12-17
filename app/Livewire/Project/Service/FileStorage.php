<?php

namespace App\Livewire\Project\Service;

use App\Actions\ResourceStorage\FileStorageMount;
use App\Models\Application;
use App\Models\LocalFileVolume;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\StandaloneSqlite;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\On;
use Livewire\Attributes\Validate;
use Livewire\Component;

class FileStorage extends Component
{
    use AuthorizesRequests;

    public LocalFileVolume $fileStorage;

    public ServiceApplication|StandaloneRedis|StandalonePostgresql|StandaloneMongodb|StandaloneMysql|StandaloneMariadb|StandaloneKeydb|StandaloneDragonfly|StandaloneClickhouse|StandaloneSqlite|ServiceDatabase|Application $resource;

    public string $fs_path;

    public ?string $workdir = null;

    public bool $permanently_delete = true;

    public bool $isReadOnly = false;

    public bool $hasEnabledBackup = false;

    public ?string $backupUrl = null;

    #[Validate(['nullable'])]
    public ?string $content = null;

    #[Validate(['required', 'boolean'])]
    public bool $isBasedOnGit = false;

    #[Validate(['required', 'boolean'])]
    public bool $isPreviewSuffixEnabled = true;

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

        $this->isReadOnly = $this->fileStorage->shouldBeReadOnlyInUI() || $this->fileStorage->is_too_large;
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
    }

    /**
     * Switches a storage that kept its saved host path to the path that its Compose variable gives. The next
     * deployment mounts the new path; the data at the saved path stays where it is.
     */
    public function useVariablePath(): void
    {
        $this->authorize('update', $this->resource);

        $variablePath = $this->fileStorage->variable_fs_path;
        if ($error = FileStorageMount::make()->useVariablePath($this->resource, $this->fileStorage)) {
            $this->dispatch('error', $error);

            return;
        }
        $this->fs_path = $variablePath;
        $this->dispatch('success', 'The storage uses the path of its variable from the next deployment.');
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

        if ($this->fileStorage->is_host_file) {
            $this->dispatch('error', 'Host file mounts are bind-only and cannot be edited from the UI.');

            return;
        }

        if ($this->fileStorage->is_too_large) {
            $this->dispatch('error', 'File on server is too large to edit from the UI.');

            return;
        }

        try {
            $this->validate();
            if ($this->fileStorage->is_directory) {
                $this->content = null;
            }
            FileStorageMount::make()->save($this->resource, $this->fileStorage, $this->content, $this->isBasedOnGit, $this->isPreviewSuffixEnabled);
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
        $this->validate();
        FileStorageMount::make()->saveSettings($this->resource, $this->fileStorage, $this->content, $this->isBasedOnGit, $this->isPreviewSuffixEnabled);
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
