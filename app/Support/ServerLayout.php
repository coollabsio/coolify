<?php

namespace App\Support;

use App\Enums\ProxyTypes;
use App\Models\Server;
use App\Services\ClusterMove\ClusterMoveForward;
use App\Services\ProxyDashboardCacheService;
use Illuminate\Http\Request;
use Illuminate\Support\Carbon;

/**
 * The `serverLayout` and `navContext` props of the Svelte server pages (components/server/ServerLayout.svelte):
 * the Svelte version of livewire/server/navbar.blade.php (top bar context, status summary, star, proxy actions)
 * and of components/server/sidebar.blade.php (the server menu in the main sidebar).
 *
 * A server page controller passes `...ServerLayout::props($server, $request)` to Inertia::render().
 */
final class ServerLayout
{
    /**
     * @return array{serverLayout: array<string, mixed>, navContext: list<array{depth: int, label: string, backTitle: string, name: string}>}
     */
    public static function props(Server $server, Request $request): array
    {
        $user = $request->user();
        $parameters = ['server_uuid' => $server->uuid];
        $routeName = $request->route()?->getName();
        $menu = self::menu($server, $request);

        return [
            'serverLayout' => [
                'uuid' => $server->uuid,
                'name' => $server->name,
                'isCoolifyHost' => $server->id === 0,
                'menu' => $menu,
                'searchItems' => self::searchItems($menu),
                'switcher' => self::switcher($server, $request),
                'status' => self::status($server, $request),
                'canManageProxy' => $user?->can('manageProxy', $server) ?? false,
                // livewire/server/navbar.blade.php $showProxyActions: the proxy actions show on the proxy pages only.
                'showProxyActions' => $routeName === 'server.proxy' || str_starts_with((string) $routeName, 'server.proxy.'),
                // Domains of resources that moved to a cluster, for the "Stop Proxy" confirmation.
                'forwardedHosts' => ClusterMoveForward::forwardedHostsOn($server),
                'starred' => $user ? $user->stars()->where('starrable_type', $server->getMorphClass())->where('starrable_id', $server->id)->exists() : false,
                'urls' => [
                    'show' => route('server.show', $parameters, absolute: false),
                    'proxy' => route('server.proxy', $parameters, absolute: false),
                    'sentinel' => route('server.sentinel', $parameters, absolute: false),
                    'status' => route('server.layout.status', ['uuid' => $server->uuid], absolute: false),
                    'star' => route('server.layout.star', ['uuid' => $server->uuid], absolute: false),
                    'proxyStart' => route('server.layout.proxy.start', ['uuid' => $server->uuid], absolute: false),
                    'proxyRestart' => route('server.layout.proxy.restart', ['uuid' => $server->uuid], absolute: false),
                    'proxyStop' => route('server.layout.proxy.stop', ['uuid' => $server->uuid], absolute: false),
                    'proxyCheck' => route('server.layout.proxy.check', ['uuid' => $server->uuid], absolute: false),
                    // The client appends /{activityId}.
                    'activity' => str(route('server.layout.status', ['uuid' => $server->uuid], absolute: false))->beforeLast('/status')->append('/activity')->value(),
                ],
            ],
            // registerMainNavContext(0, ...) of components/server/sidebar.blade.php.
            'navContext' => [['depth' => 0, 'label' => 'Servers', 'backTitle' => 'Back to the main menu', 'name' => $server->name]],
        ];
    }

