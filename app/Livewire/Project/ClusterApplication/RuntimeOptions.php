<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Models\NodeWorkload;
use App\Support\ClusterRuntimeOptions;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Throwable;

/**
 * The v4 container settings of a cluster application on its General page (decision 0032):
 * Custom Docker Options, container labels, the GPU, and the pre- and post-deployment commands.
 * UpdateNodeWorkloadRuntimeOptions validates and saves them. The next deploy applies them.
 */
class RuntimeOptions extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public NodeWorkload $workload;

    public string $customDockerRunOptions = '';

    public string $customLabels = '';

    public bool $gpuEnabled = false;

    public string $gpuCount = '';

    public string $gpuDeviceIds = '';

    public string $preDeploymentCommand = '';

    public string $postDeploymentCommand = '';

    public int $deploymentCommandTimeout = 300;

    public function mount(NodeWorkload $workload): void
    {
        $this->authorize('view', $workload);
        $this->workload = $workload;
        $this->loadOptions();
    }

    public function save(): void
    {
        $this->authorize('update', $this->workload);
        $this->resetErrorBag();
        try {
            $this->workload = ClusterRuntimeOptions::save($this->workload, $this->only(array_values(ClusterRuntimeOptions::FIELDS)), auth()->user());
        } catch (ValidationException $exception) {
            throw $exception;
        } catch (Throwable $exception) {
            handleError($exception, $this);

            return;
        }
        $this->loadOptions();
        $this->dispatch('success', ClusterRuntimeOptions::SAVED);
    }

    private function loadOptions(): void
    {
        $this->fill(ClusterRuntimeOptions::values($this->workload, auth()->user()));
    }

    public function render(): View
    {
        return view('livewire.project.cluster-application.runtime-options', ClusterRuntimeOptions::viewData($this->workload));
    }
}
