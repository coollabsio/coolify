<?php

namespace App\Actions\Project;

use App\Models\Environment;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Deletes an environment without resources (Delete environment on the environment settings page).
 * Livewire\Project\DeleteEnvironment and its Svelte version (Web\Project\EnvironmentEditController::destroy()) use this
 * action. The caller authorizes `delete`.
 */
class DeleteEnvironment
{
    use AsAction;

    /**
     * @return string|null the error message (HTML) when the environment still has resources, else null (deleted)
     */
    public function handle(Environment $environment): ?string
    {
        if ($environment->isEmpty()) {
            $environment->delete();

            return null;
        }

        return '<strong>Environment '.e($environment->name).'</strong> has defined resources, please delete them first.';
    }
}
