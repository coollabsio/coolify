<?php

namespace App\Support;

use App\Actions\Node\ScaleNodeWorkload;
use App\Models\Node;
use App\Models\NodeWorkload;

/**
 * The CPU and memory history of one replica of a cluster application, for both UIs: Livewire
 * Project\ClusterApplication\Metrics and Sections\ClusterMetricsSection (Svelte).
 */
final class ClusterMetrics
{
    /**
     * One option for each replica, named with the server and `#n` when the server runs more than one. The value is the
     * Node uuid, with `:n` for instance n > 1 (decision 0042).
     *
     * @return list<array{value: string, label: string, node: Node}>
     */
    public static function placementOptions(NodeWorkload $workload): array
    {
        return array_map(fn (array $placement): array => [
            'value' => $placement['node']->uuid.($placement['instance'] > 1 ? ':'.$placement['instance'] : ''),
            'label' => $placement['label'],
            'node' => $placement['node'],
        ], ScaleNodeWorkload::labelledPlacements(ScaleNodeWorkload::placements($workload)));
    }

    /**
     * The series of a placement (a value of placementOptions()), or null when the workload has no such replica or
     * Sentinel has no answer.
     *
     * @return array{cpu: mixed, memory: mixed}|null
     */
    public static function load(NodeWorkload $workload, string $placement, int $interval): ?array
    {
        [$uuid, $instance] = array_pad(explode(':', $placement, 2), 2, '1');
        $instance = max(1, (int) $instance);
        $node = $workload->nodes()->where('nodes.uuid', $uuid)->wherePivot('instance', $instance)->first();

        return $node?->getContainerMetrics($workload->containerNames($instance), $interval);
    }
}
