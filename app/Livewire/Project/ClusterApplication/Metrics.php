<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Actions\Node\ScaleNodeWorkload;
use App\Livewire\Project\Shared\Metrics as SharedMetrics;
use App\Models\Node;
use App\Models\NodeWorkload;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\View\View;
use Livewire\Attributes\Locked;
use Livewire\Attributes\Url;

/**
 * CPU and memory history of a cluster application, database, or stack service on one of its
 * replicas, read from the host Sentinel of its Node. The live and poll behavior is the v4 one.
 */
class Metrics extends SharedMetrics
{
    use AuthorizesRequests;

    #[Locked]
    public NodeWorkload $workload;

    /**
     * The replica to show: the Node uuid, with `:n` for instance n > 1 (decision 0042). A change
     * reloads the page, so the charts start fresh.
     */
    #[Url(as: 'node')]
    public string $placement = '';

    public function mount(NodeWorkload $workload): void
    {
        $this->workload = $workload;
        $this->authorize('view', $this->workload);
        $options = $this->placementOptions();
        if (! collect($options)->contains('value', $this->placement)) {
            $this->placement = (string) ($options[0]['value'] ?? '');
        }
    }

    public function updatedPlacement(): void
    {
        $this->redirect(route('project.cluster-application.metrics', [
            'project_uuid' => $this->workload->project->uuid,
            'environment_uuid' => $this->workload->environment->uuid,
            'workload_uuid' => $this->workload->uuid,
            'node' => $this->placement,
        ]), navigate: true);
    }

    public function loadData()
    {
        $this->authorize('view', $this->workload);
        [$node, $instance] = $this->selectedPlacement();
        if ($node === null) {
            return;
        }
        $this->validate(['interval' => 'required|integer|in:5,10,30,60,720,10080,43200']);
        try {
            $metrics = $node->getContainerMetrics($this->workload->containerNames($instance), $this->interval);
            if ($metrics === null) {
                return;
            }
            $this->dispatch("refreshChartData-{$this->chartId}-cpu", ['seriesData' => $metrics['cpu']]);
            $this->dispatch("refreshChartData-{$this->chartId}-memory", ['seriesData' => $metrics['memory']]);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /** @return list<array{value: string, label: string, node: Node}> One option for each replica, named with the server and `#n` when the server runs more than one. */
    private function placementOptions(): array
    {
        return array_map(fn (array $placement): array => [
            'value' => $placement['node']->uuid.($placement['instance'] > 1 ? ':'.$placement['instance'] : ''),
            'label' => $placement['label'],
            'node' => $placement['node'],
        ], ScaleNodeWorkload::labelledPlacements(ScaleNodeWorkload::placements($this->workload)));
    }

    /** @return array{0: ?Node, 1: int} */
    private function selectedPlacement(): array
    {
        [$uuid, $instance] = array_pad(explode(':', $this->placement, 2), 2, '1');
        $instance = max(1, (int) $instance);

        return [$this->workload->nodes()->where('nodes.uuid', $uuid)->wherePivot('instance', $instance)->first(), $instance];
    }

    public function render(): View
    {
        $options = $this->placementOptions();

        return view('livewire.project.cluster-application.metrics', [
            'placementOptions' => array_map(fn (array $option): array => ['value' => $option['value'], 'label' => $option['label']], $options),
            'node' => collect($options)->firstWhere('value', $this->placement)['node'] ?? null,
        ]);
    }
}
