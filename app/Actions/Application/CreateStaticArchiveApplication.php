<?php

namespace App\Actions\Application;

use App\Models\Application;
use App\Models\Environment;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use App\Models\User;
use App\Support\StaticSiteArchive;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Creates a static site from an archive that the upload zone staged for the team of the environment, and deploys it
 * ("Static Site (Upload)" of the new-resource page). Used by Livewire Project\New\StaticArchive and the Svelte
 * ResourceCreateController.
 */
class CreateStaticArchiveApplication
{
    use AsAction;

    /**
     * The URL of the deployment, or of the application when no deployment was queued.
     */
    public function handle(User $user, Environment $environment, StandaloneDocker|SwarmDocker $destination, string $uploadId): string
    {
        Gate::forUser($user)->authorize('create', [Application::class, $environment]);
        $project = $environment->project;
        $teamId = (int) $project->team_id;
        StaticSiteArchive::verifyStagedUpload($teamId, $uploadId);

        $application = StaticSiteArchive::createApplication($environment, $destination);
        Gate::forUser($user)->authorize('deploy', $application);
        $result = StaticSiteArchive::publish($application, $teamId, $uploadId);

        $parameters = [
            'project_uuid' => $project->uuid,
            'environment_uuid' => $environment->uuid,
            'application_uuid' => $application->uuid,
        ];
        if (filled($result['deployment_uuid'])) {
            return route('project.application.deployment.show', [...$parameters, 'deployment_uuid' => $result['deployment_uuid']]);
        }

        return route('project.application.configuration', $parameters);
    }

    /**
     * A presigned URL that uploads the archive of a new site straight to the upload storage of the instance.
     *
     * @return array{upload_id: string, url: string, headers: array<string, string>, expires_at: string}
     */
    public static function prepareS3Upload(User $user, Environment $environment): array
    {
        Gate::forUser($user)->authorize('create', [Application::class, $environment]);

        return StaticSiteArchive::prepareS3Upload((int) $environment->project->team_id);
    }
}
