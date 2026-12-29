<?php

namespace App\Actions\Application\Preview;

use App\Models\Application;
use App\Models\ApplicationPreview;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Queues the deployment of the preview of a pull request, and adds the preview first when it does not exist (Deploy,
 * Redeploy, Deploy preview). Used by Livewire Project\Application\Previews and Sections\PreviewDeploymentsSection.
 * The caller authorizes `deploy`; adding a preview or changing its Docker tag also needs `update` (checked here).
 */
class DeployApplicationPreview
{
    use AsAction;

    /**
     * Throws a ValidationException for an invalid pull request URL or Docker tag.
     *
     * @return array{status: string, message?: string, deployment_uuid: string}
     */
    public function handle(Application $application, int $pullRequestId, ?string $pullRequestHtmlUrl = null, bool $forceRebuild = false, ?string $dockerRegistryImageTag = null): array
    {
        AddApplicationPreview::ensurePullRequestId($pullRequestId);
        AddApplicationPreview::validateInput($pullRequestHtmlUrl, $dockerRegistryImageTag);
        $deploymentUuid = new_public_id();
        $found = ApplicationPreview::where('application_id', $application->id)->where('pull_request_id', $pullRequestId)->first();
        if (! $found && (! is_null($pullRequestHtmlUrl) || ($application->build_pack === 'dockerimage' && str($dockerRegistryImageTag)->isNotEmpty()))) {
            Gate::authorize('update', $application);
            $found = ApplicationPreview::create([
                'application_id' => $application->id,
                'pull_request_id' => $pullRequestId,
                'pull_request_html_url' => $pullRequestHtmlUrl ?? '',
                'docker_registry_image_tag' => $dockerRegistryImageTag,
            ]);
            PreviewAudit::record($application, 'ui.application.preview_created', $pullRequestId);
        }
        if ($found && $application->build_pack === 'dockerimage' && str($dockerRegistryImageTag)->isNotEmpty() && $dockerRegistryImageTag !== $found->docker_registry_image_tag) {
            Gate::authorize('update', $application);
            SavePreviewDockerTag::run($found, $dockerRegistryImageTag);
        }
        $result = queue_application_deployment(
            application: $application,
            deployment_uuid: $deploymentUuid,
            force_rebuild: $forceRebuild,
            pull_request_id: $pullRequestId,
            git_type: $found->git_type ?? null,
            docker_registry_image_tag: $application->build_pack === 'dockerimage' ? $found?->docker_registry_image_tag : null,
        );

        return [...$result, 'deployment_uuid' => $deploymentUuid];
    }

    /**
     * The Docker tag of an existing preview of a Docker Image application (Deploy without cache keeps it).
     */
    public static function existingDockerTag(Application $application, int $pullRequestId): ?string
    {
        if ($application->build_pack !== 'dockerimage') {
            return null;
        }

        return $application->previews()->where('pull_request_id', $pullRequestId)->value('docker_registry_image_tag');
    }
}
