<?php

namespace App\Livewire\Project\Application;

use App\Actions\Application\SaveApplicationSwarmSettings;
use App\Models\Application;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Validate;
use Livewire\Component;

class Swarm extends Component
{
    use AuthorizesRequests;

    public Application $application;

    #[Validate('required')]
    public int $swarmReplicas;

    #[Validate(['nullable'])]
    public ?string $swarmPlacementConstraints = null;

    #[Validate('required')]
    public bool $isSwarmOnlyWorkerNodes;

    public function mount()
    {
        try {
            $this->syncData();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    private function syncData(bool $toModel = false): void
    {
        if ($toModel) {
            $this->validate();
            SaveApplicationSwarmSettings::run($this->application, $this->swarmReplicas, $this->swarmPlacementConstraints, $this->isSwarmOnlyWorkerNodes);
        } else {
            $fields = SaveApplicationSwarmSettings::fields($this->application);
            $this->swarmReplicas = $fields['swarmReplicas'];
            $this->swarmPlacementConstraints = $fields['swarmPlacementConstraints'];
            $this->isSwarmOnlyWorkerNodes = $fields['isSwarmOnlyWorkerNodes'];
        }
    }

    public function instantSave()
    {
        try {
            $this->authorize('update', $this->application);
            $this->syncData(true);
            $this->dispatch('success', 'Swarm settings updated.');
            $this->dispatch('configurationChanged');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->application);
            $this->syncData(true);
            $this->dispatch('success', 'Swarm settings updated.');
            $this->dispatch('configurationChanged');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.project.application.swarm');
    }
}
