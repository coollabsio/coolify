<?php

namespace App\Livewire\Project\Service\VolumeBackup;

use App\Actions\VolumeBackup\CreateVolumeBackupSchedule;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\Service;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Attributes\Locked;
use Livewire\Component;

class Create extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public Service $service;

    public ?string $selectedTargetKey = null;

    public ?string $targetKey = null;

    public bool $targetLocked = false;

    public string $frequency = 'daily';

    public ?string $existingBackupUrl = null;

    public Collection $targets;

    protected function rules(): array
    {
        return [
            'targetKey' => ['required', 'string', 'regex:/^(volume|directory):[1-9][0-9]*$/'],
            'frequency' => ['required', 'string'],
        ];
    }

    public function mount(): void
    {
        $this->authorize('view', $this->service);
        $this->targetLocked = $this->selectedTargetKey !== null;
        $this->targetKey = $this->selectedTargetKey;
        $this->targets = $this->availableTargets();
        $this->targetKey ??= data_get($this->targets->first(), 'key');
        $this->loadSelectedBackup();
    }

    public function updatedTargetKey(): void
    {
        $this->loadSelectedBackup();
    }

    public function submit(): void
    {
        $this->authorize('manageBackups', $this->service);
        $this->validate();
        $target = $this->selectedTarget();

        if (! $target) {
            $this->addError('targetKey', 'Select a volume or directory owned by this service.');

            return;
        }
        if (! validate_cron_expression($this->frequency)) {
            $this->addError('frequency', 'The frequency must be a valid cron or human expression.');

            return;
        }

        try {
            $backup = CreateVolumeBackupSchedule::run($this->service, $target, $this->frequency);

            $this->dispatch('success', $backup->wasRecentlyCreated ? 'Scheduled storage backup created.' : 'Scheduled storage backup updated.');
            redirectRoute($this, 'project.service.volume-backups.show', [
                'project_uuid' => $this->service->project()->uuid,
                'environment_uuid' => $this->service->environment->uuid,
                'service_uuid' => $this->service->uuid,
                'backup_uuid' => $backup->uuid,
            ]);
        } catch (\Throwable $exception) {
            handleError($exception, $this);
        }
    }

    public function render()
    {
        return view('livewire.project.application.backup.create');
    }

    private function availableTargets(): Collection
    {
        $targets = CreateVolumeBackupSchedule::targets($this->service);

        return $this->targetLocked
            ? $targets->where('key', $this->selectedTargetKey)->values()
            : $targets->values();
    }

    private function loadSelectedBackup(): void
    {
        $backup = $this->selectedTarget()?->scheduledBackups()->first();
        $this->existingBackupUrl = null;
        if ($backup) {
            $this->frequency = $backup->frequency;
            $this->existingBackupUrl = route('project.service.volume-backups.index', [
                'project_uuid' => $this->service->project()->uuid,
                'environment_uuid' => $this->service->environment->uuid,
                'service_uuid' => $this->service->uuid,
                'backup_uuid' => $backup->uuid,
            ]);
        }
    }

    private function selectedTarget(): LocalPersistentVolume|LocalFileVolume|null
    {
        return CreateVolumeBackupSchedule::target($this->service, $this->targetKey);
    }
}
