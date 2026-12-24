<script lang="ts">
    // livewire/dashboard.blade.php (Livewire\Dashboard), the Overview tab: the dashboard tabs, invitations, the
    // "Needs attention" list (livewire/dashboard/needs-attention.blade.php), starred resources, deployments, traffic
    // analytics, and the first servers of the team.
    import { page, router } from '@inertiajs/svelte';
    import { onMount } from 'svelte';
    import { flip } from 'svelte/animate';
    import { cubicOut } from 'svelte/easing';
    import ActiveDeployments, { type DashboardDeployments } from '@/components/dashboard/ActiveDeployments.svelte';
    import ClusterMap from '@/components/dashboard/ClusterMap.svelte';
    import DashboardTabs, { type DashboardTab } from '@/components/dashboard/DashboardTabs.svelte';
    import TrafficAnalytics from '@/components/dashboard/TrafficAnalytics.svelte';
    import { listenTeamEvent } from '@/components/server/api';
    import type { ClusterMapData } from '../../../cluster-map.js';
    import { livePoll } from '@/lib/livePoll';
    import CanvasViewToggle from '@/components/projects/CanvasViewToggle.svelte';
    import ResourceLogo, { type ResourceLogoData } from '@/components/resource/ResourceLogo.svelte';
    import ServerMetricsChart, { type DashboardMetrics } from '@/components/servers/ServerMetricsChart.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SectionHeading from '@/components/ui/SectionHeading.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import SortHeader from '@/components/ui/table/SortHeader.svelte';

    type ViewMode = 'table' | 'grid';
    type ServerView = ViewMode | 'map';
    type Starred = { starId: number; name: string; context: string; href: string; isServer: boolean; logo: ResourceLogoData | null; icon: string };
    type AttentionItem = {
        key: string;
        badgeType: StatusBadgeType;
        badgeLabel: string;
        title: string;
        subtitle: string | null;
        url: string | null;
        actionLabel: string;
        icon: string | null;
        resource: { logo: ResourceLogoData | null; icon: string } | null;
    };
    type ServerItem = {
        uuid: string;
        name: string;
        description: string | null;
        href: string;
        status: string;
        statusType: 'success' | 'warning' | 'error';
        metricsUrl: string | null;
    };

    let {
        dashboardTabs,
        attention,
        invitations,
        starred,
        showsTeamSections,
        canCreate,
        canCreatePrivateKey,
        clusterMap,
        servers,
        serverOrders,
        serverViewMode,
        hasPrivateKeys,
        hasTrafficAnalytics,
        itemLimit,
        deployments,
        urls,
    }: {
        dashboardTabs: DashboardTab[];
        /** The most urgent items of all dashboard tabs (CheckProviders::urgent()). */
        attention: AttentionItem[];
        invitations: { uuid: string; teamName: string; role: string; url: string }[];
        starred: Starred[];
        showsTeamSections: boolean;
        canCreate: boolean;
        canCreatePrivateKey: boolean;
        /** The clusters and servers of the map view; null when the team has no cluster. */
        clusterMap: ClusterMapData | null;
        servers: ServerItem[];
        /** The UUIDs of the shown servers for each sort, sorted on the server. */
        serverOrders: Record<string, string[]>;
        serverViewMode: ViewMode;
        hasPrivateKeys: boolean;
        hasTrafficAnalytics: boolean;
        itemLimit: number;
        deployments: DashboardDeployments;
        urls: Record<'projects' | 'servers' | 'canvas' | 'createServer' | 'privateKeys' | 'analytics' | 'traffic' | 'unstar' | 'reorderStars' | 'saveServerView', string>;
    } = $props();

    // Same look as iconButton, sized to the 20px section title it sits next to.
    const titleIconButton = 'flex size-5 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg';
    const tableShell = 'overflow-x-auto rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]';
    const tableHead = 'border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint';
    const tableRow = 'min-h-14 items-center border-b border-neutral-200 px-4 py-2.5 text-[12px] transition-colors last:border-b-0 hover:bg-neutral-50 dark:border-white/[0.07] dark:hover:bg-white/[0.025]';

    function postJson(url: string, method: 'POST' | 'DELETE', body?: unknown): Promise<Response> {
        const token = document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '';
        return fetch(url, {
            method,
            headers: { 'Content-Type': 'application/json', Accept: 'application/json', 'X-CSRF-TOKEN': token, 'X-Requested-With': 'XMLHttpRequest' },
            body: body === undefined ? undefined : JSON.stringify(body),
            credentials: 'same-origin',
        });
    }

    // ---- Deployments: wire:poll.3000ms of Livewire\Dashboard\ActiveDeployments, now on DeploymentQueueChanged of the
    // team, or every 3 s without Reverb. Livewire skips polls in a hidden tab.
    onMount(() => {
        let running = false;
        const teamId = (page.props.auth as { team?: { id: number } | null } | undefined)?.team?.id;
        return livePoll({
            refresh: () => {
                if (document.hidden || running) {
                    return;
                }
                running = true;
                router.reload({ only: ['deployments'], onFinish: () => (running = false) });
            },
            interval: 3000,
            listen: (refresh) => [listenTeamEvent(teamId, 'DeploymentQueueChanged', refresh)],
        });
    });

    // ---- Starred: drag and drop with pointer events, so the same code works for mouse, touch, and pen.
    // svelte-ignore state_referenced_locally
    let starOrder = $state<number[]>(starred.map((star) => star.starId));
    $effect(() => {
        starOrder = starred.map((star) => star.starId);
    });
    const starsById = $derived(new Map(starred.map((star) => [star.starId, star])));
    const orderedStars = $derived(starOrder.map((id) => starsById.get(id)).filter((star): star is Starred => !!star));
    let draggedId = $state<number | null>(null);
    let starGrid = $state<HTMLDivElement>();
    const reducedMotion = typeof window !== 'undefined' && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    // FLIP: each card that moved slides from its old place to the new one (cubic-bezier(0.2, 0, 0, 1) in the Blade view).
    const flipOptions = { duration: reducedMotion ? 0 : 200, easing: cubicOut };
    const lifted = 'z-20 scale-[1.02] shadow-lg ring-2 ring-coollabs/40 dark:ring-brand-light/30 cursor-grabbing';

    function startDrag(event: PointerEvent, starId: number): void {
        event.preventDefault();
        draggedId = starId;
    }

    function moveDrag(event: PointerEvent): void {
        if (draggedId === null || !starGrid) {
            return;
        }
        const grid = starGrid;
        const target = document.elementsFromPoint(event.clientX, event.clientY)
            .map((element) => element.closest<HTMLElement>('[data-star-id]'))
            .find((card) => card && Number(card.dataset.starId) !== draggedId && grid.contains(card));
        // A card that still slides would move away under the pointer and swap back.
        if (!target || target.getAnimations().length) {
            return;
        }
        const rect = target.getBoundingClientRect();
        const after = (event.clientX - rect.left) / rect.width + (event.clientY - rect.top) / rect.height > 1;
        const targetId = Number(target.dataset.starId);
        const order = starOrder.filter((id) => id !== draggedId);
        order.splice(order.indexOf(targetId) + (after ? 1 : 0), 0, draggedId);
        if (order.join(',') !== starOrder.join(',')) {
            starOrder = order;
        }
    }

    function endDrag(): void {
        if (draggedId === null) {
            return;
        }
        draggedId = null;
        postJson(urls.reorderStars, 'POST', { starIds: starOrder }).catch(() => {});
    }

    async function unstar(starId: number): Promise<void> {
        try {
            await postJson(urls.unstar.replace('__star__', String(starId)), 'DELETE');
        } catch {
            return;
        }
        router.reload({ only: ['starred'] });
    }

    // ---- Servers: table or grid (RemembersCanvasView::saveListView), sorted on the server.
    function saveView(url: string, mode: ViewMode): void {
        postJson(url, 'POST', { view: mode }).catch(() => {});
    }

    // The browser remembers the map view; the server remembers table or grid.
    const mapStorageKey = 'coolify-dashboard-servers-view';
    // svelte-ignore state_referenced_locally
    const mapAvailable = clusterMap !== null;
    // svelte-ignore state_referenced_locally
    let serverView = $state<ServerView>(mapAvailable && localStorage.getItem(mapStorageKey) !== 'list' ? 'map' : serverViewMode);

    function setServerView(mode: ServerView): void {
        serverView = mode;
        if (mapAvailable) {
            localStorage.setItem(mapStorageKey, mode === 'map' ? 'map' : 'list');
        }
        if (mode !== 'map') {
            saveView(urls.saveServerView, mode);
        }
    }
    let serverSort = $state('name-asc');

    const serversByUuid = $derived(new Map(servers.map((server) => [server.uuid, server])));
    const dashboardServers = $derived((serverOrders[serverSort] ?? []).map((uuid) => serversByUuid.get(uuid)).filter((server): server is ServerItem => !!server));

    // A Usage column (latest CPU and memory) only when a listed server collects metrics.
    const showServerUsage = $derived(dashboardServers.some((server) => server.metricsUrl));
    const serverTableColumns = $derived(showServerUsage
        ? 'grid-cols-[minmax(0,1fr)_9.5rem] @xl:grid-cols-[minmax(0,1fr)_9rem_9.5rem] @2xl:grid-cols-[minmax(0,1fr)_minmax(0,1.5fr)_9rem_9.5rem]'
        : 'grid-cols-[minmax(0,1fr)_9.5rem] @2xl:grid-cols-[minmax(0,1fr)_minmax(0,1.5fr)_9.5rem]');
    // The latest values of the grid card's chart, so the table sends no requests of its own.
    let usage = $state<Record<string, { cpu: number | null; memory: number | null }>>({});
    function onMetrics(uuid: string, metrics: DashboardMetrics): void {
        const latest = (points: [number, number][] | null): number | null => (points?.length ? points[points.length - 1][1] : null);
        usage[uuid] = { cpu: latest(metrics.cpu), memory: latest(metrics.memory) };
    }
    const usageMetrics: ['cpu' | 'memory', string, string][] = [
        ['cpu', 'CPU', 'bg-[rgb(30,144,255)]'],
        ['memory', 'Mem', 'bg-[rgb(168,85,247)]'],
    ];
