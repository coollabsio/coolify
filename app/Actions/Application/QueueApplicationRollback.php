<?php

namespace App\Actions\Application;

use App\Models\Application;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Queues a rollback deployment to an image of the application (Rollback images). Used by Livewire
 * Project\Application\Rollback and the Svelte section (Sections\RollbackSection). The caller authorizes `deploy`.
 */
class QueueApplicationRollback
{
    use AsAction;

    /**
     * The status is `rejected` when the tag is not a rollback image or a successful deployment, else the status of
     * queue_application_deployment() (for example `queue_full`).
     *
     * @return array{status: string, message?: string, deployment_uuid?: string}
     */
    public function handle(Application $application, string $commit): array
    {
        $commit = validateGitRef($commit, 'rollback commit');
        if (! GetRollbackImages::allowsRollbackTo($application, $commit)) {
            return ['status' => 'rejected'];
        }

        $deploymentUuid = new_public_id();

        $result = queue_application_deployment(
            application: $application,
            deployment_uuid: $deploymentUuid,
            commit: $commit,
            rollback: true,
            force_rebuild: false,
        );

        return [...$result, 'deployment_uuid' => $deploymentUuid];
    }
}
