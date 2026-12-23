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

    /**
     * @param  ?bool  $useProductionValuesInPreviews  Null keeps the current value.
     */
    public function handle(Application $application, bool $isPreviewDeploymentsEnabled, bool $isPrDeploymentsPublicEnabled, ?bool $useProductionValuesInPreviews = null): void
    {
        $application->settings->is_preview_deployments_enabled = $isPreviewDeploymentsEnabled;
        $application->settings->is_pr_deployments_public_enabled = $isPrDeploymentsPublicEnabled;
        if ($useProductionValuesInPreviews !== null) {
            $application->settings->use_production_values_in_previews = $useProductionValuesInPreviews;
        }
        $this->saveApplicationSettingsWithAudit($application);
    }

    /**
     * Saves only the fork approval policy, so that a stale value in another save cannot turn approval off.
     */
    public function saveForkApproval(Application $application, bool $isPrDeploymentsPublicApprovalRequired): void
    {
        $application->settings->is_pr_deployments_public_approval_required = $isPrDeploymentsPublicApprovalRequired;
        $this->saveApplicationSettingsWithAudit($application);
    }
}
