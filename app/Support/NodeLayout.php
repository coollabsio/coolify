<?php

namespace App\Support;

use App\Actions\Node\FetchLatestSentinelRelease;
use App\Models\Node;
use App\Models\User;
use Illuminate\Support\Facades\Cache;

/**
 * The `nodeLayout` and `navContext` props of the Svelte Node pages (components/cluster/NodeLayout.svelte): the Svelte
 * version of components/node/navbar.blade.php and components/node/sidebar.blade.php.
 */
final class NodeLayout
{
    /**
     * @return array{nodeLayout: array<string, mixed>, navContext: list<array{depth: int, label: string, backTitle: string, name: string|null}>}
     */
    public static function props(Node $node, User $user): array
    {
        $cluster = $node->cluster;

        return [
            'nodeLayout' => [
                'uuid' => $node->uuid,
                'name' => $node->name,
                'cluster' => $cluster === null ? null : [
                    'name' => $cluster->name,
                    'href' => route('node-cluster.show', ['cluster_uuid' => $cluster->uuid], absolute: false),
                ],
                // Ready only when Sentinel is connected to Flux, like the server lists and the cluster map.
                'status' => $node->statusBadge(),
                ...ClusterPageMenu::props(self::menuItems($node, $user), ['node_uuid' => $node->uuid]),
            ],
            'navContext' => [['depth' => 0, 'label' => 'Servers', 'backTitle' => 'Back to the main menu', 'name' => null]],
        ];
    }

    /** @return list<array<string, mixed>> */
    private static function menuItems(Node $node, User $user): array
    {
        $sentinelNeedsAttention = data_get(Cache::get($node->cacheKey()), 'status') !== 'connected' || ! $node->is_usable;
        $canManageSentinel = $user->can('manageSentinel', $node);
        // v4 server pages whose cluster equivalent lives on the cluster page; hidden when the user cannot open it.
        $cluster = $node->cluster;
        $canViewCluster = $cluster !== null && $user->can('view', $cluster);
        $clusterHref = fn (string $route, string $section = ''): ?string => $canViewCluster
            ? route($route, ['cluster_uuid' => $cluster->uuid], absolute: false).$section
            : null;

        return [
            ['key' => 'general', 'label' => 'General', 'route' => 'node.show', 'icon' => 'settings', 'group' => 'Settings'],
            ['key' => 'internal-dns', 'label' => 'Internal DNS', 'route' => 'node.internal-dns', 'icon' => 'network', 'group' => 'Networking'],
            // The ingress role of each server, on the servers page of the cluster.
            ['key' => 'proxy', 'label' => 'Proxy', 'href' => $clusterHref('node-cluster.nodes'), 'icon' => 'network', 'group' => 'Networking', 'visible' => $canViewCluster],
            ['key' => 'security', 'label' => 'Security', 'disabled' => true, 'icon' => 'shield-alert', 'group' => 'Security'],
            ['key' => 'sentinel', 'label' => 'Sentinel', 'route' => 'node.sentinel', 'icon' => 'shield-star', 'group' => 'Platform',
                'warning' => $sentinelNeedsAttention,
                'upgrade' => ! $sentinelNeedsAttention && $canManageSentinel && $node->needsSentinelUpgrade(FetchLatestSentinelRelease::run())],
            ['key' => 'workloads', 'label' => 'Applications', 'route' => 'node.workloads', 'icon' => 'layers', 'group' => 'Platform'],
            ['key' => 'containers', 'label' => 'Containers', 'route' => 'node.containers', 'icon' => 'grid', 'group' => 'Platform'],
            ['key' => 'terminal', 'label' => 'Terminal', 'route' => 'node.command', 'icon' => 'browser-terminal', 'group' => 'Operations', 'navigate' => false, 'visible' => $user->can('canAccessTerminal')],
            ['key' => 'images', 'label' => 'Images', 'disabled' => true, 'icon' => 'layers', 'group' => 'Operations'],
            ['key' => 'docker-cleanup', 'label' => 'Docker Cleanup', 'href' => route('node.show', ['node_uuid' => $node->uuid], absolute: false).'#node-image-cleanup-section', 'icon' => 'broom', 'group' => 'Operations'],
            // Registry credentials of a cluster are part of its image storage.
            ['key' => 'registries', 'label' => 'Registries', 'href' => $clusterHref('node-cluster.advanced', '#node-cluster-image-storage-section'), 'icon' => 'layers', 'group' => 'Operations', 'visible' => $canViewCluster],
            ['key' => 'log-drains', 'label' => 'Log Drains', 'disabled' => true, 'icon' => 'notifications', 'group' => 'Operations'],
            ['key' => 'metrics', 'label' => 'Metrics', 'route' => 'node.metrics', 'icon' => 'graph', 'group' => 'Operations'],
            ['key' => 'analytics', 'label' => 'Analytics', 'disabled' => true, 'icon' => 'analytics', 'group' => 'Operations'],
            ['key' => 'activity', 'label' => 'Activity', 'route' => 'node.activity', 'icon' => 'time-back', 'group' => 'Operations'],
            ['key' => 'logs', 'label' => 'Logs', 'route' => 'node.logs', 'icon' => 'file-content', 'group' => 'Operations', 'visible' => $canManageSentinel],
            ['key' => 'danger', 'label' => 'Danger Zone', 'route' => 'node.danger', 'icon' => 'danger', 'group' => 'Danger Zone', 'visible' => $user->can('delete', $node)],
        ];
    }
}