    /**
     * The state that changes without a page load (Livewire Navbar: poll, ProxyStatusChangedUI, Sentinel events).
     *
     * @return array{functional: bool, proxySet: bool, proxyStatus: string, proxyConfigurationPending: bool, proxyCertificatesNeedReset: bool, traefikOutdated: bool, showSentinelStatus: bool, sentinelEnabled: bool, sentinelStatus: string, sentinelExpiresInMilliseconds: int|null, traefikDashboardUrl: string|null, hostKeyPending: bool}
     */
    public static function status(Server $server, Request $request): array
    {
        $user = $request->user();
        $proxyStatus = $server->proxy->status ?? 'unknown';
        $proxySet = $server->proxySet();
        $functional = $server->isFunctional();
        $sentinelStatusStartedAt = $server->sentinel_waiting_since ?? Carbon::parse($server->sentinel_updated_at);
        $sentinelTimeoutSeconds = $server->sentinel_waiting_since !== null
            ? $server->firstSentinelReportTimeoutSeconds()
            : $server->waitBeforeDoingSshCheck();
        $sentinelEnabled = $server->isSentinelEnabled();
        $serverIp = $server->id === 0 ? base_ip() : $server->ip;
        $dashboardAvailable = false;
        if ($proxyStatus === 'running') {
            try {
                $dashboardAvailable = ProxyDashboardCacheService::isTraefikDashboardAvailableFromCache($server);
            } catch (\Throwable) {
                $dashboardAvailable = false;
            }
        }

        return [
            'functional' => $functional,
            'proxySet' => $proxySet,
            'proxyStatus' => $proxyStatus,
            'proxyConfigurationPending' => $proxySet && $server->hasPendingProxyConfiguration(),
            'proxyCertificatesNeedReset' => $server->proxyRequestsP384Certificates() === false,
            'traefikOutdated' => $server->proxyType() === ProxyTypes::TRAEFIK->value && $server->hasCurrentTraefikOutdatedInfo(),
            'showSentinelStatus' => $functional && $sentinelEnabled && ($user?->can('viewSentinel', $server) ?? false),
            'sentinelEnabled' => $sentinelEnabled,
            'sentinelStatus' => $server->sentinelStatus(),
            'sentinelExpiresInMilliseconds' => $sentinelEnabled ? max(0, ($sentinelStatusStartedAt->copy()->addSeconds($sentinelTimeoutSeconds)->timestamp - now()->timestamp) * 1000) : null,
            'traefikDashboardUrl' => $dashboardAvailable ? 'http://'.formatHostForUrl((string) $serverIp).':8080' : null,
            'hostKeyPending' => filled($server->settings->ssh_host_key_pending),
        ];
    }

    /**
     * Livewire Navbar::$serverSwitcherOptions: the servers of the current team, each linked to the same page.
     *
     * @return list<array{uuid: string, name: string, href: string, functional: bool}>
     */
    private static function switcher(Server $server, Request $request): array
    {
        $routeName = $request->route()?->getName();
        $routeParameters = $request->route()?->parameters() ?? [];

        $servers = currentTeam()?->servers()
            ->with('settings:id,server_id,is_reachable,is_usable,force_disabled')
            ->orderBy('name')
            ->get() ?? collect([$server]);

        return $servers
            ->map(function (Server $item) use ($routeName, $routeParameters): array {
                try {
                    $href = $routeName
                        ? route($routeName, [...$routeParameters, 'server_uuid' => $item->uuid], absolute: false)
                        : route('server.show', $item->uuid, absolute: false);
                } catch (\Throwable) {
                    $href = route('server.show', $item->uuid, absolute: false);
                }

                return ['uuid' => $item->uuid, 'name' => $item->name, 'href' => $href, 'functional' => $item->isFunctional()];
            })
            ->values()
            ->all();
    }

