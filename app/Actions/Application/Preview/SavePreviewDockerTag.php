<?php

namespace App\Actions\Application\Preview;

use App\Models\ApplicationPreview;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the Docker tag of a preview of a Docker Image application and records `ui.application.preview_updated`
 * when it changed. Used by Livewire Project\Application\Previews and Sections\PreviewDeploymentsSection.
 * The caller authorizes `update` and validates the tag.
 */
class SavePreviewDockerTag
{
    use AsAction;

    /**
     * @return bool Whether the tag changed.
     */
    public function handle(ApplicationPreview $preview, ?string $dockerRegistryImageTag): bool
    {
        $preview->docker_registry_image_tag = $dockerRegistryImageTag;
        $changed = $preview->isDirty('docker_registry_image_tag');
        $preview->save();
        if ($changed) {
            PreviewAudit::record($preview->application, 'ui.application.preview_updated', $preview->pull_request_id, ['docker_registry_image_tag']);
        }

        return $changed;
    }
}
