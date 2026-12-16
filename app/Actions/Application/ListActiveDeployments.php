<?php

namespace App\Actions\Application;

use App\Models\ApplicationDeploymentQueue;
use Illuminate\Database\Eloquent\Collection;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The queued and running deployments of a team that the current user may see, oldest first: the deployments
 * indicator of the top bar. The Livewire indicator (Livewire\DeploymentsIndicator) and its Svelte version
 * (Web\ShellController::deployments()) use this action.
 */
class ListActiveDeployments
{
    use AsAction;

    /**
     * @return Collection<int, ApplicationDeploymentQueue>
     */
    public function handle(int $teamId): Collection
    {
        return ApplicationDeploymentQueue::with(['application.environment.project'])
            ->ownedByTeam($teamId)
            ->whereIn('status', ['in_progress', 'queued'])
            ->visibleToCurrentActor()
            ->orderBy('id')
            ->get([
                'id',
                'application_id',
                'application_name',
                'deployment_url',
                'pull_request_id',
                'server_name',
                'server_id',
                'status',
            ]);
    }
}
