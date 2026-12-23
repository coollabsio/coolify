<?php

namespace App\Actions\Project;

use App\Models\Project;
use App\Support\ValidationPatterns;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Validates and creates an empty project (the model creates its production environment). The Livewire
 * "New Project" form (Livewire\Project\AddEmpty) and its Svelte version (Web\ProjectController::store())
 * use this action. The caller authorizes the user.
 */
class CreateProject
{
    use AsAction;

    /**
     * @param  array{name?: mixed, description?: mixed}  $input
     *
     * @throws ValidationException
     */
    public function handle(array $input, int $teamId): Project
    {
        Validator::make($input, [
            'name' => ValidationPatterns::nameRules(),
            'description' => ValidationPatterns::descriptionRules(),
        ], ValidationPatterns::combinedMessages())->validate();

        return Project::create([
            'name' => $input['name'],
            'description' => $input['description'] ?? '',
            'team_id' => $teamId,
            'uuid' => new_public_id(),
        ]);
    }

    /**
     * The resources page of the production environment, where both forms go after the project is created.
     */
    public static function redirectRoute(Project $project): string
    {
        $productionEnvironment = $project->environments()->where('name', 'production')->first();

        return route('project.resource.index', [
            'project_uuid' => $project->uuid,
            'environment_uuid' => $productionEnvironment->uuid,
        ]);
    }
}
