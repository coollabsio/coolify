<script lang="ts" module>
    import type { Snippet } from 'svelte';
    import type { ServerLayoutData } from './types';

    export type { ServerLayoutData } from './types';

    export type ServerLayoutProps = {
        /** The `serverLayout` prop of App\Support\ServerLayout::props(): pass it on as `<ServerLayout {serverLayout} ...>`. */
        serverLayout: ServerLayoutData;
        /** The activeMenu of <x-server.sidebar> (the `key` of a menu item: general, advanced, proxy, ...). */
        activeMenu: string;
        /** The activeSubMenu of <x-server.sidebar> (configuration, logs, overview, ...). */
        activeSubMenu?: string | null;
        /** The page body: one grid cell next to the (hidden) in-page sidebar, like the Blade pages. */
        children: Snippet;
        /** livewire/server/canvas.blade.php: a full-height column (navbar, sidebar, then the canvas), without the settings grid. */
        canvas?: boolean;
    };
</script>

<script lang="ts">
    // The frame of every server page: livewire/server/navbar.blade.php (top bar context with the server switcher,
    // status summary, and star; proxy actions and logs; pending proxy changes) and components/server/sidebar.blade.php
    // (the server menu in the main sidebar). The live state comes from ServerLayoutController (poll, team events).
    import { page } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ProcessDialog from '@/components/ui/ProcessDialog.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SplitAction from '@/components/ui/SplitAction.svelte';
    import StarredMenuGroup from '@/components/starred-menu/StarredMenuGroup.svelte';
    import StarredMenuToggle from '@/components/starred-menu/StarredMenuToggle.svelte';
    import AttentionMark from '@/components/ui/AttentionMark.svelte';
    import ExperimentalIcon from '@/components/ui/ExperimentalIcon.svelte';
    import { clickOutside, visit } from '@/lib/shell.svelte';
    import { toast } from '@/lib/toast';
    import { alpineFade } from '@/lib/transitions';
    import ActivityLog from './ActivityLog.svelte';
    import ServerStatusSummary from './ServerStatusSummary.svelte';
    import { listenTeamEvent, requestJson, teleport } from './api';
    import type { ServerLayoutStatus } from './types';

    let { serverLayout: layout, activeMenu, activeSubMenu = null, children, canvas = false }: ServerLayoutProps = $props();

    // The live state; a new `serverLayout` prop (page visit or partial reload) replaces it.
    let liveStatus = $state<ServerLayoutStatus | null>(null);
    let starred = $state(untrack(() => layout.starred));
    let sentinelOutOfSync = $state(false);
    let checking = $state(false);
    let restartInitiated = false;
    let lastNotifiedStatus: string | null = null;
    let switcherOpen = $state(false);
    let switcherSearch = $state('');
    let warningOpen = $state(false);
    let warningOpenMobile = $state(false);
    let logsOpen = $state(false);
    let activityUrl = $state<string | null>(null);
    let restartConfirmOpen = $state(false);
    let stopConfirmOpen = $state(false);

    const status = $derived(liveStatus ?? layout.status);
    const live = $derived({ ...layout, status });
    const proxyCanBeStopped = $derived(['running', 'starting', 'restarting'].includes(status.proxyStatus));
    const proxyNeedsWarning = $derived(status.proxyConfigurationPending || status.traefikOutdated || (status.proxySet && status.proxyStatus !== 'running') || status.proxyCertificatesNeedReset);
    // components/starred-menu: a disabled page cannot be opened, so it is not starrable.
    const starrable = $derived(layout.menu.flatMap((group) => group.items).filter((item) => !item.disabled)
        .map((item) => ({ key: item.route, label: item.label, icon: item.icon, href: item.href, active: activeMenu === item.key, navigate: item.navigate })));
    const teamId = $derived((page.props.auth as { team?: { id: number } | null } | undefined)?.team?.id);
    const filteredServers = $derived(layout.switcher.filter((item) => item.name.toLowerCase().includes(switcherSearch.toLowerCase())));
    const showDesktopActions = $derived(layout.showProxyActions && status.proxySet && (layout.canManageProxy || status.traefikDashboardUrl !== null));

    $effect(() => {
        void layout;
        untrack(() => {
            liveStatus = null;
            starred = layout.starred;
        });
    });

    // components/server/sidebar.blade.php: Sentinel becomes out of sync when no report arrives before the timeout.
    $effect(() => {
        const current = status;
        let timer: ReturnType<typeof setTimeout> | undefined;
        function update(outOfSync: boolean, expiresInMilliseconds: number | null) {
            clearTimeout(timer);
            sentinelOutOfSync = outOfSync;
            if (!outOfSync && expiresInMilliseconds !== null) {
                timer = setTimeout(() => (sentinelOutOfSync = true), expiresInMilliseconds);
            }
        }
        update(current.sentinelEnabled && current.sentinelStatus === 'out_of_sync', current.sentinelExpiresInMilliseconds);
        const onSentinelStatusChanged = (event: Event) => {
            const detail = (event as CustomEvent<{ outOfSync: boolean; expiresInMilliseconds: number | null }>).detail;
            update(detail.outOfSync, detail.expiresInMilliseconds);
        };
        window.addEventListener('sentinel-status-changed', onSentinelStatusChanged);
        return () => {
            clearTimeout(timer);
            window.removeEventListener('sentinel-status-changed', onSentinelStatusChanged);
        };
    });

    async function refreshStatus(): Promise<ServerLayoutStatus | null> {
        const body = await requestJson<ServerLayoutStatus>(layout.urls.status);
        if (body) {
            liveStatus = body;
        }
        return body;
    }

    /** Livewire Navbar::showNotification(): a toast when the proxy reaches a new state. */
    function notifyProxyStatus(previousStatus: string, next: ServerLayoutStatus): void {
        const proxyStatus = next.proxyStatus;
        if (['running', 'exited', 'error'].includes(proxyStatus)) {
            restartInitiated = false;
        }
        if (lastNotifiedStatus === proxyStatus) {
            return;
        }
        if (proxyStatus === 'running') {
            if (['exited', 'stopped', 'unknown'].includes(previousStatus)) {
                toast('success', 'Success', 'Proxy is running.');
                lastNotifiedStatus = proxyStatus;
            }
        } else if (proxyStatus === 'exited') {
            if (previousStatus === 'running') {
                toast('info', 'Info', 'Proxy has exited.');
                lastNotifiedStatus = proxyStatus;
            }
        } else if (['stopping', 'starting', 'restarting'].includes(proxyStatus)) {
            lastNotifiedStatus = proxyStatus;
        } else if (proxyStatus === 'error') {
            toast('error', 'Error', 'Proxy restart failed. Check logs.');
            lastNotifiedStatus = proxyStatus;
        }
    }

    async function onProxyStatusChanged(payload: Record<string, unknown>): Promise<void> {
        const previousStatus = status.proxyStatus;
        const activityId = payload.activityId;
        if (typeof activityId === 'number') {
            activityUrl = `${layout.urls.activity}/${activityId}`;
            logsOpen = true;
        }
        const next = await refreshStatus();
        if (next) {
            notifyProxyStatus(previousStatus, next);
        }
    }

    // Livewire Navbar: wire:poll.30s="refreshAgentStatus" and the team channel listeners.
    $effect(() => {
        const id = teamId;
        const timer = setInterval(() => {
            if (document.visibilityState === 'visible') {
                refreshStatus();
            }
        }, 30000);
        const stops = [
            listenTeamEvent(id, 'ProxyStatusChangedUI', onProxyStatusChanged),
            listenTeamEvent(id, 'SentinelRestarted', () => refreshStatus()),
            listenTeamEvent(id, 'SentinelSynchronized', () => refreshStatus()),
        ];
        return () => {
            clearInterval(timer);
            stops.forEach((stop) => stop());
        };
    });

    async function toggleStar(): Promise<void> {
        const body = await requestJson<{ starred: boolean }>(layout.urls.star, { method: 'POST' });
        if (body) {
            starred = body.starred;
        }
    }

    /** Livewire Navbar::checkProxyStatus(). */
    async function checkProxyStatus(): Promise<void> {
        if (checking) {
            return;
        }
        checking = true;
        const previousStatus = status.proxyStatus;
        const body = await requestJson<ServerLayoutStatus & { error: string | null }>(layout.urls.proxyCheck, { method: 'POST' });
        checking = false;
        if (body) {
            if (body.error) {
                toast('error', 'Error', body.error);
            }
            liveStatus = body;
            notifyProxyStatus(previousStatus, body);
        }
    }

    /**
     * Livewire Navbar: checkProxyEvent -> checkProxy() -> startProxy(). The logs dialog opens before the start call
     * (the `startproxy` window event) and waits for the activity. A failed request closes it: Livewire shows no
     * dialog when the check fails, and this endpoint runs the check and the start together.
     */
    async function startProxy(): Promise<void> {
        checking = true;
        activityUrl = null;
        logsOpen = true;
        const body = await requestJson<{ activityId: number | null }>(layout.urls.proxyStart, { method: 'POST' });
        checking = false;
        if (!body) {
            logsOpen = false;
            return;
        }
        if (logsOpen) {
            activityUrl = body.activityId ? `${layout.urls.activity}/${body.activityId}` : null;
        }
        refreshStatus();
    }

    /** Livewire Navbar: restartEvent -> the logs dialog, restart(). The job sends the activity with ProxyStatusChangedUI. */
    async function restartProxy(): Promise<true> {
        if (restartInitiated) {
            return true;
        }
        restartInitiated = true;
        activityUrl = null;
        logsOpen = true;
        const body = await requestJson<{ ok: boolean }>(layout.urls.proxyRestart, { method: 'POST' });
        if (!body) {
            restartInitiated = false;
        }
        return true;
    }

    async function stopProxy(): Promise<true> {
        await requestJson<{ ok: boolean }>(layout.urls.proxyStop, { method: 'POST' });
        return true;
    }

    function openRestartConfirmation(): void {
        warningOpen = false;
        warningOpenMobile = false;
        restartConfirmOpen = true;
    }
