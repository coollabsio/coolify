<?php

namespace App\Actions\Application;

use App\Models\Application;
use App\Traits\AuditsApplicationSettings;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The "Debug logs" option of the deployment logs (Livewire Project\Application\Deployment\Show::toggleDebug(),
 * DeploymentNavbar::show_debug(), and DeploymentController::debug()). The caller authorizes `update`.
 */
class ToggleApplicationDebugLogs
{
    use AsAction, AuditsApplicationSettings;

    /**
     * @return bool The new value of is_debug_enabled.
     */
    public function handle(Application $application): bool
    {
        $application->settings->is_debug_enabled = ! $application->settings->is_debug_enabled;
        $this->saveApplicationSettingsWithAudit($application);

        return (bool) $application->settings->is_debug_enabled;
    }
}
