<?php

namespace App\Livewire\Project;

use App\Actions\Project\DeleteProject as DeleteProjectAction;
use App\Models\Project;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Component;

class DeleteProject extends Component
{
    use AuthorizesRequests;

    public array $parameters;

    #[Locked]
    public int $project_id;

    public bool $disabled = false;

    public string $projectName = '';

    public function mount()
    {
        $this->parameters = get_route_parameters();
        $this->projectName = Project::ownedByCurrentTeam()->findOrFail($this->project_id)->name;
    }

    public function delete()
    {
        try {
            $this->validate([
                'project_id' => 'required|int',
            ]);
            $project = Project::ownedByCurrentTeam()->findOrFail($this->project_id);
            $this->authorize('delete', $project);

            $error = DeleteProjectAction::run($project);
            if ($error === null) {
                return redirectRoute($this, 'project.index');
            }

            return $this->dispatch('error', $error);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }
}
