<?php

namespace App\Support;

use App\Models\NodeCluster;
use App\Models\NodeWorkload;

/**
 * Maintenance mode of a cluster application (decision 0052), for both UIs: Livewire Project\ClusterApplication\Show and
 * Sections\ClusterMaintenanceSection (Svelte). UpdateNodeWorkloadProxyOptions saves it.
 */
final class ClusterMaintenance
{
    /**
     * The servers of the clusters of this application without `ingress.maintenance.v1`.
     *
     * @return list<string>
     */
    public static function unsupportedServers(NodeWorkload $workload): array
    {
        return NodeCluster::query()->whereKey($workload->clusterIds())->get()
            ->flatMap(fn (NodeCluster $cluster): array => $cluster->nodesWithoutIngressMaintenance())
            ->unique()
            ->values()
            ->all();
    }

    /**
     * Why maintenance mode cannot turn on now. It can always turn off.
     *
     * @param  list<string>  $unsupportedServers  From unsupportedServers().
     */
    public static function blockedReason(NodeWorkload $workload, array $unsupportedServers): ?string
    {
        return match (true) {
            (bool) $workload->is_maintenance_enabled => null,
            $unsupportedServers !== [] => 'Upgrade Sentinel on '.implode(', ', $unsupportedServers).' first.',
            ! $workload->hasIngressRoutes() => 'Add a domain first.',
            default => null,
        };
    }
}
