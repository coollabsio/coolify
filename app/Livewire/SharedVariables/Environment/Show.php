<?php

namespace App\Livewire\SharedVariables\Environment;

use App\Actions\Shared\CreateSharedVariable;
use App\Actions\Shared\SaveSharedVariablesDevView;
use App\Livewire\Concerns\RemembersCanvasView;
use App\Models\Application;
use App\Models\Project;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class Show extends Component
{
    use AuthorizesRequests;
    use RemembersCanvasView;

    public Project $project;

    public Application $application;

    public $environment;

    public array $parameters;

    public string $view = 'normal';

    public ?string $variables = null;

    protected $listeners = ['refreshEnvs' => 'refreshEnvs', 'saveKey', 'environmentVariableDeleted' => 'refreshEnvs'];

    public function saveKey($data)
    {
        try {
            $this->authorize('update', $this->environment);

            CreateSharedVariable::run($this->environment, 'environment', $data);
            $this->environment->refresh();
            $this->getDevView();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function mount(?string $project_uuid = null, ?string $environment_uuid = null)
    {
        $this->parameters = get_route_parameters();
        $projectUuid = $project_uuid ?? request()->route('project_uuid');
        $environmentUuid = $environment_uuid ?? request()->route('environment_uuid');

        $this->project = Project::ownedByCurrentTeam()->where('uuid', $projectUuid)->firstOrFail();
        $this->environment = $this->project->environments()->where('uuid', $environmentUuid)->firstOrFail();
        $this->authorize('viewSharedVariables', $this->environment);
        if ($this->prefersCanvasView('environment_variables')) {
            return $this->redirectRoute('shared-variables.environment.canvas', ['project_uuid' => $this->project->uuid, 'environment_uuid' => $this->environment->uuid], navigate: true);
        }
        $this->getDevView();
    }

    public function switch()
    {
        $this->authorize('viewSharedVariables', $this->environment);
        $this->view = $this->view === 'normal' ? 'dev' : 'normal';
        $this->getDevView();
    }

    public function getDevView()
    {
        $this->variables = $this->formatEnvironmentVariables($this->environment->environment_variables->sortBy('key'));
    }

    private function formatEnvironmentVariables($variables)
    {
        return $variables->map(fn ($item) => formatEnvVariableForDevView($item, auth()->user()?->can('viewSensitive', $item) ?? false))->join("\n");
    }

    public function submit()
    {
        // Parse before the save, so that an invalid "# coolify:" line changes nothing and keeps the edited text.
        try {
            $this->authorize('update', $this->environment);
            $variables = SaveSharedVariablesDevView::make()->parse($this->variables);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }

        try {
            if (SaveSharedVariablesDevView::run($this->environment, 'environment', $variables)) {
                $this->dispatch('success', 'Environment variables updated.');
            }
            $this->getDevView();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        } finally {
            $this->refreshEnvs();
        }
    }

    public function refreshEnvs()
    {
        $this->environment->refresh();
        $this->getDevView();
    }

    public function render()
    {
        return view('livewire.shared-variables.environment.show');
    }
}