</script>

{#snippet star(key: string)}
    <button type="button" onclick={toggleStar} data-star={key}
        title={starred ? 'Remove from the dashboard' : 'Add to the dashboard'}
        aria-label={starred ? 'Unstar' : 'Star'} aria-pressed={starred ? 'true' : 'false'}
        class={[
            'flex size-7 shrink-0 items-center justify-center rounded-md transition-colors hover:bg-neutral-100 dark:hover:bg-white/[0.05]',
            starred ? 'text-warning' : 'text-neutral-400 hover:text-black dark:text-fg-faint dark:hover:text-fg',
        ]}>
        <Reicon name={starred ? 'star-filled' : 'star'} />
    </button>
{/snippet}

{#snippet configurationWarning(mobile: boolean)}
    <!-- components/proxy-configuration-warning.blade.php -->
    <div class="relative" use:clickOutside={() => (mobile ? (warningOpenMobile = false) : (warningOpen = false))}>
        <button type="button" aria-label="Proxy changes not applied" aria-haspopup="dialog" aria-expanded={mobile ? warningOpenMobile : warningOpen}
            onclick={() => (mobile ? (warningOpenMobile = !warningOpenMobile) : (warningOpen = !warningOpen))}
            class="flex h-8 items-center justify-center gap-1.5 rounded-lg px-2 text-amber-700 transition-colors hover:bg-amber-100 dark:text-warning dark:hover:bg-warning/10">
            <Reicon name="alert-triangle" />
            <span class="hidden text-xs font-medium 2xl:inline">Changes pending</span>
        </button>
        {#if mobile ? warningOpenMobile : warningOpen}
            <div transition:alpineFade={{ duration: 150 }} role="dialog"
                class="surface-popover fixed top-14 left-1/2 z-[1100] w-[calc(100vw-2rem)] max-w-sm -translate-x-1/2 rounded-lg p-3 lg:absolute lg:top-full lg:right-0 lg:left-auto lg:mt-2 lg:translate-x-0">
                <div class="flex items-start gap-2.5">
                    <span class="flex size-7 shrink-0 items-center justify-center rounded-md bg-amber-100 text-amber-700 dark:bg-warning/10 dark:text-warning">
                        <Reicon name="alert-triangle" />
                    </span>
                    <div class="min-w-0 flex-1">
                        <p class="text-[13px] leading-4 font-semibold text-neutral-950 dark:text-fg">
                            Your configuration changed, please restart the proxy.
                        </p>
                        {#if layout.canManageProxy}
                            <button type="button" onclick={openRestartConfirmation}
                                class="mt-0.5 inline-flex items-center gap-0.5 text-[11px] leading-4 font-semibold text-coollabs transition-colors hover:text-coollabs-100 dark:text-brand-light dark:hover:text-brand-light/80">
                                Restart proxy
                                <Reicon name="arrow-right" class="size-2.5" />
                            </button>
                        {/if}
                    </div>
                </div>
            </div>
        {/if}
    </div>
{/snippet}

{#snippet proxyActions(id: string, className: string)}
    <SplitAction {id} class={className}
        mainProps={{ disabled: checking, onclick: () => (proxyCanBeStopped ? (restartConfirmOpen = true) : startProxy()) }}>
        {#snippet main()}
            {#if proxyCanBeStopped}
                <Reicon name="restart" class="size-3.5" />
                Restart Proxy
            {:else}
                <Reicon name="play-circle" class="size-3.5" />
                Start Proxy
            {/if}
        {/snippet}
        {#snippet children(close)}
            {#if proxyCanBeStopped}
                <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem"
                    onclick={() => { close(); stopConfirmOpen = true; }}>
                    <Reicon name="stop-circle" class="size-3.5 text-error" />
                    Stop Proxy
                </button>
            {/if}
            <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" disabled={checking}
                onclick={() => { close(); checkProxyStatus(); }}>
                <Reicon name="refresh" class="size-3.5 opacity-70" />
                Refresh Proxy Status
            </button>
        {/snippet}
    </SplitAction>
{/snippet}

{#snippet menu(placement: string)}
    <nav aria-label="Server configuration sections" class="grid grid-cols-1 gap-0.5" data-placement={placement}>
        <StarredMenuGroup menu="server" items={starrable} />
        {#each layout.menu as group, groupIndex (group.group)}
            {#if groupIndex > 0}
                <div class="my-2 border-t border-neutral-200 dark:border-white/[0.06]" aria-hidden="true"></div>
            {/if}
            {#each group.items as item (item.key)}
                {#if item.disabled}
                    <span class="menu-item cursor-not-allowed opacity-40" aria-disabled="true" title="Validate the server connection first.">
                        <Reicon name={item.icon} class="menu-item-icon" />
                        <span class="menu-item-label">{item.label}</span>
                    </span>
                {:else}
                    <div class="starred-menu-row">
                        <a href={item.href} use:visit={item.navigate} class={['menu-item', activeMenu === item.key && 'menu-item-active']}>
                            <Reicon name={item.icon} class="menu-item-icon" />
                            <span class="menu-item-label">{item.label}</span>
                            {#if item.tracks === 'proxy'}
                                {#if proxyNeedsWarning}
                                    <AttentionMark label="Proxy needs attention" />
                                {/if}
                            {:else if item.tracks === 'sentinel'}
                                {#if sentinelOutOfSync}
                                    <AttentionMark label="Sentinel is out of sync" />
                                {/if}
                            {:else if item.warning}
                                <AttentionMark label={item.warning} />
                            {:else if item.experimental}
                                <ExperimentalIcon class="ml-auto shrink-0" />
                            {/if}
                        </a>
                        <StarredMenuToggle menu="server" page={item.route} label={item.label} />
                    </div>
                    {#if activeMenu === item.key && item.children.length}
                        <div class="col-span-full grid grid-cols-1 gap-0.5 border-l border-neutral-200 pl-2 dark:border-white/[0.08]">
                            {#each item.children as child (child.key)}
                                <a href={child.href} use:visit={child.navigate} class={['menu-item', activeSubMenu === child.key && 'menu-item-active']}>
                                    <Reicon name={child.icon} class="menu-item-icon" />
                                    <span class="menu-item-label">{child.label}</span>
                                </a>
                            {/each}
                        </div>
                    {/if}
                {/if}
            {/each}
        {/each}
    </nav>
{/snippet}

<div class={canvas ? 'flex h-full flex-col' : undefined}>
    <nav class="w-full max-w-none pb-3 lg:pb-0">
        <div use:teleport={'resource-star-slot-mobile'}>{@render star('mobile')}</div>

        <ProcessDialog title="Proxy Startup Logs" closeWithX bind:open={logsOpen} onclose={() => (activityUrl = null)}>
            {#snippet content()}
                <div class="flex h-full min-h-0 flex-col gap-3">
                    {#if layout.isCoolifyHost}
                        <div class="shrink-0 rounded-lg border border-warning/30 bg-warning/10 p-3 text-sm text-warning">
                            <span class="font-semibold">Note:</span> This is the localhost server where Coolify runs.
                            During proxy restart, the connection may be temporarily lost.
                            If logs stop updating, please refresh the browser after a few minutes.
                        </div>
                    {/if}
                    <div class="flex min-h-0 flex-1 flex-col">
                        <ActivityLog url={activityUrl} fullHeight onfinished={() => refreshStatus()} />
                    </div>
                </div>
            {/snippet}
        </ProcessDialog>

        {#if status.proxyConfigurationPending}
            <div use:teleport={'configuration-warning-hud-slot'}>{@render configurationWarning(false)}</div>
            <div use:teleport={'configuration-warning-hud-slot-mobile'}>{@render configurationWarning(true)}</div>
        {/if}

        <div use:teleport={'server-topbar-context'}>
            <div data-testid="server-topbar-context" class="flex min-w-0 items-center gap-1 text-[13px]">
                <span class="shrink-0 px-0.5 text-neutral-300 dark:text-fg-faint">/</span>
                <span class="relative flex min-w-0 shrink items-center gap-2 px-1" use:clickOutside={() => (switcherOpen = false)}>
                    <div class="flex h-8 max-w-56 min-w-0 items-center rounded-md transition-colors hover:bg-neutral-100 xl:max-w-72 dark:hover:bg-white/[0.05]">
                        <a href={layout.urls.show} use:visit title="Go to server" class="flex h-8 min-w-0 items-center pr-1 pl-2">
                            <span class="min-w-0 truncate font-semibold text-black dark:text-fg">{layout.name}</span>
                        </a>
                        <button type="button" class="flex h-8 shrink-0 items-center px-0.5" onclick={() => (switcherOpen = !switcherOpen)}
                            aria-expanded={switcherOpen} aria-label="Switch server">
                            <svg class="size-4 shrink-0 text-neutral-400 dark:text-fg-faint" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                                <path d="M8 9l4-4 4 4M8 15l4 4 4-4" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" />
                            </svg>
                        </button>
                    </div>
                    {#if switcherOpen}
                        <div transition:alpineFade={{ duration: 150 }} class="listbox-panel top-9! left-1! z-[90]! w-64! min-w-0!">
                            <div class="border-b border-neutral-200 p-1.5 dark:border-white/[0.08]">
                                <div class="relative">
                                    <Reicon name="search" class="pointer-events-none absolute top-1/2 left-2 size-3 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                                    <input type="search" bind:value={switcherSearch} placeholder="Filter servers…"
                                        class="input h-7! w-full rounded-md! border-neutral-200! bg-white! py-0! pr-2! pl-7! text-[11px]! text-black! placeholder:text-neutral-400! dark:border-white/[0.1]! dark:bg-coolgray-100! dark:text-white! dark:placeholder:text-fg-faint!" />
                                </div>
                            </div>
                            {#each filteredServers as option (option.uuid)}
                                <a href={option.href} use:visit onclick={() => (switcherOpen = false)} class="listbox-option gap-2.5!">
                                    <span class={['size-1.5 shrink-0 rounded-full', option.functional ? 'bg-success' : 'bg-error']}></span>
                                    <span class="min-w-0 flex-1 truncate">{option.name}</span>
                                    {#if option.uuid === layout.uuid}
                                        <Reicon name="check" class="size-3.5 shrink-0 text-black dark:text-fg" />
                                    {/if}
                                </a>
                            {/each}
                        </div>
                    {/if}
                </span>
                <ServerStatusSummary layout={live} canRefresh={layout.canManageProxy} refreshing={checking} onrefresh={checkProxyStatus} />
                {@render star('desktop')}
            </div>
        </div>

        <div>
            <!-- Below xl: the title and the resource actions share one row. -->
            <div class="mb-3 flex w-full min-w-0 items-start gap-3 xl:hidden">
                <div class="min-w-0 flex-1 lg:hidden">
                    <div class="flex min-w-0 flex-col gap-2">
                        <h1 data-testid="server-subtitle"
                            class="min-w-0 truncate text-[24px]! leading-7! font-semibold! tracking-tight! text-black dark:text-fg">
                            {layout.name}
                        </h1>
                        <div class="flex w-full min-w-0 items-center gap-2">
                            <ServerStatusSummary layout={live} canRefresh={layout.canManageProxy} refreshing={checking} onrefresh={checkProxyStatus} />
                            {#if layout.showProxyActions && status.traefikDashboardUrl}
                                <a target="_blank" href={status.traefikDashboardUrl} title="Open Traefik dashboard"
                                    class="inline-flex h-6 shrink-0 items-center gap-1.5 rounded-full border border-neutral-200 bg-neutral-100 px-2 text-xs font-medium leading-none text-neutral-700 dark:border-white/[0.12] dark:bg-white/[0.07] dark:text-white">
                                    <Reicon name="external-link" class="size-3" />
                                    Traefik
                                </a>
                            {/if}
                        </div>
                    </div>
                </div>

                <div class="ml-auto shrink-0">
                    {#if status.proxySet && layout.canManageProxy}
                        {#if layout.showProxyActions}
                            {@render proxyActions('server-mobile-actions', '')}
                        {/if}
                        <!-- Programmatic open only (proxy actions menu and the pending-changes warning). -->
                        <div class="hidden" aria-hidden="true">
                            <ModalConfirmation title="Confirm Proxy Restart?" buttonTitle="Restart Proxy" bind:open={restartConfirmOpen}
                                actions={['This proxy will be stopped and started again.', 'All resources hosted on Coolify will be unavailable during the restart.']}
                                confirmWithText={false} confirmWithPassword={false} step2ButtonText="Restart Proxy" onsubmit={restartProxy}>
                                {#snippet trigger()}
                                    <button id="server-mobile-restart-proxy-trigger" type="button">Restart Proxy</button>
                                {/snippet}
                            </ModalConfirmation>
                            <ModalConfirmation title="Confirm Proxy Stopping?" buttonTitle="Stop Proxy" bind:open={stopConfirmOpen}
                                actions={[
                                    'The Coolify proxy will be stopped.',
                                    'All resources hosted on Coolify will be unavailable.',
                                    ...(layout.forwardedHosts.length > 0
                                        ? [`The proxy forwards domains of resources that moved to a cluster: ${layout.forwardedHosts.join(', ')}. Clients with an old DNS answer get an error.`]
                                        : []),
                                ]}
                                confirmWithText={false} confirmWithPassword={false} step2ButtonText="Stop Proxy" onsubmit={stopProxy}>
                                {#snippet trigger()}
                                    <button id="server-mobile-stop-proxy-trigger" type="button">Stop Proxy</button>
                                {/snippet}
                            </ModalConfirmation>
                        </div>
                    {/if}
                </div>
            </div>

            {#if showDesktopActions}
                <!-- Teleport only with content: a filled slot renders as a floating panel. -->
                <div use:teleport={'resource-action-hud-slot'}>
                    <div class="hidden xl:flex xl:w-auto xl:items-center">
                        <div class="resource-heading-navbar application-heading-actions flex w-auto min-w-0 items-center justify-end gap-1 overflow-visible">
                            {#if status.traefikDashboardUrl}
                                <div class="resource-heading-menus shrink-0">
                                    <a class="app-tab shrink-0 gap-1" target="_blank" title="Open Traefik dashboard" href={status.traefikDashboardUrl}>
                                        <Reicon name="external-link" class="size-3.5 shrink-0 opacity-70" />
                                        Traefik Dashboard
                                    </a>
                                </div>
                            {/if}
                            {#if layout.canManageProxy}
                                {@render proxyActions('server-desktop-actions', 'resource-heading-actions shrink-0')}
                            {/if}
                        </div>
                    </div>
                </div>
            {/if}
        </div>
    </nav>

    {#snippet workspace()}
        <!-- Rendered twice like the Blade sidebar: in the page (CSS hides it; it keeps the command palette items),
             and teleported into the main sidebar. -->
        <aside class="application-settings-navigation in-main-nav min-w-0" data-settings-search-items={JSON.stringify(layout.searchItems)}>
            {@render menu('page')}
        </aside>
        <div use:teleport={'main-nav-context-0'} class="nav-context-menu">
            {@render menu('main-nav')}
        </div>
        {@render children()}
    {/snippet}
    {#if canvas}
        {@render workspace()}
    {:else}
        <div class="server-settings-workspace application-settings-workspace mt-4 grid w-full max-w-none min-w-0 gap-8 lg:mt-0 xl:grid-cols-[210px_minmax(0,1fr)] xl:gap-8">
            {@render workspace()}
        </div>
    {/if}
</div>
