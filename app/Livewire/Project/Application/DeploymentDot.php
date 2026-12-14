<?php

namespace App\Livewire\Project\Application;

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use Illuminate\Contracts\View\View;
use Livewire\Attributes\Computed;
use Livewire\Component;

/**
 * Dot next to "Deployment Logs" in the application menu while a deployment of the application is queued or running.
 */
class DeploymentDot extends Component
{
    public Application $application;

    #[Computed]
    public function isDeploying(): bool
    {
        return ApplicationDeploymentQueue::where('application_id', $this->application->id)
            ->whereIn('status', ['in_progress', 'queued'])
            ->exists();
    }

    public function render(): View
    {
        return view('livewire.project.application.deployment-dot');
    }
}
