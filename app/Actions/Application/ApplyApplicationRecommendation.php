<?php

namespace App\Actions\Application;

use App\Enums\ApplicationRecommendation;
use App\Models\Application;
use App\Traits\AuditsApplicationSettings;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Applies the fix of a recommendation (Recommendations section of the General page), or dismisses or restores it.
 * Used by Livewire Project\Application\Recommendations and Sections\ApplicationGeneralSection. The caller authorizes
 * `update`.
 */
class ApplyApplicationRecommendation
{
    use AsAction;
    use AuditsApplicationSettings;

    public function handle(Application $application, ApplicationRecommendation $recommendation): void
    {
        $recommendation->applyFix($application);
        $application->save();
        $this->saveApplicationSettingsWithAudit($application);
    }

    public function setDismissed(Application $application, ApplicationRecommendation $recommendation, bool $dismissed): void
    {
        $settings = $application->settings;
        $dismissedValues = collect($settings->dismissed_recommendations ?? [])->reject(fn ($value): bool => $value === $recommendation->value);
        $settings->dismissed_recommendations = ($dismissed ? $dismissedValues->push($recommendation->value) : $dismissedValues)->values()->all();
        $this->saveApplicationSettingsWithAudit($application);
    }
}
