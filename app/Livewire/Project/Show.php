<?php

namespace App\Livewire\Project;

use App\Actions\Project\ListProjectEnvironments;
use App\Livewire\Concerns\CreatesEnvironments;
use App\Livewire\Concerns\RemembersCanvasView;
use App\Models\Project;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class Show extends Component
{
    use AuthorizesRequests;
    use CreatesEnvironments;
    use RemembersCanvasView;

    public Project $project;

    public function mount(string $project_uuid)
    {
        try {
            $this->project = ListProjectEnvironments::run($project_uuid, currentTeam()->id);

            if ($this->prefersCanvasView('project')) {
                return $this->redirectRoute('project.canvas', ['project_uuid' => $this->project->uuid], navigate: true);
            }
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function navigateToEnvironment($projectUuid, $environmentUuid)
    {
        return redirectRoute($this, 'project.resource.index', [
            'project_uuid' => $projectUuid,
            'environment_uuid' => $environmentUuid,
        ]);
    }

    public function render(): View
    {
        return view('livewire.project.show', [
            'environmentsJs' => ListProjectEnvironments::rows($this->project, auth()->user()),
        ]);
    }
}
