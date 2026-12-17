<?php

namespace App\Livewire\Project;

use App\Actions\Project\UpdateEnvironment;
use App\Models\Application;
use App\Models\Project;
use App\Support\ValidationPatterns;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\Rule;
use Livewire\Attributes\Locked;
use Livewire\Component;

class EnvironmentEdit extends Component
{
    use AuthorizesRequests;

    public Project $project;

    public Application $application;

    #[Locked]
    public $environment;

    public string $name;

    public ?string $description = null;

    protected function rules(): array
    {
        return [
            'name' => [
                ...ValidationPatterns::nameRules(),
                Rule::unique('environments', 'name')->where('project_id', $this->project->id)->ignore($this->environment->id),
            ],
            'description' => ValidationPatterns::descriptionRules(),
        ];
    }

    protected function messages(): array
    {
        return [...ValidationPatterns::combinedMessages(), 'name.unique' => 'Environment with this name already exists.'];
    }

    public function mount(string $project_uuid, string $environment_uuid)
    {
        try {
            $this->project = Project::ownedByCurrentTeam()->where('uuid', $project_uuid)->firstOrFail();
            $this->environment = $this->project->environments()->where('uuid', $environment_uuid)->firstOrFail();
            $this->syncData();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    private function syncData(bool $toModel = false): void
    {
        if ($toModel) {
            UpdateEnvironment::run($this->environment, [
                'name' => $this->name,
                'description' => $this->description,
            ]);
        } else {
            $this->name = $this->environment->name;
            $this->description = $this->environment->description;
        }
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->environment);
            $this->syncData(true);
            redirectRoute($this, 'project.environment.edit', [
                'environment_uuid' => $this->environment->uuid,
                'project_uuid' => $this->project->uuid,
            ]);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render()
    {
        return view('livewire.project.environment-edit');
    }
}
