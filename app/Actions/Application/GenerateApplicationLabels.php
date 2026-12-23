<?php

namespace App\Actions\Application;

use App\Models\Application;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Replaces the container labels of an application with the labels that Coolify generates from its settings
 * (Reset to defaults, and the automatic regeneration of the General form). Returns the labels, one per line.
 */
class GenerateApplicationLabels
{
    use AsAction;

    public function handle(Application $application): string
    {
        $labels = str(implode('|coolify|', generateLabelsApplication($application)))->replace('|coolify|', "\n")->toString();
        $application->custom_labels = base64_encode($labels);
        $application->save();

        return $labels;
    }
}
