@props(['node', 'activeMenu'])

@php
    $nodeRouteParameters = ['node_uuid' => $node->uuid];
    $sentinelNeedsAttention = data_get(\Illuminate\Support\Facades\Cache::get($node->cacheKey()), 'status') !== 'connected'
        || ! $node->is_usable;
    $sentinelUpgradeAvailable = ! $sentinelNeedsAttention
        && (bool) auth()->user()?->can('manageSentinel', $node)
        && $node->needsSentinelUpgrade(\App\Actions\Node\FetchLatestSentinelRelease::run());
    // v4 server pages whose cluster equivalent lives on the cluster page; hidden when the user cannot open it.
    $nodeCluster = $node->cluster;
    $canViewNodeCluster = $nodeCluster !== null && (bool) auth()->user()?->can('view', $nodeCluster);
    $nodeClusterHref = fn (string $route, string $section = ''): ?string => $canViewNodeCluster
        ? route($route, ['cluster_uuid' => $nodeCluster->uuid]).$section
        : null;
    $nodeMenuItems = [
        [
            'label' => 'General',
            'route' => 'node.show',
            'active' => $activeMenu === 'general',
            'icon' => 'settings',
            'group' => 'Settings',
        ],
        [
            'label' => 'Internal DNS',
            'route' => 'node.internal-dns',
            'active' => $activeMenu === 'internal-dns',
            'icon' => 'network',
            'group' => 'Networking',
        ],
        [
            // The ingress role of each server, on the servers page of the cluster.
            'label' => 'Proxy',
            'href' => $nodeClusterHref('node-cluster.nodes'),
            'active' => false,
            'icon' => 'network',
            'group' => 'Networking',
            'visible' => $canViewNodeCluster,
        ],
        [
            'label' => 'Security',
            'unavailable' => true,
            'active' => false,
            'icon' => 'shield-alert',
            'group' => 'Security',
        ],
        [
            'label' => 'Sentinel',
            'route' => 'node.sentinel',
            'active' => $activeMenu === 'sentinel',
            'icon' => 'shield-star',
            'group' => 'Platform',
            'warning' => $sentinelNeedsAttention,
            'upgrade' => $sentinelUpgradeAvailable,
        ],
        [
            'label' => 'Applications',
            'route' => 'node.workloads',
            'active' => $activeMenu === 'workloads',
            'icon' => 'layers',
            'group' => 'Platform',
        ],
        [
            'label' => 'Containers',
            'route' => 'node.containers',
            'active' => $activeMenu === 'containers',
            'icon' => 'grid',
            'group' => 'Platform',
        ],
        [
            'label' => 'Terminal',
            'route' => 'node.command',
            'active' => $activeMenu === 'terminal',
            'icon' => 'browser-terminal',
            'group' => 'Operations',
            'navigate' => false,
            'visible' => auth()->user()?->can('canAccessTerminal'),
        ],
        [
            'label' => 'Images',
            'unavailable' => true,
            'active' => false,
            'icon' => 'layers',
            'group' => 'Operations',
        ],
        [
            'label' => 'Docker Cleanup',
            'href' => route('node.show', $nodeRouteParameters).'#node-image-cleanup-section',
            'active' => false,
            'icon' => 'broom',
            'group' => 'Operations',
        ],
        [
            // Registry credentials of a cluster are part of its image storage.
            'label' => 'Registries',
            'href' => $nodeClusterHref('node-cluster.advanced', '#node-cluster-image-storage-section'),
            'active' => false,
            'icon' => 'layers',
            'group' => 'Operations',
            'visible' => $canViewNodeCluster,
        ],
        [
            'label' => 'Log Drains',
            'unavailable' => true,
            'active' => false,
            'icon' => 'notifications',
            'group' => 'Operations',
        ],
        [
            'label' => 'Metrics',
            'route' => 'node.metrics',
            'active' => $activeMenu === 'metrics',
            'icon' => 'graph',
            'group' => 'Operations',
        ],
        [
            'label' => 'Analytics',
            'unavailable' => true,
            'active' => false,
            'icon' => 'analytics',
            'group' => 'Operations',
        ],
        [
            'label' => 'Activity',
            'route' => 'node.activity',
            'active' => $activeMenu === 'activity',
            'icon' => 'time-back',
            'group' => 'Operations',
        ],
        [
            'label' => 'Logs',
            'route' => 'node.logs',
            'active' => $activeMenu === 'logs',
            'icon' => 'file-content',
            'group' => 'Operations',
            'visible' => auth()->user()?->can('manageSentinel', $node),
        ],
        [
            'label' => 'Danger Zone',
            'route' => 'node.danger',
            'active' => $activeMenu === 'danger',
            'icon' => 'danger',
            'group' => 'Danger Zone',
            'visible' => auth()->user()?->can('delete', $node),
        ],
    ];

    $groupedNodeMenuItems = collect($nodeMenuItems)
        ->filter(fn (array $item): bool => $item['visible'] ?? true)
        ->values()
        ->groupBy('group');

    // Pages that the user can star (components/starred-menu)
    // Search and starring cover only the pages of this server.
    $routedNodeMenuItems = $groupedNodeMenuItems
        ->map(fn ($items) => $items->filter(fn (array $item): bool => isset($item['route']))->values())
        ->filter(fn ($items): bool => $items->isNotEmpty());
    $starrableMenuItems = $routedNodeMenuItems->flatten(1)
        ->map(fn (array $item): array => [
            'key' => $item['route'],
            'label' => $item['label'],
            'icon' => $item['icon'],
            'href' => route($item['route'], $nodeRouteParameters),
            'active' => $item['active'],
            'navigate' => $item['navigate'] ?? true,
        ])->values()->all();
