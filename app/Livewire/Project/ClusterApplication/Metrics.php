<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Actions\Server\LoadServerMetrics;
use App\Livewire\Project\Shared\Metrics as SharedMetrics;
use App\Models\NodeWorkload;
use App\Support\ClusterMetrics;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\Rule;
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
        $options = ClusterMetrics::placementOptions($this->workload);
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
        $this->validate(['interval' => ['required', 'integer', Rule::in(LoadServerMetrics::INTERVALS)]]);
        try {
            $metrics = ClusterMetrics::load($this->workload, $this->placement, $this->interval);
            if ($metrics === null) {
                return;
            }
            $this->dispatch("refreshChartData-{$this->chartId}-cpu", ['seriesData' => $metrics['cpu']]);
            $this->dispatch("refreshChartData-{$this->chartId}-memory", ['seriesData' => $metrics['memory']]);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render(): View
    {
        $options = ClusterMetrics::placementOptions($this->workload);

        return view('livewire.project.cluster-application.metrics', [
            'placementOptions' => array_map(fn (array $option): array => ['value' => $option['value'], 'label' => $option['label']], $options),
            'node' => collect($options)->firstWhere('value', $this->placement)['node'] ?? null,
        ]);
    }
}
