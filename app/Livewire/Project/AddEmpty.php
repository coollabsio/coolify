<?php

namespace App\Livewire\Project;

use App\Actions\Project\CreateProject;
use App\Models\Project;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;

class AddEmpty extends Component
{
    use AuthorizesRequests;

    public string $name;

    public string $description = '';

    public function submit()
    {
        try {
            $this->authorize('create', Project::class);
            $project = CreateProject::run([
                'name' => $this->name ?? null,
                'description' => $this->description,
            ], currentTeam()->id);

            return redirect()->to(CreateProject::redirectRoute($project));
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }
}
