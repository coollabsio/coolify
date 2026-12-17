<?php

namespace App\Livewire\Project;

use App\Models\NodeStack;
use App\Models\NodeWorkload;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Component;

/**
 * The status of a cluster application, database, or stack in the top bar. The top bar is outside
 * the page component, so it polls on its own, like the v4 status components.
 */
class ClusterStatus extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public NodeWorkload|NodeStack $resource;

    public function mount(): void
    {
        $this->authorize('view', $this->resource);
    }

    public function render(): View
    {
        return view('livewire.project.cluster-status', [
            'status' => $this->resource->statusSummary(),
        ]);
    }
}
