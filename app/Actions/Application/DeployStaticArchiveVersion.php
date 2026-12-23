<?php

namespace App\Actions\Application;

use App\Models\Application;
use App\Models\User;
use App\Support\StaticSiteArchive;
use Exception;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Deploys an archive that the upload zone staged as a new version of an archive site (the "Site archive" block of
 * the General page). Used by Livewire Project\Application\General and the Svelte ApplicationGeneralSection.
 */
class DeployStaticArchiveVersion
{
    use AsAction;

    /**
     * @return array{sha: string, status: string, message: ?string, deployment_uuid: ?string}
     */
    public function handle(User $user, Application $application, string $uploadId): array
    {
        self::authorizeUpload($user, $application);

        return StaticSiteArchive::publish($application, (int) $application->team()->id, $uploadId);
    }

    /**
     * A presigned URL that uploads a new version straight to the upload storage of the instance.
     *
     * @return array{upload_id: string, url: string, headers: array<string, string>, expires_at: string}
     */
    public static function prepareS3Upload(User $user, Application $application): array
    {
        self::authorizeUpload($user, $application);

        return StaticSiteArchive::prepareS3Upload((int) $application->team()->id);
    }

    /**
     * The URL of a queued deployment of the application.
     */
    public static function deploymentUrl(Application $application, string $deploymentUuid): string
    {
        return route('project.application.deployment.show', [
            'project_uuid' => $application->environment->project->uuid,
            'environment_uuid' => $application->environment->uuid,
            'application_uuid' => $application->uuid,
            'deployment_uuid' => $deploymentUuid,
        ]);
    }

    private static function authorizeUpload(User $user, Application $application): void
    {
        Gate::forUser($user)->authorize('update', $application);
        Gate::forUser($user)->authorize('deploy', $application);
        if (! $application->is_archive_source) {
            throw new Exception('This application is not deployed from an uploaded archive.');
        }
    }
}
