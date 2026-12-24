<nav class="w-full max-w-none pb-3 lg:pb-0" wire:poll.30s="refreshAgentStatus">
    @teleport('#resource-star-slot-mobile')
        <livewire:star-toggle :resource="$server" :wire:key="'star-mobile-'.$server->getMorphClass().'-'.$server->uuid" />
    @endteleport
    <x-process-dialog @startproxy.window="processDialogOpen = true" closeWithX>
        <x-slot:title>Proxy Startup Logs</x-slot:title>
        <x-slot:content>
            <div class="flex h-full min-h-0 flex-col gap-3">
                @if ($server->id === 0)
                    <div class="shrink-0 rounded-lg border border-warning/30 bg-warning/10 p-3 text-sm text-warning">
                        <span class="font-semibold">Note:</span> This is the localhost server where Coolify runs.
                        During proxy restart, the connection may be temporarily lost.
                        If logs stop updating, please refresh the browser after a few minutes.
                    </div>
                @endif
                <div class="flex min-h-0 flex-1 flex-col">
                    <livewire:activity-monitor fullHeight />
                </div>
            </div>
        </x-slot:content>
    </x-process-dialog>

    @php
        $serverRouteParameters = ['server_uuid' => $server->uuid];
        $serverMenuItems = [
            [
                'label' => 'Configuration',
                'route' => 'server.show',
                'active' => request()->routeIs(
                    'server.show',
                    'server.advanced',
                    'server.private-key',
                    'server.cloud-provider-token',
                    'server.ca-certificate',
                    'server.cloudflare-tunnel',
                    'server.docker-cleanup',
                    'server.destinations',
                    'server.log-drains',
                    'server.metrics',
                    'server.swarm',
                    'server.delete',
                ),
            ],
            [
                'label' => 'Proxy',
                'route' => 'server.proxy',
                'active' => request()->routeIs('server.proxy', 'server.proxy.*'),
                'visible' => $server->isFunctional() && ! $server->isSwarmWorker() && $server->canHostResources(),
                'warning' => $this->hasTraefikOutdated || $this->hasPendingProxyConfiguration || $server->proxyRequestsP384Certificates() === false,
            ],
            [
                'label' => 'Sentinel',
                'route' => 'server.sentinel',
                'active' => request()->routeIs('server.sentinel', 'server.sentinel.*'),
                'visible' => $server->isFunctional()
                    && ! $server->isSwarm()
                    && ($server->canHostResources() || $server->isBuildServer())
                    && auth()->user()?->can('viewSentinel', $server),
                'warning' => $sentinelWarningOverride ?? ($server->isSentinelEnabled() && $server->sentinelStatus() === 'out_of_sync'),
            ],
            [
                'label' => 'Resources',
                'route' => 'server.resources',
                'active' => request()->routeIs('server.resources'),
                'visible' => $server->isFunctional(),
            ],
            [
                'label' => 'Terminal',
                'route' => 'server.command',
                'active' => $currentRoute === 'server.command',
                'navigate' => false,
                'visible' => $server->isFunctional() && auth()->user()?->can('canAccessTerminal'),
            ],
            [
                'label' => 'Security',
                'route' => 'server.security',
                'active' => request()->routeIs('server.security*'),
                // Also for a server that is not functional: a changed host key stops the connection, and the page to trust the new key is here.
                'visible' => auth()->user()?->can('update', $server),
            ],
        ];

        $serverMenuItems = array_values(array_filter(
            $serverMenuItems,
            fn (array $item): bool => $item['visible'] ?? true,
        ));
        $activeServerMenuItem = collect($serverMenuItems)->firstWhere('active', true) ?? $serverMenuItems[0];
        $activeServerMenuNavigation = ($activeServerMenuItem['navigate'] ?? true) ? 'navigate' : 'location';
        $activeServerMenuValue = $activeServerMenuNavigation.'|'.route(
            $activeServerMenuItem['route'],
            $serverRouteParameters,
        );
        $showSentinelStatus = $server->isFunctional()
            && $server->isSentinelEnabled()
            && auth()->user()?->can('viewSentinel', $server);
        $proxyCanBeStopped = in_array($proxyStatus, ['running', 'starting', 'restarting'], true);
        $showProxyActions = $currentRoute === 'server.proxy' || str_starts_with((string) $currentRoute, 'server.proxy.');
    @endphp

    @if ($this->hasPendingProxyConfiguration)
        @teleport('#configuration-warning-hud-slot')
            <div>
                <x-proxy-configuration-warning :can-restart="auth()->user()?->can('manageProxy', $server) ?? false" />
            </div>
        @endteleport

        @teleport('#configuration-warning-hud-slot-mobile')
            <div>
                <x-proxy-configuration-warning :can-restart="auth()->user()?->can('manageProxy', $server) ?? false" />
            </div>
        @endteleport
    @endif

    @teleport('#server-topbar-context')
        <div data-testid="server-topbar-context"
            class="flex min-w-0 items-center gap-1 text-[13px]">
            <span class="shrink-0 px-0.5 text-neutral-300 dark:text-fg-faint">/</span>
            <span class="relative flex min-w-0 shrink items-center gap-2 px-1"
                x-data="{ open: false, search: '', servers: @js($serverSwitcherOptions) }"
                @click.outside="open = false" @keydown.escape.window="open = false">
                <div class="flex h-8 max-w-56 min-w-0 items-center rounded-md transition-colors hover:bg-neutral-100 xl:max-w-72 dark:hover:bg-white/[0.05]">
                    <a href="{{ route('server.show', ['server_uuid' => $server->uuid]) }}" {{ wireNavigate() }} title="Go to server"
                        class="flex h-8 min-w-0 items-center pr-1 pl-2">
                        <span class="min-w-0 truncate font-semibold text-black dark:text-fg">
                            {{ $server->name }}
                        </span>
                    </a>
                    <button type="button" class="flex h-8 shrink-0 items-center px-0.5"
                        @click="open = !open" :aria-expanded="open" aria-label="Switch server">
                        <svg class="size-4 shrink-0 text-neutral-400 dark:text-fg-faint" viewBox="0 0 24 24"
                            fill="none" aria-hidden="true">
                            <path d="M8 9l4-4 4 4M8 15l4 4 4-4" stroke="currentColor" stroke-width="1.6"
                                stroke-linecap="round" stroke-linejoin="round" />
                        </svg>
                    </button>
                </div>
                <div x-cloak x-show="open" x-transition.origin.top.left
                    class="listbox-panel top-9! left-1! z-[90]! w-64! min-w-0!">
                    <div class="border-b border-neutral-200 p-1.5 dark:border-white/[0.08]">
                        <div class="relative">
                            <x-reicon name="search"
                                class="pointer-events-none absolute top-1/2 left-2 size-3 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                            <input type="search" x-model.debounce.100ms="search" placeholder="Filter servers…"
                                class="input h-7! w-full rounded-md! border-neutral-200! bg-white! py-0! pr-2! pl-7! text-[11px]! text-black! placeholder:text-neutral-400! dark:border-white/[0.1]! dark:bg-coolgray-100! dark:text-white! dark:placeholder:text-fg-faint!">
                        </div>
                    </div>
                    <template x-for="option in servers.filter((item) => item.name.toLowerCase().includes(search.toLowerCase()))"
                        :key="option.uuid">
                        <a :href="option.href" {{ wireNavigate() }} @click="open = false"
                            class="listbox-option gap-2.5!">
                            <span class="size-1.5 shrink-0 rounded-full"
                                :class="option.functional ? 'bg-success' : 'bg-error'"></span>
                            <span class="min-w-0 flex-1 truncate" x-text="option.name"></span>
                            <x-reicon name="check"
                                class="size-3.5 shrink-0 text-black dark:text-fg"
                                x-show="option.uuid === '{{ $server->uuid }}'" />
                        </a>
                    </template>
                </div>
            </span>
            <x-server.status-summary :server="$server" :proxy-status="$proxyStatus"
                :show-sentinel-status="$showSentinelStatus" />
            <livewire:star-toggle :resource="$server" :wire:key="'star-server-'.$server->uuid" />
        </div>
    @endteleport

    <div>
        {{-- Below xl: the title and the resource actions share one row. --}}
        <div class="mb-3 flex w-full min-w-0 items-start gap-3 xl:hidden">
            {{-- Name lives in the desktop topbar (teleport) from lg up. Below that the
                 mobile topbar has no resource context, so show the H1 through lg. --}}
            <div class="min-w-0 flex-1 lg:hidden">
                <div class="flex min-w-0 flex-col gap-2">
                    <h1 data-testid="server-subtitle"
                        class="min-w-0 truncate text-[24px]! leading-7! font-semibold! tracking-tight! text-black dark:text-fg">
                        {{ $server->name }}
                    </h1>
                    <div class="flex w-full min-w-0 items-center gap-2">
                        <x-server.status-summary :server="$server" :proxy-status="$proxyStatus"
                            :show-sentinel-status="$showSentinelStatus" />
                        @if ($showProxyActions && $traefikDashboardAvailable)
                            <a target="_blank" href="http://{{ formatHostForUrl((string) $serverIp) }}:8080" title="Open Traefik dashboard"
                                class="inline-flex h-6 shrink-0 items-center gap-1.5 rounded-full border border-neutral-200 bg-neutral-100 px-2 text-xs font-medium leading-none text-neutral-700 dark:border-white/[0.12] dark:bg-white/[0.07] dark:text-white">
                                <x-reicon name="external-link" class="size-3" />
                                Traefik
                            </a>
                        @endif
                    </div>
                </div>
            </div>

            {{-- Resource actions stay available below the desktop action HUD. Navigation lives in the sidebar. --}}
            <div class="ml-auto shrink-0">
                @if ($server->proxySet())
                    @can('manageProxy', $server)
                        @if ($showProxyActions)
                        <x-split-action id="server-mobile-actions">
                            @if ($proxyCanBeStopped)
                                <x-slot:main wire:loading.attr="disabled" wire:target="checkProxy,startProxy"
                                    @click="document.getElementById('server-mobile-restart-proxy-trigger')?.click()">
                                    <x-reicon name="restart" class="size-3.5" />
                                    Restart Proxy
                                </x-slot:main>
                                <button type="button" class="listbox-option justify-start! gap-2.5!"
                                    @click="open = false; document.getElementById('server-mobile-stop-proxy-trigger')?.click()"
                                    role="menuitem">
                                    <x-reicon name="stop-circle" class="size-3.5 text-error" />
                                    Stop Proxy
                                </button>
                            @else
                                <x-slot:main wire:loading.attr="disabled" wire:target="checkProxy,startProxy" @click="$wire.dispatch('checkProxyEvent')">
                                    <x-reicon name="play-circle" class="size-3.5" />
                                    Start Proxy
                                </x-slot:main>
                            @endif
                            <button type="button" class="listbox-option justify-start! gap-2.5!" wire:click="checkProxyStatus"
                                wire:loading.attr="disabled" @click="open = false" role="menuitem">
                                <x-reicon name="refresh" class="size-3.5 opacity-70" />
                                Refresh Proxy Status
                            </button>
                        </x-split-action>
                        @endif

                        {{-- Programmatic open only (proxy actions menu and the pending-changes warning).
                             Keep fully display:none so the modal shells never reserve a layout row. --}}
                        <div class="hidden" aria-hidden="true">
                            <x-modal-confirmation title="Confirm Proxy Restart?" buttonTitle="Restart Proxy"
                                submitAction="restart" :actions="[
                                    'This proxy will be stopped and started again.',
                                    'All resources hosted on Coolify will be unavailable during the restart.',
                                ]" :confirmWithText="false" :confirmWithPassword="false" step2ButtonText="Restart Proxy"
                                :dispatchEvent="true" dispatchEventType="restartEvent">
                                <x-slot:trigger>
                                    <button id="server-mobile-restart-proxy-trigger" type="button">
                                        Restart Proxy
                                    </button>
                                </x-slot:trigger>
                            </x-modal-confirmation>
                            <x-modal-confirmation title="Confirm Proxy Stopping?" buttonTitle="Stop Proxy"
                                submitAction="stop(true)" :actions="array_merge([
                                    'The Coolify proxy will be stopped.',
                                    'All resources hosted on Coolify will be unavailable.',
                                ], $forwardedHosts === [] ? [] : [
                                    'The proxy forwards domains of resources that moved to a cluster: '.implode(', ', $forwardedHosts).'. Clients with an old DNS answer get an error.',
                                ])" :confirmWithText="false" :confirmWithPassword="false" step2ButtonText="Stop Proxy"
                                :dispatchEvent="true" dispatchEventType="stopEvent">
                                <x-slot:trigger>
                                    <button id="server-mobile-stop-proxy-trigger" type="button">
                                        Stop Proxy
                                    </button>
                                </x-slot:trigger>
                            </x-modal-confirmation>
                        </div>
                    @endcan
                @endif

                <div class="hidden" aria-hidden="true">
                    <x-resource-heading-tabs class="min-w-0 flex-1">
                        @foreach ($serverMenuItems as $menuItem)
                            <a @class([
                                'app-tab shrink-0',
                                'app-tab-active' => $menuItem['active'],
                            ])
                                @if ($menuItem['active']) aria-current="page" @endif
                                @if ($menuItem['navigate'] ?? true) {{ wireNavigate() }} @endif
                                href="{{ route($menuItem['route'], $serverRouteParameters) }}">
                                {{ $menuItem['label'] }}
                            </a>
                        @endforeach
                    </x-resource-heading-tabs>
                </div>
            </div>
        </div>

        @php
            $canManageProxy = auth()->user()?->can('manageProxy', $server) ?? false;
        @endphp
        @if ($showProxyActions && $server->proxySet() && ($canManageProxy || $traefikDashboardAvailable))
        {{-- Teleport only with content: a filled slot renders as a floating panel. --}}
        @teleport('#resource-action-hud-slot')
        <div class="hidden xl:flex xl:w-auto xl:items-center">
            <div
                class="resource-heading-navbar application-heading-actions flex w-auto min-w-0 items-center justify-end gap-1 overflow-visible">
                @if ($traefikDashboardAvailable)
                    <div class="resource-heading-menus shrink-0">
                        <a class="app-tab shrink-0 gap-1" target="_blank" title="Open Traefik dashboard"
                            href="http://{{ formatHostForUrl((string) $serverIp) }}:8080">
                            <x-reicon name="external-link" class="size-3.5 shrink-0 opacity-70" />
                            Traefik Dashboard
                        </a>
                    </div>
                @endif
                @if ($canManageProxy)
                    <x-split-action id="server-desktop-actions" class="resource-heading-actions shrink-0">
                        @if ($proxyCanBeStopped)
                            <x-slot:main wire:loading.attr="disabled" wire:target="checkProxy,startProxy"
                                @click="document.getElementById('server-mobile-restart-proxy-trigger')?.click()">
                                <x-reicon name="restart" class="size-3.5" />
                                Restart Proxy
                            </x-slot:main>
                            <button type="button" class="listbox-option justify-start! gap-2.5!"
                                @click="open = false; document.getElementById('server-mobile-stop-proxy-trigger')?.click()"
                                role="menuitem">
                                <x-reicon name="stop-circle" class="size-3.5 text-error" />
                                Stop Proxy
                            </button>
                        @else
                            <x-slot:main wire:loading.attr="disabled" wire:target="checkProxy,startProxy" @click="$wire.dispatch('checkProxyEvent')">
                                <x-reicon name="play-circle" class="size-3.5" />
                                Start Proxy
                            </x-slot:main>
                        @endif
                        <button type="button" class="listbox-option justify-start! gap-2.5!" wire:click="checkProxyStatus"
                            wire:loading.attr="disabled" @click="open = false" role="menuitem">
                            <x-reicon name="refresh" class="size-3.5 opacity-70" />
                            Refresh Proxy Status
                        </button>
                    </x-split-action>
                @endif
            </div>
        </div>
        @endteleport
        @endif
    </div>

    @script
        <script>
            $wire.$on('checkProxyEvent', () => {
                try {
                    $wire.$call('checkProxy');
                } catch (error) {
                    console.error(error);
                    $wire.$dispatch('error', 'Failed to check proxy status. Please try again.');
                }
            });
            $wire.$on('restartEvent', () => {
                if ($wire.restartInitiated) return;
                window.dispatchEvent(new CustomEvent('startproxy'));
                $wire.$call('restart');
            });
            $wire.$on('startProxy', () => {
                window.dispatchEvent(new CustomEvent('startproxy'));
                $wire.$call('startProxy');
            });
            $wire.$on('stopEvent', () => {
                $wire.$call('stop');
            });
        </script>
    @endscript
</nav>
