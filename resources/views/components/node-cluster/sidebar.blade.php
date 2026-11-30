@props(['cluster', 'activeMenu', 'nodesNeedAttention' => false])

@php
    $clusterRouteParameters = ['cluster_uuid' => $cluster->uuid];
    $clusterMenuItems = collect([
        [
            'label' => 'General',
            'route' => 'node-cluster.show',
            'active' => $activeMenu === 'general',
            'icon' => 'settings',
            'group' => 'Settings',
        ],
        [
            'label' => 'Advanced',
            'route' => 'node-cluster.advanced',
            'active' => $activeMenu === 'advanced',
            'icon' => 'grid',
            'group' => 'Settings',
        ],
        [
            'label' => 'Resources',
            'route' => 'node-cluster.resources',
            'active' => $activeMenu === 'resources',
            'icon' => 'projects',
            'group' => 'Cluster',
        ],
        [
            'label' => 'Servers',
            'route' => 'node-cluster.nodes',
            'active' => $activeMenu === 'nodes',
            'icon' => 'servers',
            'group' => 'Network',
            'warning' => $nodesNeedAttention,
        ],
        [
            'label' => 'Firewall',
            'route' => 'node-cluster.firewall',
            'active' => $activeMenu === 'firewall',
            'icon' => 'shield-star',
            'group' => 'Network',
        ],
        [
            'label' => 'Danger Zone',
            'route' => 'node-cluster.delete',
            'active' => $activeMenu === 'danger',
            'icon' => 'danger',
            'group' => 'Danger Zone',
            'visible' => auth()->user()?->can('delete', $cluster),
        ],
    ])
        ->filter(fn (array $item): bool => $item['visible'] ?? true)
        ->values();
    $groupedClusterMenuItems = $clusterMenuItems->groupBy('group');
@endphp

<x-main-nav-menu back-label="Servers">
    <div hidden data-settings-search-items="{{ json_encode(settingsSearchItems($groupedClusterMenuItems, $clusterRouteParameters)) }}"></div>
    <nav aria-label="Cluster configuration sections"
        class="grid grid-cols-1 gap-0.5">
        @foreach ($groupedClusterMenuItems as $groupLabel => $groupItems)
            @unless ($loop->first)
                <div class="my-2 border-t border-neutral-200 dark:border-white/[0.06]"
                    aria-hidden="true"></div>
            @endunless
            @foreach ($groupItems as $menuItem)
                <a wire:key="node-cluster-settings-link-{{ str($menuItem['label'])->slug() }}"
                    @class([
                        'menu-item',
                        'menu-item-active' => $menuItem['active'],
                    ])
                    {{ wireNavigate() }}
                    href="{{ route($menuItem['route'], $clusterRouteParameters) }}">
                    <x-reicon :name="$menuItem['icon']" class="menu-item-icon" />
                    <span class="menu-item-label">{{ $menuItem['label'] }}</span>
                    @if ($menuItem['warning'] ?? false)
                        <x-reicon name="alert-triangle" data-testid="node-cluster-nodes-warning"
                            class="ml-auto size-3.5 shrink-0 text-orange-500 dark:text-warning" />
                    @endif
                </a>
            @endforeach
        @endforeach
    </nav>
</x-main-nav-menu>
