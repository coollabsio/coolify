<?php

namespace App\Livewire\Project\Shared;

use App\Actions\Node\CloneClusterStack;
use App\Actions\Node\CloneClusterWorkload;
use App\Actions\Node\MoveClusterResource;
use App\Models\Environment;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\Project;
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
            $this->authorize('update', $this->resource);
            $environment = $this->findResourceTeamEnvironment($environmentId);
            if ($environment === null) {
                $this->dispatch('error', 'Environment not found.');

                return null;
            }
            $this->authorize('createAnyResource', [$environment]);
            $clone = $this->resource instanceof NodeStack
                ? CloneClusterStack::run($this->resource, $environment, auth()->user())
                : CloneClusterWorkload::run($this->resource, $environment, auth()->user());
            auditLog('ui.resource.cloned', [
                'team_id' => $this->resource->team_id,
                'resource_uuid' => $this->resource->uuid,
                'resource_name' => $this->resource->name,
                'resource_type' => class_basename($this->resource),
                'clone_uuid' => $clone->uuid,
                'environment_id' => $environment->id,
            ]);

            return $this->redirect($clone->link() ?? route('dashboard'), navigate: true);
        } catch (Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function moveTo(int|string|null $environmentId): mixed
    {
        try {
            $this->authorize('update', $this->resource);
            $environment = $this->findResourceTeamEnvironment($environmentId);
            if ($environment === null) {
                $this->dispatch('error', 'Environment not found.');

                return null;
            }
            $this->authorize('createAnyResource', [$environment]);
            MoveClusterResource::run($this->resource, $environment);
            auditLog('ui.resource.moved', [
                'team_id' => $this->resource->team_id,
                'resource_uuid' => $this->resource->uuid,
                'resource_name' => $this->resource->name,
                'resource_type' => class_basename($this->resource),
                'environment_id' => $environment->id,
            ]);

            return $this->redirect($this->resource->refresh()->link() ?? route('dashboard'), navigate: true);
        } catch (Throwable $e) {
            return handleError($e, $this);
        }
    }

    /** Cloning and moving stay inside the resource team; the session team can differ after a team switch. */
    private function findResourceTeamEnvironment(int|string|null $environmentId): ?Environment
    {
        return Environment::query()
            ->whereRelation('project', 'team_id', $this->resource->team_id)
            ->find($environmentId);
    }

    public function render(): View
    {
        $canUpdate = auth()->user()?->can('update', $this->resource) ?? false;

        return view('livewire.project.shared.cluster-resource-operations', [
            'canUpdate' => $canUpdate,
            'projects' => $canUpdate
                ? Project::query()->where('team_id', $this->resource->team_id)->with('environments')->orderByRaw('LOWER(name)')->get()
                : collect(),
            'environmentReferences' => $canUpdate ? MoveClusterResource::environmentReferences($this->resource) : [],
            'kind' => match (true) {
                $this->resource instanceof NodeStack => 'stack',
                $this->resource->isDatabase() => 'database',
                default => 'application',
            },
        ]);
    }
}
