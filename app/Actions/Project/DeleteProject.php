<?php

namespace App\Actions\Project;

use App\Models\Project;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Deletes a project without resources (Delete project on the project settings page). Livewire\Project\DeleteProject and
 * its Svelte version (Web\Project\ProjectEditController::destroy()) use this action. The caller authorizes `delete`.
 */
class DeleteProject
{
    use AsAction;

    /**
     * @return string|null the error message (HTML) when the project still has resources, else null (deleted)
     */
    public function handle(Project $project): ?string
    {
        if ($project->isEmpty()) {
            $project->delete();

            return null;
        }

        return '<strong>Project '.e($project->name).'</strong> has resources defined, please delete them first.';
    }
}