@endphp

<x-main-nav-menu back-label="Servers">
    <div hidden data-settings-search-items="{{ json_encode(settingsSearchItems($routedNodeMenuItems, $nodeRouteParameters)) }}"></div>
    <nav aria-label="Server configuration sections"
        class="grid grid-cols-1 gap-0.5">
        <x-starred-menu.group menu="node" :items="$starrableMenuItems" />
        @foreach ($groupedNodeMenuItems as $groupLabel => $groupItems)
            @unless ($loop->first)
                <div class="my-2 border-t border-neutral-200 dark:border-white/[0.06]"
                    aria-hidden="true"></div>
            @endunless
            @foreach ($groupItems as $menuItem)
                @if ($menuItem['unavailable'] ?? false)
                    <span wire:key="node-settings-link-{{ str($menuItem['label'])->slug() }}"
                        class="menu-item cursor-not-allowed opacity-50" aria-disabled="true"
                        title="Not available on clusters yet">
                        <x-reicon :name="$menuItem['icon']" class="menu-item-icon" />
                        <span class="menu-item-label">{{ $menuItem['label'] }}</span>
                    </span>
                    @continue
                @endif
                <div class="starred-menu-row">
                <a wire:key="node-settings-link-{{ str($menuItem['label'])->slug() }}"
                    @class([
                        'menu-item',
                        'menu-item-active' => $menuItem['active'],
                    ])
                    @if ($menuItem['navigate'] ?? true) {{ wireNavigate() }} @endif
                    href="{{ $menuItem['href'] ?? route($menuItem['route'], $nodeRouteParameters) }}">
                    <x-reicon :name="$menuItem['icon']" class="menu-item-icon" />
                    <span class="menu-item-label">{{ $menuItem['label'] }}</span>
                    @if ($menuItem['warning'] ?? false)
                        <x-reicon name="alert-triangle" title="Sentinel needs attention"
                            class="ml-auto size-3.5 shrink-0 text-orange-500 dark:text-warning" />
                    @elseif ($menuItem['upgrade'] ?? false)
                        <span role="img" aria-label="Upgrade available" data-tooltip="Upgrade available"
                            class="ml-auto size-1.5 shrink-0 rounded-full bg-warning"></span>
                    @endif
                </a>
                @isset($menuItem['route'])
                    <x-starred-menu.toggle menu="node" :page="$menuItem['route']" :label="$menuItem['label']" />
                @endisset
                </div>
            @endforeach
        @endforeach
    </nav>
</x-main-nav-menu>
