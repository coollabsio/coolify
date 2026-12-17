<?php

namespace App\Actions\Application\Preview;

use App\Models\Application;
use App\Traits\AuditsApplicationSettings;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves whether pull requests get preview deployments and who may trigger them (Preview settings). Used by Livewire
 * Project\Application\Previews and Sections\PreviewDeploymentsSection. The caller authorizes `update`.
 */
class SavePreviewSettings
{
    use AsAction;
    use AuditsApplicationSettings;

    public function handle(Application $application, bool $isPreviewDeploymentsEnabled, bool $isPrDeploymentsPublicEnabled): void
    {
        $application->settings->is_preview_deployments_enabled = $isPreviewDeploymentsEnabled;
        $application->settings->is_pr_deployments_public_enabled = $isPrDeploymentsPublicEnabled;
        $this->saveApplicationSettingsWithAudit($application);
    }
}
