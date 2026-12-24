<?php

namespace App\Livewire\Project\Shared;

use App\Actions\Node\MoveClusterResource;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Support\ClusterResourceOperations as ClusterResourceOperationsPage;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Throwable;

/**
 * The v4 Resource Operations page for a cluster application, database, or stack: clone it or
 * move it to another environment of its team. A preview and a service of a stack have no page:
 * they belong to their application or stack.
 */
class ClusterResourceOperations extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public NodeWorkload|NodeStack $resource;

    public function mount(NodeWorkload|NodeStack $resource): void
    {
        $this->authorize('view', $resource);
        abort_if($resource instanceof NodeWorkload && ($resource->isPreview() || $resource->node_stack_id !== null), 404);
        $this->resource = $resource;
    }

    public function cloneTo(int|string|null $environmentId): mixed
    {
        try {
            return $this->redirect(ClusterResourceOperationsPage::clone($this->resource, $environmentId, auth()->user()), navigate: true);
        } catch (Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function moveTo(int|string|null $environmentId): mixed
    {
        try {
            return $this->redirect(ClusterResourceOperationsPage::move($this->resource, $environmentId, auth()->user()), navigate: true);
        } catch (Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render(): View
    {
        $canUpdate = auth()->user()?->can('update', $this->resource) ?? false;

        return view('livewire.project.shared.cluster-resource-operations', [
            'canUpdate' => $canUpdate,
            'projects' => $canUpdate ? ClusterResourceOperationsPage::projects($this->resource) : collect(),
            'environmentReferences' => $canUpdate ? MoveClusterResource::environmentReferences($this->resource) : [],
            'kind' => ClusterResourceOperationsPage::kind($this->resource),
        ]);
    }
}
