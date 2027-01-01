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
        return ApplicationDeploymentQueue::with('application')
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

    /**
     * The rows of the Svelte indicator (components/shell/DeploymentsIndicator).
     *
     * @return list<array{applicationName: string|null, applicationUuid: string|null, url: string|null, status: 'in_progress'|'queued', serverName: string|null, pullRequestId: int|null}>
     */
    public static function rows(int $teamId): array
    {
        return self::run($teamId)->map(fn (ApplicationDeploymentQueue $deployment): array => [
            'applicationName' => $deployment->application_name,
            'applicationUuid' => $deployment->application?->uuid,
            'url' => $deployment->deployment_url,
            'status' => $deployment->status === 'in_progress' ? 'in_progress' : 'queued',
            'serverName' => $deployment->server_name,
            'pullRequestId' => $deployment->pull_request_id ?: null,
        ])->values()->all();
    }
}
