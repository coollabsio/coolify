<script lang="ts">
    // livewire/dashboard/cluster-map.blade.php (Livewire\Dashboard\ClusterMap): the read-only infrastructure map.
    // resources/js/cluster-map.js holds the state and the geometry for both UIs; this component gives it what Alpine
    // gives it on the Livewire page. Below `sm` the map is a stacked list without pan, zoom, or traffic lines.
    import { router } from '@inertiajs/svelte';
    import { onMount, tick, untrack } from 'svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { clusterMap, type ClusterMap, type ClusterMapData, type ClusterMapHost } from '../../../cluster-map.js';

    let { data, canCreate, createServerUrl }: {
        /** App\Actions\Dashboard\LoadClusterMap. */
        data: ClusterMapData;
        canCreate: boolean;
        createServerUrl: string;
    } = $props();

    const refs = $state<ClusterMapHost['$refs']>({});
    const map: ClusterMap = $state(untrack(() => Object.assign(clusterMap(), {
        $refs: refs,
        $wire: { map: $state.snapshot(data) as ClusterMapData },
        $nextTick: (callback: () => void) => void tick().then(callback),
        $watch: (expression: string, callback: (value: never) => void) => {
            let first = true;
            $effect(() => {
                const value = expression.split('.').reduce<unknown>((target, key) => (target as Record<string, unknown>)[key], map);
                if (first) {
                    first = false;
                    return;
                }
                untrack(() => callback(value as never));
            });
        },
    } satisfies ClusterMapHost)));
    const wire = $derived((map as ClusterMap & ClusterMapHost).$wire);
    $effect(() => {
        const next = $state.snapshot(data) as ClusterMapData;
        untrack(() => {
            if (JSON.stringify(next) !== JSON.stringify(wire.map)) {
                wire.map = next;
            }
        });
    });

    let root = $state<HTMLElement>();
    onMount(() => {
        map.init();

        // wire:poll.15s.visible: only while the map is in the viewport of a visible tab.
        const timer = setInterval(() => {
            const rect = root?.getBoundingClientRect();
            const inViewport = !!rect && rect.width > 0 && rect.bottom > 0 && rect.top < window.innerHeight;
            if (inViewport && document.visibilityState === 'visible') {
                router.reload({ only: ['clusterMap'] });
            }
        }, 15000);

        return () => {
            clearInterval(timer);
            map.destroy();
        };
    });

    // x-teleport="body": the scroll area of the map cannot clip the details.
    function teleportToBody(node: HTMLElement): { destroy(): void } {
        document.body.appendChild(node);

        return { destroy: () => node.remove() };
    }

    const isEmpty = $derived(map.data.clusters.length === 0 && map.data.dockerServers.length === 0);
    const hidden = (shown: unknown): string | null => (shown ? null : 'none');
    const popoverStyle = $derived(Object.entries(map.popoverStyle()).map(([name, value]) => `${name}:${value}`).join(';'));

    const dots: Record<string, string> = { success: 'bg-emerald-500', warning: 'bg-warning', error: 'bg-red-500' };
    const dot = (type: string): string => `size-1.5 shrink-0 rounded-full ${dots[type] ?? 'bg-neutral-400 dark:bg-neutral-500'}`;
    const iconTile = 'flex size-7 shrink-0 items-center justify-center rounded-md border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.1] dark:bg-white/[0.04] dark:text-fg-dim';
    const pill = 'inline-flex h-5 max-w-full items-center gap-1 whitespace-nowrap rounded-full border border-neutral-200 bg-neutral-100 px-1.5 text-[11px] font-medium leading-none text-neutral-700 dark:border-white/[0.12] dark:bg-white/[0.07] dark:text-white';
    const noRect = { x: 0, y: 0, width: 0, height: 0 };
</script>

<svelte:window onkeydown={(event) => { if (event.key === 'Escape') { map.pinnedEdgeId = null; } }}
    onscroll={() => map.refreshPopover()} onresize={() => map.refreshPopover()} />

