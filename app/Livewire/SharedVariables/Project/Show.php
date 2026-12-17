<?php

namespace App\Livewire\SharedVariables\Project;

use App\Actions\Shared\CreateSharedVariable;
use App\Actions\Shared\SaveSharedVariablesDevView;
use App\Livewire\Concerns\RemembersCanvasView;
use App\Models\Project;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class Show extends Component
{
    use AuthorizesRequests;
    use RemembersCanvasView;

    public Project $project;

    public string $view = 'normal';

    public ?string $variables = null;

    protected $listeners = ['refreshEnvs' => 'refreshEnvs', 'saveKey' => 'saveKey', 'environmentVariableDeleted' => 'refreshEnvs'];

    public function saveKey($data)
    {
        try {
            $this->authorize('update', $this->project);

            CreateSharedVariable::run($this->project, 'project', $data);
            $this->project->refresh();
            $this->getDevView();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function mount(?string $project_uuid = null)
    {
        $projectUuid = $project_uuid ?? request()->route('project_uuid');
        $teamId = currentTeam()->id;
        $project = Project::where('team_id', $teamId)->where('uuid', $projectUuid)->first();
        if (! $project) {
            return redirect()->route('dashboard');
        }
        $this->authorize('viewSharedVariables', $project);
        $this->project = $project;
        if ($this->prefersCanvasView('project_variables')) {
            return $this->redirectRoute('shared-variables.project.canvas', ['project_uuid' => $project->uuid], navigate: true);
        }
        $this->getDevView();
    }

    public function switch()
    {
        try {
            $this->authorize('viewSharedVariables', $this->project);
            $this->view = $this->view === 'normal' ? 'dev' : 'normal';
            $this->getDevView();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function getDevView()
    {
        $this->variables = $this->formatEnvironmentVariables($this->project->environment_variables->sortBy('key'));
    }

    private function formatEnvironmentVariables($variables)
    {
        return $variables->map(fn ($item) => formatEnvVariableForDevView($item, auth()->user()?->can('viewSensitive', $item) ?? false))->join("\n");
    }

    public function submit()
    {
        // Parse before the save, so that an invalid "# coolify:" line changes nothing and keeps the edited text.
        try {
            $this->authorize('update', $this->project);
            $variables = SaveSharedVariablesDevView::make()->parse($this->variables);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }

        try {
            if (SaveSharedVariablesDevView::run($this->project, 'project', $variables)) {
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
        $this->project->refresh();
        $this->getDevView();
    }

    public function render()
    {
        return view('livewire.shared-variables.project.show');
    }
}
