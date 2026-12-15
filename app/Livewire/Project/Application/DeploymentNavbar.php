<?php

namespace App\Livewire\Project\Application;

use App\Actions\Application\CleanupCancelledDeployment;
use App\Enums\ApplicationDeploymentStatus;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Server;
use App\Traits\AuditsApplicationSettings;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\DB;
use Livewire\Component;

class DeploymentNavbar extends Component
{
    use AuditsApplicationSettings, AuthorizesRequests;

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
            $this->application->settings->is_debug_enabled = ! $this->application->settings->is_debug_enabled;
            $this->saveApplicationSettingsWithAudit($this->application);
            $this->is_debug_enabled = $this->application->settings->is_debug_enabled;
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
        $teamId = $this->application->team()->id;
        $server_id = $this->application_deployment_queue->server_id ?? $this->application->destination->server_id;
        $server = Server::where('team_id', $teamId)->find($server_id);

        // Only a queued or running deployment can be cancelled. A model update keeps the audit event and the GitHub sync.
        $cancelled = DB::transaction(function (): bool {
            $current = ApplicationDeploymentQueue::query()->whereKey($this->application_deployment_queue->getKey())->lockForUpdate()->first();
            if (! in_array($current?->status, [ApplicationDeploymentStatus::QUEUED->value, ApplicationDeploymentStatus::IN_PROGRESS->value], true)) {
                return false;
            }
            $current->update(['status' => ApplicationDeploymentStatus::CANCELLED_BY_USER->value]);

            return true;
        });
        $this->application_deployment_queue->refresh();
        if (! $cancelled) {
            $this->dispatch('info', 'This deployment already ended, so it was not cancelled.');

            return;
        }
        try {
            $this->application_deployment_queue->addLogEntry('Deployment cancelled by user.', 'stderr');
            CleanupCancelledDeployment::run($this->application_deployment_queue, $teamId);
        } catch (\Throwable $e) {
            // Still mark as cancelled even if cleanup fails
            return handleError($e, $this);
        } finally {
            next_after_cancel($server, $this->application);
        }
    }
}
