<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Enums\NodeContainerSlot;
use App\Livewire\Project\Shared\Metrics as SharedMetrics;
use App\Models\Node;
use App\Models\NodeWorkload;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Illuminate\View\View;
use Livewire\Attributes\Locked;
use Livewire\Attributes\Url;

/**
 * CPU and memory history of a cluster application, database, or stack service on one of its
 * Nodes, read from the host Sentinel of that Node. The live and poll behavior is the v4 one.
 */
class Metrics extends SharedMetrics
{
    use AuthorizesRequests;

    #[Locked]
    public NodeWorkload $workload;

    /** Uuid of the Node to show. A change reloads the page, so the charts start fresh. */
    #[Url(as: 'node')]
    public string $nodeUuid = '';

    public function mount(NodeWorkload $workload): void
    {
        $this->workload = $workload;
        $this->authorize('view', $this->workload);
        $nodes = $this->placementNodes();
        if (! $nodes->contains('uuid', $this->nodeUuid)) {
            $this->nodeUuid = (string) $nodes->first()?->uuid;
        }
    }

    public function updatedNodeUuid(): void
    {
        $this->redirect(route('project.cluster-application.metrics', [
            'project_uuid' => $this->workload->project->uuid,
            'environment_uuid' => $this->workload->environment->uuid,
            'workload_uuid' => $this->workload->uuid,
            'node' => $this->nodeUuid,
        ]), navigate: true);
    }

    public function loadData()
    {
        $this->authorize('view', $this->workload);
        $node = $this->selectedNode();
        if ($node === null) {
            return;
        }
        $this->validate(['interval' => 'required|integer|in:5,10,30,60,720,10080,43200']);
        try {
            $metrics = $node->getContainerMetrics(
                array_map(fn (NodeContainerSlot $slot) => $slot->containerName($this->workload), NodeContainerSlot::cases()),
                $this->interval
            );
            if ($metrics === null) {
                return;
            }
            $this->dispatch("refreshChartData-{$this->chartId}-cpu", ['seriesData' => $metrics['cpu']]);
            $this->dispatch("refreshChartData-{$this->chartId}-memory", ['seriesData' => $metrics['memory']]);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /** @return Collection<int, Node> */
    private function placementNodes(): Collection
    {
        return $this->workload->nodes()->orderBy('name')->get();
    }

    private function selectedNode(): ?Node
    {
        return $this->workload->nodes()->where('nodes.uuid', $this->nodeUuid)->first();
    }

    public function render(): View
    {
        $nodes = $this->placementNodes();

        return view('livewire.project.cluster-application.metrics', [
            'nodes' => $nodes,
            'node' => $nodes->firstWhere('uuid', $this->nodeUuid),
        ]);
    }
}
