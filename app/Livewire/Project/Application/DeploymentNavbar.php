<?php

namespace App\Livewire\Project\Application;

use App\Actions\Application\CancelApplicationDeployment;
use App\Actions\Application\ToggleApplicationDebugLogs;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Server;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class DeploymentNavbar extends Component
{
    use AuthorizesRequests;

    public ApplicationDeploymentQueue $application_deployment_queue;

    public Application $application;

    public Server $server;

    public bool $is_debug_enabled = false;

    protected $listeners = ['deploymentFinished'];

    public function mount()
    {
        $this->application = Application::ownedByCurrentTeam()->find($this->application_deployment_queue->application_id);
        $this->server = $this->application->destination->server;
        $this->is_debug_enabled = ! auth()->user()->can('update', $this->application)
            ? false
            : $this->application->settings->is_debug_enabled;
    }

    public function deploymentFinished()
    {
        $this->application_deployment_queue->refresh();
    }

    public function show_debug()
    {
        try {
            $this->authorize('update', $this->application);
            $this->is_debug_enabled = ToggleApplicationDebugLogs::run($this->application);
            $this->dispatch('refreshQueue');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function force_start()
    {
        try {
            $this->authorize('deploy', $this->application);
            $started = force_start_deployment($this->application_deployment_queue);
            $this->application_deployment_queue->refresh();

            if (! $started) {
                $this->dispatch('info', 'This deployment is no longer queued, so it was not started again.');
            }
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function cancel()
    {
        try {
            $this->authorize('deploy', $this->application);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
        try {
            $cancelled = CancelApplicationDeployment::run($this->application, $this->application_deployment_queue);
        } catch (\Throwable $e) {
            // Still mark as cancelled even if cleanup fails
            return handleError($e, $this);
        }
        if (! $cancelled) {
            $this->dispatch('info', 'This deployment already ended, so it was not cancelled.');
        }
    }
}