    /**
     * components/server/sidebar.blade.php $serverMenuItems, grouped. `key` is the activeMenu/activeSubMenu value.
     *
     * @return list<array{group: string, items: list<array<string, mixed>>}>
     */
    private static function menu(Server $server, Request $request): array
    {
        $user = $request->user();
        $functional = $server->isFunctional();
        $parameters = ['server_uuid' => $server->uuid];
        $link = fn (string $route): string => route($route, $parameters, absolute: false);

        $items = [
            ['key' => 'general', 'label' => 'General', 'route' => 'server.show', 'icon' => 'settings', 'group' => 'Settings'],
            ['key' => 'advanced', 'label' => 'Advanced', 'route' => 'server.advanced', 'icon' => 'grid', 'group' => 'Settings', 'disabled' => ! $functional],
            ['key' => 'private-key', 'label' => 'Private Key', 'route' => 'server.private-key', 'icon' => 'keys', 'group' => 'Settings', 'warning' => (bool) $server->privateKey?->isWeak()],
            ['key' => 'cloud-provider-token', 'label' => 'Cloud Token', 'route' => 'server.cloud-provider-token', 'icon' => 'subscription', 'group' => 'Settings',
                'visible' => (bool) ($server->hetzner_server_id || $server->vultr_instance_id || $server->digitalocean_droplet_id || $server->hostinger_virtual_machine_id)],
            ['key' => 'ca-certificate', 'label' => 'CA Certificate', 'route' => 'server.ca-certificate', 'icon' => 'file', 'group' => 'Settings', 'disabled' => ! $functional],
            ['key' => 'security', 'label' => 'Security', 'route' => 'server.security', 'icon' => 'shield-alert', 'group' => 'Security',
                'visible' => $user?->can('update', $server) ?? false,
                'warning' => filled($server->settings->ssh_host_key_pending),
                'warning_label' => 'SSH host key change pending',
                'children' => [
                    ['key' => 'overview', 'label' => 'General', 'href' => $link('server.security'), 'icon' => 'settings'],
                    ['key' => 'patches', 'label' => 'Patching', 'href' => $link('server.security.patches'), 'icon' => 'refresh', 'visible' => $functional],
                    ['key' => 'vulnerabilities', 'label' => 'Vulnerabilities', 'href' => $link('server.security.vulnerabilities'), 'icon' => 'shield-alert', 'visible' => $functional],
                ]],
            ['key' => 'cloudflare-tunnel', 'label' => 'Cloudflare Tunnel', 'route' => 'server.cloudflare-tunnel', 'icon' => 'cloudflare', 'group' => 'Networking', 'visible' => ! $server->isLocalhost()],
            ['key' => 'proxy', 'label' => 'Proxy', 'route' => 'server.proxy', 'icon' => 'network', 'group' => 'Platform',
                'visible' => ! $server->isSwarmWorker() && $server->canHostResources(),
                'warning' => $server->hasCurrentTraefikOutdatedInfo(),
                'disabled' => ! $functional,
                'tracks' => 'proxy',
                'children' => [
                    ['key' => 'configuration', 'label' => 'Configuration', 'href' => $link('server.proxy'), 'icon' => 'settings'],
                    ['key' => 'dynamic-confs', 'label' => 'Dynamic Configurations', 'href' => $link('server.proxy.dynamic-confs'), 'icon' => 'sliders', 'visible' => $server->proxySet()],
                    ['key' => 'certificates', 'label' => 'TLS Certificates', 'href' => $link('server.proxy.certificates'), 'icon' => 'shield-star', 'visible' => $server->proxyType() === ProxyTypes::TRAEFIK->value],
                    ['key' => 'logs', 'label' => 'Logs', 'href' => $link('server.proxy.logs'), 'icon' => 'file-content', 'visible' => $server->proxySet()],
                ]],
            ['key' => 'sentinel', 'label' => 'Sentinel', 'route' => 'server.sentinel', 'icon' => 'shield-star', 'group' => 'Platform',
                'visible' => ! $server->isSwarm() && ($server->canHostResources() || $server->isBuildServer()) && ($user?->can('viewSentinel', $server) ?? false),
                'disabled' => ! $functional,
                'tracks' => 'sentinel',
                'children' => [
                    ['key' => 'configuration', 'label' => 'Configuration', 'href' => $link('server.sentinel'), 'icon' => 'settings'],
                    ['key' => 'logs', 'label' => 'Logs', 'href' => $link('server.sentinel.logs'), 'icon' => 'file-content'],
                ]],
            ['key' => 'resources', 'label' => 'Resources', 'route' => 'server.resources', 'icon' => 'layers', 'group' => 'Platform', 'disabled' => ! $functional],
            ['key' => 'terminal', 'label' => 'Terminal', 'route' => 'server.command', 'icon' => 'browser-terminal', 'group' => 'Operations',
                'visible' => $user?->can('canAccessTerminal') ?? false, 'disabled' => ! $functional],
            ['key' => 'destinations', 'label' => 'Destinations', 'route' => 'server.destinations', 'icon' => 'destinations', 'group' => 'Networking', 'disabled' => ! $functional],
            ['key' => 'swarm', 'label' => 'Swarm', 'route' => 'server.swarm', 'icon' => 'layers', 'group' => 'Networking',
                'visible' => $server->isSwarm() || ($server->team->usesSwarm() && ! $server->isBuildServer() && ! $server->settings->is_cloudflare_tunnel)],
            ['key' => 'docker-images', 'label' => 'Images', 'route' => 'server.docker-images', 'icon' => 'layers', 'group' => 'Operations', 'disabled' => ! $functional],
            ['key' => 'docker-cleanup', 'label' => 'Docker Cleanup', 'route' => 'server.docker-cleanup', 'icon' => 'broom', 'group' => 'Operations', 'disabled' => ! $functional],
            ['key' => 'github-runners', 'label' => 'GitHub Runners', 'route' => 'server.github-runners', 'icon' => 'play-circle', 'group' => 'Operations',
                'visible' => ! $server->isLocalhost(), 'experimental' => true, 'disabled' => ! $functional],
            ['key' => 'registries', 'label' => 'Registries', 'route' => 'server.registries', 'icon' => 'layers', 'group' => 'Operations',
                'visible' => $user?->can('update', $server) ?? false, 'disabled' => ! $functional],
            ['key' => 'log-drains', 'label' => 'Log Drains', 'route' => 'server.log-drains', 'icon' => 'notifications', 'group' => 'Operations', 'disabled' => ! $functional],
            ['key' => 'metrics', 'label' => 'Metrics', 'route' => 'server.metrics', 'icon' => 'graph', 'group' => 'Operations', 'disabled' => ! $functional],
            ['key' => 'analytics', 'label' => 'Analytics', 'route' => 'server.analytics', 'icon' => 'analytics', 'group' => 'Operations',
                'visible' => ! $server->isSwarm() && ! $server->isBuildServer(), 'disabled' => ! $functional],
            ['key' => 'transfer', 'label' => 'Transfer', 'route' => 'server.transfer', 'icon' => 'arrow-right', 'group' => 'Operations', 'experimental' => true,
                'visible' => ! $server->isLocalhost() && ($user?->can('update', $server) ?? false), 'disabled' => ! $functional],
            // The Coolify host (id 0) cannot be deleted.
            ['key' => 'danger', 'label' => 'Danger Zone', 'route' => 'server.delete', 'icon' => 'danger', 'group' => 'Danger Zone', 'visible' => ! $server->is_coolify_host],
        ];

        return collect($items)
            ->filter(fn (array $item): bool => $item['visible'] ?? true)
            ->map(fn (array $item): array => [
                'key' => $item['key'],
                // The route name: the key of a star (components/starred-menu).
                'route' => $item['route'],
                'label' => $item['label'],
                'href' => $link($item['route']),
                'icon' => $item['icon'],
                'group' => $item['group'],
                'disabled' => $item['disabled'] ?? false,
                // The attention mark (its label) of components/server/sidebar.blade.php.
                'warning' => ($item['warning'] ?? false) ? ($item['warning_label'] ?? 'Needs attention') : null,
                'experimental' => $item['experimental'] ?? false,
                'navigate' => $item['navigate'] ?? true,
                'tracks' => $item['tracks'] ?? null,
                'children' => collect($item['children'] ?? [])
                    ->filter(fn (array $child): bool => $child['visible'] ?? true)
                    ->map(fn (array $child): array => [
                        'key' => $child['key'],
                        'label' => $child['label'],
                        'href' => $child['href'],
                        'icon' => $child['icon'],
                        'navigate' => $child['navigate'] ?? true,
                    ])->values()->all(),
            ])
            ->groupBy('group')
            ->map(fn ($groupItems, string $group): array => ['group' => $group, 'items' => $groupItems->values()->all()])
            ->values()
            ->all();
    }

    /**
     * settingsSearchItems() of bootstrap/helpers/shared.php for the command palette ("This page").
     *
     * @param  list<array{group: string, items: list<array<string, mixed>>}>  $menu
     * @return list<array{label: string, breadcrumb: string, search_text: string, href: string, navigate: bool}>
     */
    private static function searchItems(array $menu): array
    {
        $items = [];
        $add = function (string $label, string $breadcrumb, string $href, bool $navigate) use (&$items): void {
            $items[] = ['label' => $label, 'breadcrumb' => $breadcrumb, 'search_text' => $label.' '.$breadcrumb, 'href' => url($href), 'navigate' => $navigate];
        };
        foreach ($menu as $group) {
            foreach ($group['items'] as $item) {
                if ($item['disabled']) {
                    continue;
                }
                $add($item['label'], $group['group'], $item['href'], $item['navigate']);
                foreach ($item['children'] as $child) {
                    $add($child['label'], $group['group'].' · '.$item['label'], $child['href'], $child['navigate']);
                }
            }
        }

        return $items;
    }
}
