<?php

namespace App\Actions\Application;

use App\Enums\ApplicationDeploymentStatus;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\StandaloneDocker;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Deploy anyway" of a deployment that the image scan gate blocked (Livewire Project\Application\Deployment\Show
 * and DeploymentController::deployAnyway()): queues the blocked deployment again for the same commit, with the gate
 * bypassed. The caller authorizes `update`.
 */
class RedeployBlockedDeployment
{
    use AsAction;

    /**
     * @return array{error: string, description?: string}|array{deployment_uuid: string} An error toast, or the new deployment.
     */
    public function handle(Application $application, ApplicationDeploymentQueue $blocked, int $userId): array
    {
        $deployment = ApplicationDeploymentQueue::query()
            ->whereKey($blocked->getKey())
            ->where('application_id', $application->id)
            ->firstOrFail();

        if (! $deployment->isImageScanBlocked()) {
            return ['error' => 'This deployment was not blocked.'];
        }

        $latestDeploymentId = ApplicationDeploymentQueue::query()
            ->where('application_id', $application->id)
            ->where('pull_request_id', $deployment->pull_request_id)
            ->where('status', '!=', ApplicationDeploymentStatus::SKIPPED->value)
            ->max('id');
        if ((int) $latestDeploymentId !== (int) $deployment->id) {
            return ['error' => 'A newer deployment exists.'];
        }

        // The same server and destination as the blocked deployment, and the image it blocked.
        $server = $application->deploymentServer($deployment);
        $destination = $server === null ? null : StandaloneDocker::query()
            ->whereKey($deployment->destination_id)
            ->where('server_id', $server->id)
            ->first();
        $pinnedImage = data_get($deployment->scan_gate_result, 'repo_digest');

        $deploymentUuid = new_public_id();
        $result = queue_application_deployment(
            application: $application,
            deployment_uuid: $deploymentUuid,
            pull_request_id: $deployment->pull_request_id,
            commit: $deployment->commit,
            force_rebuild: false,
            git_type: $deployment->git_type,
            server: $server,
            destination: $destination,
            only_this_server: (bool) $deployment->only_this_server,
            docker_registry_image_tag: $deployment->docker_registry_image_tag,
            scan_gate_bypassed_by: $userId,
            scan_gate_pinned_image: $application->build_pack === 'dockerimage' && is_string($pinnedImage) ? $pinnedImage : null,
        );
        if ($result['status'] !== 'queued') {
            return ['error' => 'Deploy did not start.', 'description' => $result['message']];
        }

        return ['deployment_uuid' => $deploymentUuid];
    }
}