<div bind:this={root} data-testid="dashboard-cluster-map" class="min-w-0">
    <div class="min-w-0">
        {#if isEmpty}
            <div>
                <Empty title="No servers yet" description="Connect infrastructure for your deployments." iconName="servers" size="sm">
                    {#if canCreate}
                        <AppLink href={createServerUrl} class="button button-highlighted">
                            <Reicon name="plus" class="size-3.5" />
                            New server
                        </AppLink>
                    {/if}
                </Empty>
            </div>
        {/if}

        <!-- Canvas: pan, zoom, and the optional traffic layer. -->
        <div style:display={hidden(!isEmpty)}
            class="hidden overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm sm:block dark:border-white/[0.08] dark:bg-white/[0.05]">
            <div class="flex flex-wrap items-center justify-between gap-2 border-b border-neutral-200 px-3 py-2 dark:border-white/[0.08]">
                <div class="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-1 text-[11px] text-neutral-500 dark:text-fg-faint">
                    {#if !map.showTraffic}
                        <span>Drag to pan. Hold Ctrl and scroll to zoom.</span>
                    {:else}
                        <span class="inline-flex items-center gap-1.5">
                            <svg class="h-2 w-6" aria-hidden="true">
                                <line x1="0" y1="4" x2="24" y2="4" stroke-width="2" stroke-dasharray="5 3" class="stroke-coollabs dark:stroke-warning" />
                            </svg>
                            Firewall rule
                        </span>
                        <span class="inline-flex items-center gap-1.5">
                            <svg class="h-2 w-6" aria-hidden="true">
                                <line x1="0" y1="4" x2="24" y2="4" stroke-width="2" class="stroke-neutral-500 dark:stroke-neutral-400" />
                            </svg>
                            Public domain
                        </span>
                        {#if map.edges.length === 0}
                            <span>No firewall rules or public domains yet.</span>
                        {/if}
                    {/if}
                </div>
                <div class="flex items-center gap-1">
                    <button type="button" onclick={() => map.toggleTraffic()} aria-pressed={map.showTraffic}
                        title="Show firewall rules and public domains"
                        class={['inline-flex h-8 items-center gap-1.5 rounded-md px-2.5 text-[12px] font-medium ring-1 transition-colors focus-visible:outline-none focus-visible:ring-accent',
                            map.showTraffic
                                ? 'bg-coollabs/10 text-coollabs ring-coollabs/25 dark:bg-warning/15 dark:text-warning dark:ring-warning/25'
                                : 'text-neutral-600 ring-neutral-200 hover:bg-neutral-100 hover:text-black dark:text-fg-dim dark:ring-white/[0.08] dark:hover:bg-white/[0.06] dark:hover:text-fg']}>
                        Traffic
                    </button>
                    <span class="mx-1 h-5 w-px bg-neutral-200 dark:bg-white/[0.08]" aria-hidden="true"></span>
                    <button type="button" class="icon-button" aria-label="Zoom out" title="Zoom out" onclick={() => map.zoomBy(-0.1)}>
                        <span class="text-[15px] leading-none" aria-hidden="true">-</span>
                    </button>
                    <span class="min-w-10 text-center text-[11px] text-neutral-500 tabular-nums dark:text-fg-faint">{Math.round(map.zoom * 100)}%</span>
                    <button type="button" class="icon-button" aria-label="Zoom in" title="Zoom in" onclick={() => map.zoomBy(0.1)}>
                        <Reicon name="plus" class="size-3.5" />
                    </button>
                    <button type="button" class="button" onclick={() => map.fit()}>Fit</button>
                </div>
            </div>

            <!-- svelte-ignore a11y_no_static_element_interactions -->
            <div bind:this={refs.viewport}
                class={['relative cursor-grab touch-none overflow-auto overscroll-contain bg-neutral-50 bg-local bg-size-[20px_20px] bg-[radial-gradient(circle,var(--color-neutral-300)_1px,transparent_1px)] dark:bg-black/20 dark:bg-[radial-gradient(circle,rgb(255_255_255/0.1)_1px,transparent_1px)]',
                    map.panning?.moved && 'cursor-grabbing select-none']}
                style:height="{map.viewportHeight}px"
                onscroll={() => map.updateViewportScroll()}
                onwheel={(event) => map.onWheel(event)}
                onpointerdown={(event) => map.startPan(event)}
                onpointermove={(event) => map.movePan(event)}
                onpointerup={() => map.finishPan()}
                onpointercancel={() => map.finishPan()}>
                <div class="relative" style="width:{map.layout.size.width * map.zoom}px;height:{map.layout.size.height * map.zoom}px">
                    <div class="absolute top-0 left-0 origin-top-left"
                        style="width:{map.layout.size.width}px;height:{map.layout.size.height}px;transform:scale({map.zoom})">

                        <!-- Cluster frames with their server cards and application rows. -->
                        {#each map.data.clusters as cluster (cluster.uuid)}
                            {@const frame = map.frame(`cluster:${cluster.uuid}`)}
                            <section data-map-cluster
                                class="absolute rounded-2xl border border-neutral-200 bg-[color-mix(in_oklab,var(--color-neutral-50),white_50%)] dark:bg-[color-mix(in_oklab,var(--color-app),var(--color-panel)_35%)] dark:border-white/[0.07]"
                                style={map.frameStyle(frame)}>
                                <div class="flex h-[52px] min-w-0 items-center justify-between gap-2 px-4">
                                    <div class="flex min-w-0 items-center gap-2.5">
                                        <span class={iconTile}><Reicon name="cluster" class="size-3.5" /></span>
                                        <AppLink href={cluster.href} title={cluster.name}
                                            class="min-w-0 truncate text-[13px] font-semibold text-black hover:underline dark:text-fg">{cluster.name}</AppLink>
                                        {#if cluster.statusType !== 'success'}
                                            <span class="{pill} shrink-0" title="Network: {cluster.status}">
                                                <span class={dot(cluster.statusType)}></span>
                                                <span>{cluster.status}</span>
                                            </span>
                                        {/if}
                                    </div>
                                    {#if map.showTraffic}
                                        <AppLink href={cluster.firewallHref}
                                            class="shrink-0 text-[11px] font-medium text-neutral-500 hover:text-black hover:underline dark:text-fg-faint dark:hover:text-fg">
                                            Edit rules
                                        </AppLink>
                                    {/if}
                                </div>
                                {#if cluster.servers.length === 0}
                                    <p class="px-4 text-[12px] text-neutral-500 dark:text-fg-dim">No servers in this cluster yet.</p>
                                {/if}

                                {#if map.layout.internet[cluster.uuid]}
                                    <div class="absolute flex items-center justify-center gap-1.5 rounded-xl border border-neutral-300 bg-white text-[12px] font-medium text-neutral-700 shadow-sm dark:border-white/[0.14] dark:bg-raised dark:text-fg"
                                        style={map.relativeStyle(map.layout.internet[cluster.uuid], frame)}>
                                        <Reicon name="globe" class="size-3.5" />
                                        Internet
                                    </div>
                                {/if}

                                {#each cluster.servers as server (server.uuid)}
                                    {@const serverHighlighted = map.isServerHighlighted(cluster.uuid, server.uuid)}
                                    <article data-map-server data-map-highlighted={serverHighlighted || null}
                                        class={['absolute rounded-xl border bg-white shadow-sm transition-[border-color,box-shadow] dark:bg-raised',
                                            serverHighlighted
                                                ? 'border-coollabs ring-2 ring-coollabs/20 dark:border-warning dark:ring-warning/20'
                                                : 'border-neutral-200 dark:border-white/[0.1]']}
                                        style={map.relativeStyle(map.serverRect(cluster.uuid, server.uuid), frame)}>
                                        <div class="flex h-[60px] min-w-0 flex-col justify-center gap-1.5 px-2.5">
                                            <div class="flex min-w-0 items-center gap-2">
                                                <Reicon name="servers" class="size-3.5 shrink-0 text-neutral-400 dark:text-fg-faint" />
                                                <AppLink href={server.href} title={server.name}
                                                    class="min-w-0 truncate text-[13px] font-semibold text-black hover:underline dark:text-fg">{server.name}</AppLink>
                                            </div>
                                            <div class="flex min-w-0 items-center gap-1.5">
                                                <span class="{pill} min-w-0" title="Status: {server.status}">
                                                    <span class={dot(server.statusType)}></span>
                                                    <span class="truncate">{server.status}</span>
                                                </span>
                                                {#if server.ingress !== 'Off'}
                                                    <span class="{pill} shrink-0" title="Ingress: {server.ingress}">
                                                        <span class={dot(server.ingressType)}></span>
                                                        <span>{server.ingress === 'Active' ? 'Ingress' : `Ingress ${server.ingress.toLowerCase()}`}</span>
                                                    </span>
                                                {/if}
                                            </div>
                                        </div>
                                        {#if server.apps.length === 0}
                                            <p class="absolute flex items-center text-[11px] text-neutral-500 dark:text-fg-faint"
                                                style="left:{map.map.serverPadding + 4}px;top:{map.map.serverHeaderHeight}px;height:{map.map.appHeight}px">
                                                No applications
                                            </p>
                                        {/if}
                                        {#each server.apps as app, index (app.uuid)}
                                            {@const appHighlighted = map.isAppHighlighted(cluster.uuid, app.uuid)}
                                            <AppLink href={app.href ?? ''} data-map-app data-map-highlighted={appHighlighted || null}
                                                class={['absolute flex min-w-0 items-center gap-2 rounded-md px-2 text-[12px] text-neutral-700 transition-colors hover:bg-neutral-100 hover:text-black hover:no-underline dark:text-fg-dim dark:hover:bg-white/[0.06] dark:hover:text-fg',
                                                    appHighlighted
                                                        ? 'bg-coollabs/10 text-black ring-1 ring-coollabs/40 dark:bg-warning/10 dark:text-fg dark:ring-warning/40'
                                                        : 'bg-neutral-50 dark:bg-white/[0.04]']}
                                                style="left:{map.map.serverPadding}px;top:{map.map.serverHeaderHeight + index * (map.map.appHeight + map.map.appGap)}px;width:{map.map.serverWidth - map.map.serverPadding * 2}px;height:{map.map.appHeight}px"
                                                title="{app.name}: {app.status}">
                                                <span class={dot(app.statusType)}></span>
                                                <span class="min-w-0 flex-1 truncate">{app.name}</span>
                                                {#if app.statusType !== 'success'}
                                                    <span class="shrink-0 text-[10px] text-neutral-500 dark:text-fg-faint">{app.status}</span>
                                                {/if}
                                            </AppLink>
                                        {/each}
                                    </article>
                                {/each}
                            </section>
                        {/each}

                        <!-- Docker servers, compact. -->
                        {#if map.data.dockerServers.length > 0}
                            {@const dockerFrame = map.frame('docker')}
                            <section data-map-docker
                                class="absolute rounded-2xl border border-dashed border-neutral-300 bg-[color-mix(in_oklab,var(--color-neutral-50),white_50%)] dark:bg-[color-mix(in_oklab,var(--color-app),var(--color-panel)_35%)] dark:border-white/[0.12]"
                                style={map.frameStyle(dockerFrame)}>
                                <div class="flex h-[52px] min-w-0 items-center justify-between gap-2 px-4">
                                    <div class="flex min-w-0 items-center gap-2.5">
                                        <span class={iconTile}><Reicon name="servers" class="size-3.5" /></span>
                                        <span class="truncate text-[13px] font-semibold text-black dark:text-fg">Docker servers</span>
                                    </div>
                                    {#if map.data.dockerServersTotal > map.data.dockerServers.length}
                                        <AppLink href={map.data.serversHref}
                                            class="shrink-0 text-[11px] font-medium text-neutral-500 hover:text-black hover:underline dark:text-fg-faint dark:hover:text-fg">+{map.data.dockerServersTotal - map.data.dockerServers.length} more</AppLink>
                                    {/if}
                                </div>
                                {#each map.data.dockerServers as server (server.uuid)}
                                    <AppLink href={server.href} data-map-docker-server
                                        class="absolute flex min-w-0 items-center gap-2 rounded-lg border border-neutral-200 bg-white px-2.5 shadow-sm transition-colors hover:border-neutral-300 hover:no-underline dark:border-white/[0.1] dark:bg-raised dark:hover:border-white/[0.18]"
                                        style={map.relativeStyle(map.layout.dockerServers[server.uuid] ?? noRect, dockerFrame)}
                                        title="{server.name}: {server.status}">
                                        <span class={dot(server.statusType)}></span>
                                        <span class="min-w-0 flex-1 truncate text-[12px] font-medium text-black dark:text-fg">{server.name}</span>
                                        {#if server.statusType !== 'success'}
                                            <span class="shrink-0 text-[10px] text-neutral-500 dark:text-fg-faint">{server.status}</span>
                                        {/if}
                                    </AppLink>
                                {/each}
                            </section>
                        {/if}

                        <!-- Traffic layer: read-only lines above the cards. -->
                        <svg class="pointer-events-none absolute inset-0 size-full overflow-visible" aria-hidden="true">
                            <defs>
                                <marker id="cluster-map-arrow-firewall" markerUnits="userSpaceOnUse" markerWidth="12" markerHeight="12" refX="11" refY="6" orient="auto-start-reverse">
                                    <path d="M0,1 L12,6 L0,11 L3,6 z" class="fill-coollabs dark:fill-warning" />
                                </marker>
                                <marker id="cluster-map-arrow-ingress" markerUnits="userSpaceOnUse" markerWidth="12" markerHeight="12" refX="11" refY="6" orient="auto-start-reverse">
                                    <path d="M0,1 L12,6 L0,11 L3,6 z" class="fill-neutral-500 dark:fill-neutral-400" />
                                </marker>
                            </defs>
                        </svg>
                        {#each map.edges as edge (edge.id)}
                            <svg class="pointer-events-none absolute inset-0 size-full overflow-visible">
                                <g>
                                    <path data-map-edge fill="none" stroke="transparent" stroke-width="14"
                                        class="pointer-events-auto cursor-pointer outline-none"
                                        tabindex="0" role="button"
                                        aria-label="{edge.directions[0].from} to {edge.directions[0].to}"
                                        d={edge.path}
                                        onmouseenter={() => (map.hoveredEdgeId = edge.id)}
                                        onmouseleave={() => (map.hoveredEdgeId = null)}
                                        onfocus={() => (map.hoveredEdgeId = edge.id)}
                                        onblur={() => (map.hoveredEdgeId = null)}
                                        onclick={(event) => { event.stopPropagation(); map.pinEdge(edge.id); }}
                                        onkeydown={(event) => { if (event.key === 'Enter') { event.preventDefault(); map.pinEdge(edge.id); } }} />
                                    <path fill="none" stroke-linecap="round"
                                        d={edge.path}
                                        stroke-width={map.isEdgeActive(edge) ? 3 : 2}
                                        stroke-dasharray={edge.kind === 'firewall' ? '8 6' : null}
                                        class={edge.kind === 'firewall' ? 'stroke-coollabs dark:stroke-warning' : 'stroke-neutral-500 dark:stroke-neutral-400'}
                                        opacity={map.activeEdge && !map.isEdgeActive(edge) ? 0.35 : 0.9}
                                        marker-start={edge.bidirectional ? `url(#cluster-map-arrow-${edge.kind})` : null}
                                        marker-end="url(#cluster-map-arrow-{edge.kind})" />
                                </g>
                            </svg>
                        {/each}
                        <!-- Domain labels: the middle layer of each public line, same width so lines start level. -->
                        {#each map.edges as edge (edge.id)}
                            {#if edge.label}
                                <!-- svelte-ignore a11y_click_events_have_key_events -->
                                <span data-map-edge data-map-highlighted={map.isEdgeActive(edge) || null}
                                    class={['absolute flex cursor-pointer items-center gap-1.5 rounded-md border bg-white px-2 text-[11px] font-medium shadow-sm transition-[opacity,border-color] dark:bg-neutral-900',
                                        map.isEdgeActive(edge)
                                            ? 'border-neutral-400 text-black dark:border-white/[0.3] dark:text-fg'
                                            : (map.activeEdge ? 'opacity-40 ' : '') + 'border-neutral-200 text-neutral-700 dark:border-white/[0.12] dark:text-fg-dim']}
                                    style={map.frameStyle(edge.label)}
                                    title={edge.domains.join(', ')}
                                    onmouseenter={() => (map.hoveredEdgeId = edge.id)}
                                    onmouseleave={() => (map.hoveredEdgeId = null)}
                                    onclick={(event) => { event.stopPropagation(); map.pinEdge(edge.id); }}>
                                    <Reicon name="globe" class="size-3 shrink-0 text-neutral-400 dark:text-fg-faint" />
                                    <span class="min-w-0 truncate">{edge.label.text}</span>
                                </span>
                            {/if}
                        {/each}
                    </div>
                </div>
            </div>
        </div>

        <!-- Small screens: the same map as a stacked list. -->
        <div style:display={hidden(!isEmpty)} class="flex flex-col gap-3 sm:hidden">
            {#each map.data.clusters as cluster (cluster.uuid)}
                <section class="overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
                    <div class="flex min-w-0 items-center gap-2.5 border-b border-neutral-200 px-3 py-2.5 dark:border-white/[0.08]">
                        <span class={iconTile}><Reicon name="cluster" class="size-3.5" /></span>
                        <AppLink href={cluster.href} class="min-w-0 flex-1 truncate text-[13px] font-semibold text-black dark:text-fg">{cluster.name}</AppLink>
                        <span class="{pill} shrink-0">
                            <span class={dot(cluster.statusType)}></span>
                            <span>{cluster.status}</span>
                        </span>
                    </div>
                    {#if cluster.servers.length === 0}
                        <p class="px-3 py-3 text-[12px] text-neutral-500 dark:text-fg-dim">No servers in this cluster yet.</p>
                    {/if}
                    {#each cluster.servers as server (server.uuid)}
                        <div class="border-b border-neutral-200 px-3 py-2.5 last:border-b-0 dark:border-white/[0.07]">
                            <div class="flex min-w-0 items-center gap-2">
                                <Reicon name="servers" class="size-3.5 shrink-0 text-neutral-400 dark:text-fg-faint" />
                                <AppLink href={server.href} class="min-w-0 flex-1 truncate text-[13px] font-medium text-black dark:text-fg">{server.name}</AppLink>
                                {#if server.ingress !== 'Off'}
                                    <span class="{pill} shrink-0">
                                        <span class={dot(server.ingressType)}></span>
                                        Ingress
                                    </span>
                                {/if}
                                <span class="{pill} shrink-0">
                                    <span class={dot(server.statusType)}></span>
                                    <span>{server.status}</span>
                                </span>
                            </div>
                            {#if server.apps.length > 0}
                                <div class="mt-2 flex flex-wrap gap-1.5">
                                    {#each server.apps as app (app.uuid)}
                                        <AppLink href={app.href ?? ''} title="{app.name}: {app.status}"
                                            class="inline-flex h-7 max-w-full min-w-0 items-center gap-1.5 rounded-md bg-neutral-100 px-2 text-[12px] text-neutral-700 hover:no-underline dark:bg-white/[0.06] dark:text-fg-dim">
                                            <span class={dot(app.statusType)}></span>
                                            <span class="truncate">{app.name}</span>
                                        </AppLink>
                                    {/each}
                                </div>
                            {/if}
                        </div>
                    {/each}
                </section>
            {/each}
            {#if map.data.dockerServers.length > 0}
                <section class="overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
                    <div class="flex min-w-0 items-center gap-2.5 border-b border-neutral-200 px-3 py-2.5 dark:border-white/[0.08]">
                        <span class={iconTile}><Reicon name="servers" class="size-3.5" /></span>
                        <span class="min-w-0 flex-1 truncate text-[13px] font-semibold text-black dark:text-fg">Docker servers</span>
                    </div>
                    {#each map.data.dockerServers as server (server.uuid)}
                        <AppLink href={server.href}
                            class="flex min-h-11 min-w-0 items-center gap-2 border-b border-neutral-200 px-3 text-[13px] last:border-b-0 hover:no-underline dark:border-white/[0.07]">
                            <span class={dot(server.statusType)}></span>
                            <span class="min-w-0 flex-1 truncate font-medium text-black dark:text-fg">{server.name}</span>
                            <span class="shrink-0 text-[11px] text-neutral-500 dark:text-fg-faint">{server.status}</span>
                        </AppLink>
                    {/each}
                </section>
            {/if}
        </div>
    </div>
</div>

<!-- Traffic details for the hovered or clicked line. -->
<div use:teleportToBody data-map-popover style="{popoverStyle};{map.activeEdge ? '' : 'display:none'}"
    class={['fixed z-50 w-72 max-h-[calc(100vh-24px)] overflow-y-auto rounded-xl border border-neutral-200 bg-white p-3 text-[12px] shadow-[var(--shadow-dropdown)] dark:border-white/[0.1] dark:bg-neutral-900', !map.pinnedEdgeId && 'pointer-events-none']}>
    {#if map.activeEdge}
        {@const edge = map.activeEdge}
        <div class="flex flex-col gap-2">
            <!-- The title row moves the pinned popover. -->
            <!-- svelte-ignore a11y_no_static_element_interactions -->
            <div class={['flex items-start justify-between gap-2', map.pinnedEdgeId && 'cursor-move touch-none select-none']}
                onpointerdown={(event) => map.startPopoverDrag(event)}
                onpointermove={(event) => map.movePopoverDrag(event)}
                onpointerup={() => map.endPopoverDrag()}
                onpointercancel={() => map.endPopoverDrag()}>
                <p class="text-[13px] font-semibold">{edge.kind === 'ingress' ? 'Public traffic' : 'Allowed traffic'}</p>
                {#if map.pinnedEdgeId}
                    <button type="button" class="icon-button -mt-1 -mr-1" aria-label="Close traffic details" onclick={() => (map.pinnedEdgeId = null)}>
                        <Reicon name="x" class="size-3.5" />
                    </button>
                {/if}
            </div>
            {#each edge.directions as direction (`${direction.from}-${direction.to}`)}
                <div class="rounded-lg border border-neutral-200 p-2 dark:border-white/[0.08]">
                    <dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-0.5">
                        <dt class="text-neutral-500 dark:text-fg-dim">From</dt>
                        <dd class="truncate font-medium" title={direction.from}>{direction.from}</dd>
                        <dt class="text-neutral-500 dark:text-fg-dim">To</dt>
                        <dd class="truncate font-medium" title={direction.to}>{direction.to}</dd>
                    </dl>
                    <div class="mt-1.5 flex flex-wrap gap-1">
                        {#each direction.rules as rule (rule.uuid)}
                            <span class="table-badge">{rule.text}</span>
                        {/each}
                    </div>
                </div>
            {/each}
            {#if edge.kind === 'ingress'}
                <ul class="flex flex-col gap-0.5">
                    {#each edge.domains as domain (domain)}
                        <li class="truncate text-neutral-600 dark:text-fg-dim" title={domain}>{domain}</li>
                    {/each}
                </ul>
            {/if}
            {#if !map.pinnedEdgeId}
                <p class="text-[11px] text-neutral-500 dark:text-fg-faint">Click the line to keep these details open and move them.</p>
            {:else if edge.kind === 'firewall'}
                <AppLink href={edge.firewallHref} class="button w-fit">
                    Edit rules
                    <Reicon name="arrow-right" class="size-3" />
                </AppLink>
            {/if}
        </div>
    {/if}
</div>
