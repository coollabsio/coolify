<?php

namespace App\Livewire\Project\Shared\Storages;

use App\Actions\ResourceStorage\DeletePersistentVolume;
use App\Actions\ResourceStorage\ListResourceVolumes;
use App\Actions\ResourceStorage\UpdatePersistentVolume;
use App\Livewire\Project\Service\Storage as StorageComponent;
use App\Models\LocalPersistentVolume;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Computed;
use Livewire\Component;

class All extends Component
{
    use AuthorizesRequests;

    public $resource;

    /**
     * Editable form state keyed by storage id.
     *
     * @var array<int|string, array{name: string, mountPath: string, isPreviewSuffixEnabled: bool, isReadOnly: bool, isShared: bool, canDeleteStale: bool, replacedExternalVolume: ?string, replacedHostPath: ?string, ignoresDriverOptions: bool, canDeleteToApplyDriverOptions: bool, usedByContainers: list<string>}>
     */
    public array $forms = [];

    /**
     * Precomputed per-volume backup badge/link data.
     *
     * @var array<int, array{enabled: bool, s3: bool, url: ?string}>
     */
    public array $volumeBackupMeta = [];

    public bool $supportsPreviewSuffix = false;

    public bool $showActionsColumn = false;

    public bool $showBackupAction = false;

    public bool $isComposeOrService = false;

    public bool $canUpdate = false;

    public bool $deleteDockerVolume = false;

    /**
     * Volume rename that waits for confirmation. A new name mounts another Docker volume, and the data stays in the old one.
     *
     * @var array{storageId: int, from: string, to: string}|null
     */
    public ?array $pendingRename = null;

    protected $listeners = ['refreshVolumeList' => 'refreshList', 'refreshVolumeBackups' => 'refreshList'];

    public function mount(): void
    {
        $this->canUpdate = (bool) auth()->user()?->can('update', $this->resource);
        $this->supportsPreviewSuffix = ListResourceVolumes::supportsPreviewSuffix($this->resource);
        $this->showActionsColumn = $this->canUpdate;
        $this->showBackupAction = ListResourceVolumes::showBackupAction($this->resource);
        $this->isComposeOrService = ListResourceVolumes::isComposeOrService($this->resource);

        $this->refreshList();
    }

    public function refreshList(): void
    {
        $this->authorize('view', $this->resource);
        $list = ListResourceVolumes::run($this->resource, $this->canUpdate);

        $this->pendingRename = null;
        $this->forms = $list['forms'];
        $this->volumeBackupMeta = $list['volumeBackupMeta'];
    }

    public function submit(int $storageId, bool $renameConfirmed = false): void
    {
        $this->authorize('update', $this->resource);
        $this->validateStorage($storageId);

        $storage = $this->findStorageOrFail($storageId);
        $form = $this->forms[$storageId];
        $result = UpdatePersistentVolume::run(
            $this->resource,
            $storage,
            $form['name'],
            $form['mountPath'],
            (bool) $form['isPreviewSuffixEnabled'],
            $renameConfirmed ? $this->pendingRename : null,
        );
        if ($result['status'] === UpdatePersistentVolume::READ_ONLY) {
            $this->dispatch('error', 'This volume is read-only.');

            return;
        }
        if ($result['status'] === UpdatePersistentVolume::CONFIRM_RENAME) {
            $this->pendingRename = $result['rename'];

            return;
        }
        $this->pendingRename = null;

        $this->dispatch('success', 'Storage updated successfully');
    }

    public function cancelRename(int $storageId): void
    {
        $this->authorize('view', $this->resource);
        $storage = $this->findStorageOrFail($storageId);
        $this->forms[$storageId]['name'] = $storage->name;
        $this->pendingRename = null;
    }

    public function instantSave(int $storageId): void
    {
        $this->submit($storageId);
    }

    /**
     * Livewire listbox onChange cannot pass args; PR suffix fields call this via updatedForms.
     */
    public function updatedForms($value, string $key): void
    {
        if (! str_ends_with($key, '.isPreviewSuffixEnabled')) {
            return;
        }

        $storageId = (int) explode('.', $key)[0];
        if ($storageId > 0 && isset($this->forms[$storageId]) && ! $this->forms[$storageId]['isReadOnly']) {
            $this->instantSave($storageId);
        }
    }

    public function delete(int $storageId, $password = '', $selectedActions = [])
    {
        $this->authorize('delete', $this->resource);

        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }

        $storage = $this->findStorageOrFail($storageId);

        $this->deleteDockerVolume = in_array('deleteDockerVolume', $selectedActions, true);
        if ($error = DeletePersistentVolume::run($this->resource, $storage, $this->deleteDockerVolume)) {
            $this->dispatch('error', $error);

            return false;
        }

        $this->refreshList();
        $this->dispatch('storageCountsChanged')->to(StorageComponent::class);
        $this->dispatch('configurationChanged');

        return true;
    }

    public function render()
    {
        return view('livewire.project.shared.storages.all');
    }

    /**
     * @return array<int, LocalPersistentVolume>
     */
    #[Computed]
    public function storages(): array
    {
        return $this->resource->persistentStorages
            ->sortBy('id')
            ->values()
            ->all();
    }

    private function validateStorage(int $storageId): void
    {
        $this->validate(...UpdatePersistentVolume::rules("forms.{$storageId}."));
    }

    private function findStorageOrFail(int $storageId): LocalPersistentVolume
    {
        $storage = $this->resource->persistentStorages->firstWhere('id', $storageId);
        if (! $storage) {
            $storage = LocalPersistentVolume::query()
                ->whereKey($storageId)
                ->where('resource_id', $this->resource->id)
                ->where('resource_type', $this->resource->getMorphClass())
                ->firstOrFail();
            $storage->setRelation('resource', $this->resource);
        }

        return $storage;
    }
}