</script>

<svelte:window onpointermove={moveDrag} onpointerup={endDrag} onpointercancel={endDrag} />

<div class="application-settings-form w-full">
    <div class="flex min-w-0 flex-col gap-8">
        <DashboardTabs tabs={dashboardTabs} active="overview" />

        {#if invitations.length > 0}
            <div class="flex min-w-0 flex-col gap-2">
                {#each invitations as invitation (invitation.uuid)}
                    <Callout type="info" title="Pending team invitation">
                        <div class="flex min-w-0 flex-wrap items-center justify-between gap-2">
                            <span class="min-w-0">Team <span class="font-semibold">{invitation.teamName}</span>
                                invited you as {invitation.role}.</span>
                            <AppLink href={invitation.url} class="button shrink-0">
                                Review invitation
                            </AppLink>
                        </div>
                    </Callout>
                {/each}
            </div>
        {/if}

        {#if attention.length > 0}
            <section class="mb-0! min-w-0">
                <SectionHeading title="Needs attention" subtitle="The most urgent items of all dashboard tabs" />
                <div class="overflow-x-auto rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
                    {#each attention as item (item.key)}
                        <div
                            class="relative grid min-h-14 grid-cols-[auto_minmax(0,1fr)] items-center gap-x-3 gap-y-1 sm:grid-cols-[auto_minmax(0,1fr)_8rem] border-t border-neutral-200 px-4 py-2.5 text-[12px] transition-colors first:border-t-0 has-[a]:hover:bg-neutral-50 dark:border-white/[0.07] dark:has-[a]:hover:bg-white/[0.025]">
                            <span class="flex size-5 items-center justify-center overflow-hidden rounded text-neutral-500 dark:text-fg-dim">
                                {#if item.resource}
                                    <ResourceLogo logo={item.resource.logo} icon={item.resource.icon} iconClass="size-3.5" />
                                {:else if item.icon}
                                    <Reicon name={item.icon} class="size-3.5" />
                                {/if}
                            </span>
                            <div class="min-w-0 wrap-anywhere">
                                <span class="block sm:truncate font-medium text-neutral-950 dark:text-fg" title={item.title}>{item.title}</span>
                                {#if item.subtitle}
                                    <span class="block sm:truncate text-[11px] text-neutral-500 dark:text-fg-faint">{item.subtitle}</span>
                                {/if}
                            </div>
                            <span class="min-w-0 max-sm:col-start-2">
                                <StatusBadge type={item.badgeType} label={item.badgeLabel} />
                            </span>
                            {#if item.url}
                                <AppLink href={item.url}
                                    class="absolute inset-0 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-coollabs"
                                    aria-label={[item.actionLabel, item.title, item.subtitle].filter(Boolean).join(' — ')} />
                            {/if}
                        </div>
                    {/each}
                </div>
            </section>
        {/if}

        <!-- First on every screen size, so starred resources are one tap away on phones too. -->
        {#if orderedStars.length > 0}
            <section class="@container mb-0! min-w-0">
                <SectionHeading title="Starred" />
                <!-- The handle has touch-none, so a drag on a phone does not scroll the page. -->
                <div bind:this={starGrid} class="grid min-w-0 grid-cols-1 gap-3 @lg:grid-cols-2 @5xl:grid-cols-3 @7xl:grid-cols-4">
                    {#each orderedStars as star (star.starId)}
                        <article data-star-id={star.starId} animate:flip={flipOptions}
                            class={['group relative flex min-h-16 min-w-0 select-none items-center gap-3 rounded-xl [-webkit-touch-callout:none] border border-neutral-200 bg-white p-3 shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:shadow-md dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]', draggedId === star.starId && lifted]}>
                            <AppLink href={star.href} class="absolute inset-0 rounded-xl"
                                aria-label={`Open ${star.name}`}></AppLink>
                            <button type="button" title="Drag to change the order" aria-label={`Move ${star.name}`}
                                onpointerdown={(event) => startDrag(event, star.starId)}
                                class="relative z-10 -mx-1.5 flex h-8 w-5 shrink-0 cursor-grab touch-none items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black active:cursor-grabbing dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg">
                                <Reicon name="grip-vertical" />
                            </button>
                            <div
                                class="resource-glyph flex size-8 shrink-0 items-center justify-center overflow-hidden rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500">
                                {#if star.isServer}
                                    <Reicon name="servers" />
                                {:else}
                                    <ResourceLogo logo={star.logo} icon={star.icon} />
                                {/if}
                            </div>
                            <div class="min-w-0 flex-1">
                                <h3 class="truncate text-[13px]! leading-4! font-semibold! text-black dark:text-fg">
                                    {star.name}
                                </h3>
                                <p class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint">
                                    {star.context}
                                </p>
                            </div>
                            <button type="button" onclick={() => unstar(star.starId)}
                                title="Remove from the dashboard" aria-label={`Unstar ${star.name}`}
                                class="relative z-10 flex size-6.5 shrink-0 items-center justify-center rounded-md text-warning transition-colors hover:bg-neutral-100 dark:hover:bg-white/[0.06]">
                                <Reicon name="star-filled" />
                            </button>
                        </article>
                    {/each}
                </div>
            </section>
        {/if}

        <!-- Wide screens: servers fill the left, activity is a fixed-width column on the right.
             It stays one column while the activity side has no section (no deployments, no traffic). -->
        <div class="grid min-w-0 gap-8 xl:items-start xl:has-[.dashboard-activity_section]:grid-cols-[minmax(0,1fr)_22rem] 2xl:has-[.dashboard-activity_section]:grid-cols-[minmax(0,1fr)_26rem]">
            <div class="dashboard-activity hidden min-w-0 has-[section]:flex flex-col gap-8 xl:order-last">
                <ActiveDeployments {deployments} />

                {#if hasTrafficAnalytics}
                    <TrafficAnalytics url={urls.traffic} analyticsUrl={urls.analytics} />
                {/if}
            </div>

            <div class="flex min-w-0 flex-col gap-8">
                {#if showsTeamSections}
                    <section class="@container mb-0! min-w-0">
                        <!-- The dashboard canvas link lives here, so it never adds a row above the page. -->
                        <SectionHeading title="Servers" href={servers.length > itemLimit ? urls.servers : null}
                            actions={serverActions}>
                            {#snippet titleAction()}
                                {#if canCreate}
                                    <AppLink href={urls.createServer} class={titleIconButton}
                                        title="New server" aria-label="New server">
                                        <Reicon name="plus" class="size-3" />
                                    </AppLink>
                                {/if}
                            {/snippet}
                        </SectionHeading>

                        {#if mapAvailable && clusterMap}
                            <div style:display={serverView === 'map' ? null : 'none'}>
                                <ClusterMap data={clusterMap} {canCreate} createServerUrl={urls.createServer} />
                            </div>
                        {/if}

                        {#if dashboardServers.length === 0}
                            <div style:display={serverView === 'map' ? 'none' : null}>
                            {#if !hasPrivateKeys}
                                <Empty title="A private key is required"
                                    description="Add an SSH private key before connecting your first server."
                                    iconName="keys" size="sm">
                                    {#if canCreatePrivateKey}
                                        <AppLink href={urls.privateKeys} class="button button-highlighted">
                                            <Reicon name="plus" class="size-3.5" />
                                            Add private key
                                        </AppLink>
                                    {/if}
                                </Empty>
                            {:else}
                                <Empty title="No servers yet" description="Connect infrastructure for your deployments."
                                    iconName="servers" size="sm">
                                    {#if canCreate}
                                        <AppLink href={urls.createServer} class="button button-highlighted">
                                            <Reicon name="plus" class="size-3.5" />
                                            New server
                                        </AppLink>
                                    {/if}
                                </Empty>
                            {/if}
                            </div>
                        {:else}
                            <div style:display={serverView === 'grid' ? null : 'none'}
                                class="grid min-w-0 grid-cols-1 gap-3 @lg:grid-cols-2 @4xl:grid-cols-4">
                                {#each dashboardServers as server (server.uuid)}
                                    <AppLink href={server.href} aria-label={`Open ${server.name}`}
                                        class="group relative flex min-h-28 min-w-0 flex-col rounded-xl border border-neutral-200 bg-white p-3 shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:shadow-md dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]">
                                        {#if server.metricsUrl}
                                            <ServerMetricsChart uuid={server.uuid} url={server.metricsUrl}
                                                onData={(metrics) => onMetrics(server.uuid, metrics)} />
                                        {/if}

                                        <div class="relative z-10 flex min-w-0 items-start gap-3">
                                            <div
                                                class="resource-glyph flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500">
                                                <Reicon name="servers" />
                                            </div>
                                            <div class="min-w-0 flex-1 self-center">
                                                <h3 class="truncate text-[13px]! leading-4! font-semibold! text-black dark:text-fg">
                                                    {server.name}
                                                </h3>
                                                {#if server.description?.trim()}
                                                    <p class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint">
                                                        {server.description}
                                                    </p>
                                                {/if}
                                            </div>
                                            {#if server.statusType !== 'success'}
                                                <span data-tooltip={server.status} aria-label={`Server status: ${server.status}`}
                                                    class={['flex size-6 shrink-0 items-center justify-center rounded-md',
                                                        server.statusType === 'warning' && 'text-orange-500 dark:text-warning',
                                                        server.statusType === 'error' && 'text-red-500 dark:text-red-400']}>
                                                    <Reicon name="alert-triangle" />
                                                </span>
                                            {/if}
                                        </div>
                                    </AppLink>
                                {/each}
                            </div>
                            <div style:display={serverView === 'table' ? null : 'none'} class="{tableShell} transition-opacity">
                                <div class="grid {serverTableColumns} gap-4 @2xl:min-w-[480px] {tableHead}">
                                    <SortHeader label="Server" asc="name-asc" desc="name-desc" bind:sortBy={serverSort} />
                                    <div class="hidden @2xl:block">
                                        <SortHeader label="Description" asc="description-asc" desc="description-desc" bind:sortBy={serverSort} />
                                    </div>
                                    {#if showServerUsage}
                                        <div class="hidden @xl:block">Usage</div>
                                    {/if}
                                    <SortHeader label="Status" asc="status-asc" desc="status-desc" bind:sortBy={serverSort} />
                                </div>
                                {#each dashboardServers as server (server.uuid)}
                                    <AppLink href={server.href}
                                        class="grid {serverTableColumns} gap-x-4 gap-y-2 @2xl:min-w-[480px] hover:no-underline {tableRow}">
                                        <div class="flex min-w-0 items-center gap-3">
                                            <div
                                                class="resource-glyph flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500">
                                                <Reicon name="servers" />
                                            </div>
                                            <p class="truncate text-[13px] font-semibold text-black dark:text-fg">
                                                {server.name}
                                            </p>
                                        </div>
                                        <p class="hidden truncate text-neutral-500 @2xl:block dark:text-fg-dim">
                                            {server.description?.trim() ? server.description : '-'}
                                        </p>
                                        {#if showServerUsage}
                                            <!-- Below @xl the usage takes a second line of the row, under the name and status. -->
                                            <div class={['order-last col-span-full @xl:order-none @xl:col-span-1', !server.metricsUrl && 'hidden @xl:block']}>
                                                {#if server.metricsUrl}
                                                    <div class="grid grid-cols-2 gap-x-4 gap-y-1 text-[11px] text-neutral-500 tabular-nums @xl:grid-cols-1 dark:text-fg-dim">
                                                        {#each usageMetrics as [metric, metricLabel, metricColor] (metric)}
                                                            {@const value = usage[server.uuid]?.[metric] ?? null}
                                                            <div class="flex items-center gap-2">
                                                                <span class="w-7 shrink-0">{metricLabel}</span>
                                                                <span class="h-1 min-w-0 flex-1 overflow-hidden rounded-full bg-neutral-200 dark:bg-white/[0.08]">
                                                                    <span class="block h-full rounded-full {metricColor} transition-[width] duration-500"
                                                                        style:width="{Math.min(100, value ?? 0)}%"></span>
                                                                </span>
                                                                <span class="w-8 shrink-0 text-right">{value === null ? '-' : `${Math.round(value)}%`}</span>
                                                            </div>
                                                        {/each}
                                                    </div>
                                                {:else}
                                                    <span class="text-neutral-500 dark:text-fg-dim">-</span>
                                                {/if}
                                            </div>
                                        {/if}
                                        <div class="flex items-center gap-2 text-[11px] font-medium text-neutral-600 dark:text-fg-dim">
                                            <span class={['size-2 shrink-0 rounded-full',
                                                server.statusType === 'success' && 'bg-green-500 dark:bg-green-400',
                                                server.statusType === 'warning' && 'bg-orange-500 dark:bg-warning',
                                                server.statusType === 'error' && 'bg-red-500 dark:bg-red-400']}></span>
                                            {server.status}
                                        </div>
                                    </AppLink>
                                {/each}
                            </div>
                        {/if}
                    </section>
                {:else if orderedStars.length === 0}
                    <!-- Members limited to some projects have no servers section; their resources live under Projects. -->
                    <Empty title="Nothing starred yet" description="Open a project and star the resources you use most."
                        iconName="projects" size="sm">
                        <AppLink href={urls.projects} class="button">Open projects</AppLink>
                    </Empty>
                {/if}
            </div>
        </div>
    </div>
</div>

{#snippet serverActions()}
    <CanvasViewToggle viewMode={serverView} canvasUrl={urls.canvas} showViews={mapAvailable || dashboardServers.length > 0} showMap={mapAvailable} onchange={setServerView} />
{/snippet}
