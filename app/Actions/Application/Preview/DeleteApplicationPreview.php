<?php

namespace App\Actions\Application\Preview;

use App\Jobs\DeleteResourceJob;
use App\Models\Application;
use App\Models\ApplicationPreview;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Deletes the preview of a pull request: a soft delete now, and DeleteResourceJob stops its containers and deletes it
 * for good. Used by Livewire Project\Application\Previews and Sections\PreviewDeploymentsSection.
 * The caller authorizes `delete`.
 */
class DeleteApplicationPreview
{
    use AsAction;

    /**
     * @return ApplicationPreview|null The deleted preview, or null when the application has no such preview.
     */
    public function handle(Application $application, int $pullRequestId): ?ApplicationPreview
    {
        $preview = ApplicationPreview::where('application_id', $application->id)
            ->where('pull_request_id', $pullRequestId)
            ->first();

        if (! $preview) {
            return null;
        }

        // Soft delete immediately for instant UI feedback
        $preview->delete();
        PreviewAudit::record($application, 'ui.application.preview_deleted', $pullRequestId);

        // Dispatch the job for async cleanup (container stopping + force delete)
        DeleteResourceJob::dispatch($preview);

        // Refresh the application and its previews relationship to reflect the soft delete
        $application->load('previews');

        return $preview;
    }
}
