<?php

namespace App\Livewire\Project;

use App\Actions\Project\ListProjects;
use App\Support\RemembersCanvasView;
use Illuminate\Contracts\View\View;
use Livewire\Component;

class Index extends Component
{
    use RemembersCanvasView;

    public $projects;

    public function mount(): void
    {
        if ($this->prefersCanvasView('projects')) {
            $this->redirectRoute('project.canvas.index', navigate: true);

            return;
        }

        $this->projects = ListProjects::run(auth()->user());
    }

    public function render(): View
    {
        return view('livewire.project.index', [
            'projectsJs' => $this->projects->all(),
        ]);
    }
}
