<?php

namespace App\Livewire\Project\Application\Backup;

use App\Actions\VolumeBackup\CreateVolumeBackupSchedule;
use App\Models\Application;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Attributes\Locked;
use Livewire\Component;

class Create extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public Application $application;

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
        $this->authorize('view', $this->application);
        $this->targetLocked = $this->selectedTargetKey !== null;
        $this->targetKey = $this->selectedTargetKey;

        // When opened from a volume row the target is fixed — skip listing every volume/directory.
        if ($this->targetLocked && is_string($this->selectedTargetKey)) {
            $target = $this->selectedTarget();
            if ($target instanceof LocalPersistentVolume) {
                $this->targets = collect([[
                    'key' => 'volume:'.$target->id,
                    'type' => 'Volume',
                    'name' => $target->name,
                ]]);
            } elseif ($target instanceof LocalFileVolume) {
                $this->targets = collect([[
                    'key' => 'directory:'.$target->id,
                    'type' => 'Directory',
                    'name' => $target->fs_path,
                ]]);
            } else {
                $this->targets = collect();
            }
            $this->loadSelectedBackup();

            return;
        }

        $this->targets = CreateVolumeBackupSchedule::targets($this->application);
        $this->targetKey = $this->selectedTargetKey ?? data_get($this->targets->first(), 'key');
        $this->loadSelectedBackup();
    }

    public function updatedTargetKey(): void
    {
        $this->loadSelectedBackup();
    }

    public function submit(): void
    {
        $this->authorize('manageBackups', $this->application);
        $this->validate();

        $target = $this->selectedTarget();
        if (! $target) {
            $this->addError('targetKey', 'Select a volume or directory owned by this application.');

            return;
        }

        if (! validate_cron_expression($this->frequency)) {
            $this->addError('frequency', 'The frequency must be a valid cron or human expression.');

            return;
        }

        try {
            $backup = CreateVolumeBackupSchedule::run($this->application, $target, $this->frequency);

            $this->dispatch('success', $backup->wasRecentlyCreated ? 'Scheduled storage backup created.' : 'Scheduled storage backup updated.');
            redirectRoute($this, 'project.application.backup.show', [
                'project_uuid' => $this->application->project()->uuid,
                'environment_uuid' => $this->application->environment->uuid,
                'application_uuid' => $this->application->uuid,
                'backup_uuid' => $backup->uuid,
            ]);
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.project.application.backup.create');
    }

    private function loadSelectedBackup(): void
    {
        $backup = $this->selectedTarget()?->scheduledBackups()->first();
        $this->existingBackupUrl = null;
        if ($backup) {
            $this->frequency = $backup->frequency;
            $this->existingBackupUrl = route('project.application.backup.show', [
                'project_uuid' => $this->application->project()->uuid,
                'environment_uuid' => $this->application->environment->uuid,
                'application_uuid' => $this->application->uuid,
                'backup_uuid' => $backup->uuid,
            ]);
        }
    }

    private function selectedTarget(): LocalPersistentVolume|LocalFileVolume|null
    {
        return CreateVolumeBackupSchedule::target($this->application, $this->targetKey);
    }
}
