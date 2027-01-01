<?php

namespace App\Support;

use App\Models\NodeCluster;
use App\Models\User;

/**
 * The `clusterLayout` and `navContext` props of the Svelte cluster pages (components/cluster/ClusterLayout.svelte):
 * the Svelte version of components/node-cluster/navbar.blade.php and components/node-cluster/sidebar.blade.php.
 */
final class ClusterLayout
{
    /**
     * @return array{clusterLayout: array<string, mixed>, navContext: list<array{depth: int, label: string, backTitle: string, name: string|null}>}
     */
    public static function props(NodeCluster $cluster, User $user): array
    {
        return [
            'clusterLayout' => [
                'uuid' => $cluster->uuid,
                'name' => $cluster->name,
                ...ClusterPageMenu::props([
                    ['key' => 'general', 'label' => 'General', 'route' => 'node-cluster.show', 'icon' => 'settings', 'group' => 'Settings'],
                    ['key' => 'advanced', 'label' => 'Advanced', 'route' => 'node-cluster.advanced', 'icon' => 'grid', 'group' => 'Settings'],
                    ['key' => 'resources', 'label' => 'Resources', 'route' => 'node-cluster.resources', 'icon' => 'layers', 'group' => 'Cluster'],
                    ['key' => 'nodes', 'label' => 'Servers', 'route' => 'node-cluster.nodes', 'icon' => 'servers', 'group' => 'Network', 'warning' => $cluster->hasNodesNeedingAttention()],
                    ['key' => 'firewall', 'label' => 'Firewall', 'route' => 'node-cluster.firewall', 'icon' => 'shield-star', 'group' => 'Network'],
                    ['key' => 'danger', 'label' => 'Danger Zone', 'route' => 'node-cluster.delete', 'icon' => 'danger', 'group' => 'Danger Zone', 'visible' => $user->can('delete', $cluster)],
                ], ['cluster_uuid' => $cluster->uuid]),
                'network' => [
                    // A cluster without servers has no network status.
                    'hasStatus' => $cluster->hasNetworkStatus(),
                    // The header shows the status only when it needs attention.
                    'showsBadge' => $cluster->showsNetworkStatusBadge(),
                    'label' => $cluster->networkStatusLabel(),
                    'type' => $cluster->networkStatusBadgeType(),
                    // A network sync runs in a queued job, so every page polls until it ends.
                    'isReconciling' => $cluster->network_status === 'reconciling',
                ],
            ],
            'navContext' => [['depth' => 0, 'label' => 'Servers', 'backTitle' => 'Back to the main menu', 'name' => null]],
        ];
    }
}
