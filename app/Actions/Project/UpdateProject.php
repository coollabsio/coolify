<?php

namespace App\Actions\Project;

use App\Models\Project;
use App\Support\ValidationPatterns;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Validates and saves the name and the description of a project (project settings page). Livewire\Project\Edit and
 * its Svelte version (Web\Project\ProjectEditController) use this action. The caller authorizes `update` on the project.
 */
class UpdateProject
{
    use AsAction;

    /**
     * @param  array{name?: mixed, description?: mixed}  $input
     *
     * @throws ValidationException
     */
    public function handle(Project $project, array $input): Project
    {
        $data = ['name' => $input['name'] ?? null, 'description' => $input['description'] ?? null];
        Validator::make($data, [
            'name' => ValidationPatterns::nameRules(),
            'description' => ValidationPatterns::descriptionRules(),
        ], ValidationPatterns::combinedMessages())->validate();

        $project->update($data);

        return $project;
    }
}
