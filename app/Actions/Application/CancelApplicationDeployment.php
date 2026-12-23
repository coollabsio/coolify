<?php

namespace App\Actions\Application;

use App\Enums\ApplicationDeploymentStatus;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Server;
use Illuminate\Support\Facades\DB;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Cancel deployment" of the deployment logs (Livewire Project\Application\DeploymentNavbar::cancel() and
 * DeploymentController::cancel()). The caller authorizes `deploy`.
 */
class CancelApplicationDeployment
{
    use AsAction;

    /**
     * Only a queued or running deployment is cancelled. A model update keeps the audit event and the GitHub sync.
     * The deployment model is refreshed after the status change. A failed cleanup throws after the next queued
     * deployment started; the deployment stays cancelled.
     *
     * @return bool False when the deployment already ended, so it was not cancelled.
     */
    public function handle(Application $application, ApplicationDeploymentQueue $deployment): bool
    {
        $teamId = $application->team()->id;
        $serverId = $deployment->server_id ?? $application->destination->server_id;
        $server = Server::where('team_id', $teamId)->find($serverId);

        $cancelled = DB::transaction(function () use ($deployment): bool {
            $current = ApplicationDeploymentQueue::query()->whereKey($deployment->getKey())->lockForUpdate()->first();
            if (! in_array($current?->status, [ApplicationDeploymentStatus::QUEUED->value, ApplicationDeploymentStatus::IN_PROGRESS->value], true)) {
                return false;
            }
            $current->update(['status' => ApplicationDeploymentStatus::CANCELLED_BY_USER->value]);

            return true;
        });
        $deployment->refresh();
        if (! $cancelled) {
            return false;
        }
        try {
            $deployment->addLogEntry('Deployment cancelled by user.', 'stderr');
            CleanupCancelledDeployment::run($deployment, $teamId);
        } finally {
            next_after_cancel($server, $application);
        }

        return true;
    }
}
