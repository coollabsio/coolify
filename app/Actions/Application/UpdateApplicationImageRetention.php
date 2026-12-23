<?php

namespace App\Actions\Application;

use App\Models\Application;
use App\Traits\AuditsApplicationSettings;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves how many rollback images Coolify keeps for an application (Images to keep). Used by Livewire
 * Project\Application\Rollback and the Svelte section (Sections\RollbackSection). The caller authorizes `update`
 * and validates the number (0 to 100).
 */
class UpdateApplicationImageRetention
{
    use AsAction;
    use AuditsApplicationSettings;

    public function handle(Application $application, int $dockerImagesToKeep): void
    {
        $application->settings->docker_images_to_keep = $dockerImagesToKeep;
        $this->saveApplicationSettingsWithAudit($application);
    }
}
