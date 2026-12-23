<?php

namespace App\Actions\Project;

use App\Models\Environment;
use App\Support\ValidationPatterns;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Validates and saves the name and the description of an environment (environment settings page).
 * Livewire\Project\EnvironmentEdit and its Svelte version (Web\Project\EnvironmentEditController) use this action.
 * The caller authorizes `update` on the environment.
 */
class UpdateEnvironment
{
    use AsAction;

    /**
     * @param  array{name?: mixed, description?: mixed}  $input
     *
     * @throws ValidationException
     */
    public function handle(Environment $environment, array $input): Environment
    {
        $data = ['name' => $input['name'] ?? null, 'description' => $input['description'] ?? null];
        Validator::make($data, [
            'name' => [
                ...ValidationPatterns::nameRules(),
                Rule::unique('environments', 'name')->where('project_id', $environment->project_id)->ignore($environment->id),
            ],
            'description' => ValidationPatterns::descriptionRules(),
        ], [...ValidationPatterns::combinedMessages(), 'name.unique' => 'Environment with this name already exists.'])->validate();

        $environment->update($data);

        return $environment;
    }
}
