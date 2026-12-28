<?php

namespace App\Actions\Application\Preview;

use App\Actions\Docker\GetContainersStatus;
use App\Events\ServiceStatusChanged;
use App\Models\Application;
use App\Models\ApplicationPreview;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Stops the containers of the preview of a pull request (Stop in the preview actions) and records
 * `ui.application.preview_stopped`. Used by Livewire Project\Application\Previews and
 * Sections\PreviewDeploymentsSection. The caller authorizes `deploy`.
 */
class StopApplicationPreviewDeployment
{
    use AsAction;

    public function handle(Application $application, int $pullRequestId): void
    {
        AddApplicationPreview::ensurePullRequestId($pullRequestId);
        $server = $application->destination->server;

        if ($server->isSwarm()) {
            instant_remote_process(["docker stack rm {$application->uuid}-{$pullRequestId}"], $server);
        } else {
            $containers = getCurrentApplicationContainerStatus($server, $application, $pullRequestId)->toArray();
            $timeout = $application->settings->stopGracePeriodSeconds();
            foreach (collect($containers)->pluck('Names')->toArray() as $containerName) {
                instant_remote_process(command: [
                    dockerStopCommand($timeout, $containerName, $server),
                    "docker rm -f $containerName",
                ], server: $server, throwError: false);
            }
        }

        ApplicationPreview::where('application_id', $application->id)
            ->where('pull_request_id', $pullRequestId)
            ->update(['status' => 'exited']);
        auditLog('ui.application.preview_stopped', [
            'team_id' => $application->team()?->id,
            'application_uuid' => $application->uuid,
            'application_name' => $application->name,
            'pull_request_id' => $pullRequestId,
        ]);
        ServiceStatusChanged::dispatch($application->environment->project->team->id);

        GetContainersStatus::run($server);
        $application->refresh();
    }
}
