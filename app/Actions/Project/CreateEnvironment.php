<?php

namespace App\Actions\Project;

use App\Models\Environment;
use App\Models\Project;
use App\Support\ValidationPatterns;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Validates and creates an environment in a project. The Livewire "New Environment" modal (Livewire\Concerns\CreatesEnvironments,
 * on the project page and the project canvas) and its Svelte version (Web\ProjectShowController::storeEnvironment()) use this
 * action. The caller authorizes the user (`update` on the project).
 */
class CreateEnvironment
{
    use AsAction;

    /**
     * @param  array{name?: mixed, description?: mixed}  $input
     *
     * @throws ValidationException
     */
    public function handle(Project $project, array $input): Environment
    {
        Validator::make($input, [
            'name' => [...ValidationPatterns::nameRules(), Rule::unique('environments', 'name')->where('project_id', $project->id)],
            'description' => ValidationPatterns::descriptionRules(),
        ], [...ValidationPatterns::combinedMessages(), 'name.unique' => 'Environment with this name already exists.'])->validate();

        return Environment::create([
            'name' => $input['name'],
            'project_id' => $project->id,
            'uuid' => new_public_id(),
        ]);
    }
}
