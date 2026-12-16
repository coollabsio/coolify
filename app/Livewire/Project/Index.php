<?php

namespace App\Livewire\Project;

use App\Actions\Project\ListProjects;
use App\Livewire\Concerns\RemembersCanvasView;
use App\Models\Project;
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

        $this->projects = ListProjects::run();
    }

    public function render(): View
    {
        return view('livewire.project.index', [
            'projectsJs' => $this->projects
                ->map(fn (Project $project): array => ListProjects::item($project, auth()->user()))
                ->values()->toArray(),
        ]);
    }
}
