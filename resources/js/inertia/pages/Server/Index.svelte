<script lang="ts">
    // livewire/server/index.blade.php: the servers of the current team, as a table or a grid of cards.
    import ClusterGroups, { type ClusterGroupsData } from '@/components/servers/ClusterGroups.svelte';
    import ServerMetricsChart from '@/components/servers/ServerMetricsChart.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SectionHeading from '@/components/ui/SectionHeading.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import Dropdown from '@/components/ui/table/Dropdown.svelte';
    import { openPage } from '@/lib/shell.svelte';

    type PatchBadge = { label: string; type: StatusBadgeType };
    type ServerRow = {
        uuid: string;
        name: string;
        description: string | null;
        href: string;
        patchesHref: string;
        status: string;
        statusType: 'success' | 'warning' | 'error';
        resourceCount: number;
        patchBadges: PatchBadge[];
        patchCheckedAt: string | null;
        addressUrl: string;
        metricsUrl: string | null;
    };
    type ViewMode = 'table' | 'grid';

    let {
        servers, showPatches, viewMode: initialViewMode, canCreate, canCreateClusterServer, canCreateCluster,
        clusterServersEnabled, clusterGroups, urls,
    }: {
        servers: ServerRow[];
        showPatches: boolean;
        viewMode: ViewMode;
        canCreate: boolean;
        canCreateClusterServer: boolean;
        canCreateCluster: boolean;
        /** nodesEnabled(): the page also names and creates cluster servers. */
        clusterServersEnabled: boolean;
        /** Null when the instance has no clusters and Nodes are off. */
        clusterGroups: ClusterGroupsData | null;
        urls: { create: string; createClusterServer: string; storeCluster: string; list: string; canvas: string; saveView: string };
    } = $props();

    let newClusterOpen = $state(false);
    const addOption = 'listbox-option items-start! justify-start! gap-2.5! py-2!';

    // svelte-ignore state_referenced_locally
    let viewMode = $state<ViewMode>(initialViewMode);
    // Blade: x-model.debounce.150ms. `search` follows the input 150 ms after the last keystroke.
    let inputValue = $state('');
    let search = $state('');
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    function onSearchInput(): void {
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => (search = inputValue), 150);
    }
    function clearSearch(): void {
        clearTimeout(searchTimer);
        inputValue = '';
        search = '';
    }
    $effect(() => () => clearTimeout(searchTimer));

    const query = $derived(search.trim().toLowerCase());
    const filteredServers = $derived(
        query
            ? servers.filter((server) =>
                  [server.name, server.description, server.status, ...server.patchBadges.map((badge) => badge.label)].some((value) =>
                      String(value || '').toLowerCase().includes(query),
                  ),
              )
            : servers,
    );
    const visibleUuids = $derived(new Set(filteredServers.map((server) => server.uuid)));

    // Blade: $wire.saveListView('servers', mode) remembers the view in a cookie.
    function setViewMode(mode: ViewMode): void {
        viewMode = mode;
        const token = document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '';
        fetch(urls.saveView, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', Accept: 'application/json', 'X-CSRF-TOKEN': token, 'X-Requested-With': 'XMLHttpRequest' },
            body: JSON.stringify({ view: mode }),
            keepalive: true,
        }).catch(() => {});
    }

    // Blade: revealedAddresses + $wire.loadServerAddress(uuid). An address is loaded only on reveal or copy, so the
    // page props never hold the addresses.
    let revealedAddresses = $state<Record<string, string | null>>({});
    const isAddressRevealed = (uuid: string): boolean => uuid in revealedAddresses;
    async function loadServerAddress(server: ServerRow): Promise<string | null> {
        try {
            const response = await fetch(server.addressUrl, { headers: { Accept: 'application/json', 'X-Requested-With': 'XMLHttpRequest' } });
            return response.ok ? ((await response.json()).address ?? null) : null;
        } catch {
            return null;
        }
    }
    async function serverAddress(server: ServerRow): Promise<string | null> {
        return isAddressRevealed(server.uuid) ? revealedAddresses[server.uuid] : await loadServerAddress(server);
    }
    async function toggleAddress(server: ServerRow): Promise<void> {
        if (isAddressRevealed(server.uuid)) {
            const { [server.uuid]: _hidden, ...revealed } = revealedAddresses;
            revealedAddresses = revealed;
            return;
        }
        revealedAddresses = { ...revealedAddresses, [server.uuid]: await loadServerAddress(server) };
    }
    // The address cell sits inside the row link: its clicks must not open the server. The link listens natively
    // (use:visit), before the delegated handlers of Svelte, so the cell cancels the click in the capture phase.
    function cancelRowLink(event: Event): void {
        event.preventDefault();
    }
    function stopRowLinkEnter(event: KeyboardEvent): void {
        if (event.key === 'Enter') {
            event.stopPropagation();
        }
    }

    // Blade: Livewire.navigate(url). The patches page is Livewire unless this session shows it with Svelte.
    const openPatches = openPage;
    function onPatchesClick(event: MouseEvent, url: string): void {
        event.preventDefault();
        event.stopPropagation();
        openPatches(url);
    }
    function onPatchesKeydown(event: KeyboardEvent, url: string): void {
        if (event.key !== 'Enter') {
            return;
        }
        event.preventDefault();
        event.stopPropagation();
        openPatches(url);
    }

    const views: [ViewMode, string, string][] = [
        ['table', 'Table view', 'unordered-list'],
        ['grid', 'Grid view', 'grid'],
    ];
    const viewItem = 'relative flex h-7.5 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md px-2.5 text-[12px] font-medium transition-colors text-neutral-400 hover:bg-neutral-100 hover:text-black dark:hover:text-white';
    const dotClass = (type: string): string => (type === 'success' ? 'bg-emerald-500' : type === 'warning' ? 'bg-warning' : 'bg-red-500');
    const hidden = (shown: boolean): string | null => (shown ? null : 'none');
</script>

<!-- livewire/server/partials/address-cell.blade.php: click the value to show or hide it, or copy it. -->
{#snippet addressCell(server: ServerRow)}
    {@const revealed = isAddressRevealed(server.uuid)}
    <!-- svelte-ignore a11y_no_static_element_interactions, a11y_click_events_have_key_events -->
    <div class="relative z-10 flex min-w-0 items-center gap-1" onclickcapture={cancelRowLink}
        onclick={(event) => event.stopPropagation()}
        onmousedown={(event) => event.stopPropagation()} onkeydown={stopRowLinkEnter}>
        <button type="button" onclick={() => toggleAddress(server)}
            class={['min-w-0 cursor-pointer truncate rounded text-[12px] leading-6 text-neutral-500 transition-colors hover:text-black dark:text-fg-dim dark:hover:text-fg', !revealed && 'tracking-[0.15em]']}
            aria-pressed={revealed ? 'true' : 'false'}
            title={revealed ? 'Hide ' + (revealedAddresses[server.uuid] ?? 'address') : 'Show address'}
            aria-label={revealed ? 'Hide address' : 'Show address'}>{revealed ? (revealedAddresses[server.uuid] ?? '-') : '••••••••••'}</button>
        <CopyButton value={() => serverAddress(server)} label="Copy address" class="size-6" />
    </div>
{/snippet}

{#snippet addOptionContent(icon: string, label: string, description: string)}
    <Reicon name={icon} class="mt-0.5 size-3.5 shrink-0 opacity-70" />
    <span class="flex min-w-0 flex-col text-left">
        <span>{label}</span>
        <span class="whitespace-normal text-[11px] leading-4 text-neutral-500 dark:text-fg-faint">{description}</span>
    </span>
{/snippet}

<div class="application-settings-form w-full">
    <div class="mb-5 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div class="min-w-0">
            <h1 class="flex min-w-0 items-center gap-1.5 text-[24px]! leading-7! font-semibold! tracking-tight!">
                {clusterServersEnabled ? 'Servers & Clusters' : 'Servers'}
            </h1>
            {#if clusterServersEnabled}
                <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">Cluster servers grouped by cluster, and Docker servers.</p>
            {/if}
        </div>
        <div class="flex flex-wrap items-center gap-2">
            {#if canCreateClusterServer}
                <!-- One dropdown button with the server kinds and New cluster. -->
                <Dropdown panelClass="w-72!" role="menu">
                    {#snippet trigger(open)}
                        <button type="button" id="server-index-add-actions" class="button button-highlighted gap-1.5"
                            aria-haspopup="menu" aria-expanded={open}>
                            <Reicon name="plus" class="size-3.5" />
                            Add
                            <Reicon name="chevron-down" class={['size-3 transition-transform', open && 'rotate-180']} />
                        </button>
                    {/snippet}
                    {#snippet children(close)}
                        <AppLink href={urls.createClusterServer} class={addOption} role="menuitem">
                            {@render addOptionContent('cluster', 'Cluster server', 'Podman host that joins a cluster and runs cluster applications.')}
                        </AppLink>
                        {#if canCreate}
                            <AppLink href={urls.create} class={addOption} role="menuitem">
                                {@render addOptionContent('servers', 'Docker server', 'Docker host over SSH for applications, databases, and services.')}
                            </AppLink>
                        {/if}
                        {#if canCreateCluster}
                            <div class="my-1 border-t border-neutral-200 dark:border-white/[0.08]" role="separator"></div>
                            <button type="button" class={addOption} role="menuitem"
                                onclick={() => { close(); newClusterOpen = true; }}>
                                {@render addOptionContent('plus', 'New cluster', 'A private network for cluster servers.')}
                            </button>
                        {/if}
                    {/snippet}
                </Dropdown>
            {:else if canCreate}
                <AppLink href={urls.create}
                    class="button w-fit shrink-0 whitespace-nowrap button-highlighted">
                    <Reicon name="plus" class="size-3.5" />
                    New server
                </AppLink>
            {/if}
        </div>
    </div>

    {#if clusterGroups}
        <ClusterGroups groups={clusterGroups} canCreate={canCreateCluster} storeUrl={urls.storeCluster} bind:newClusterOpen />

        <SectionHeading title="Docker servers" subtitle="Docker hosts managed over SSH." class="mt-8" />
    {/if}

    <div>
        {#if servers.length === 0}
            <Empty title={clusterServersEnabled ? 'No Docker servers yet' : 'No servers yet'}
                description="Add a server to deploy applications, databases, and services."
                iconName="servers" />
        {:else}
            <div class="mb-4 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                <div class="relative w-full sm:max-w-sm">
                    <Reicon name="search"
                        class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                    <input bind:value={inputValue} oninput={onSearchInput} type="search" placeholder="Search servers"
                        class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
                    <button style:display={hidden(!!search)} onclick={clearSearch} type="button"
                        class="absolute top-1/2 right-2 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg"
                        aria-label="Clear search">
                        <Reicon name="x" class="size-3" />
                    </button>
                </div>

                <div class="flex flex-wrap items-center gap-3 sm:justify-end">
                    <!-- components/canvas-view-toggle.blade.php -->
                    <div class="view-toggle">
                        <span class="flex w-7.5 shrink-0">
                            {#each views as [mode, label, icon] (mode)}
                                <button type="button" onclick={() => setViewMode(mode)} style:display={hidden(viewMode !== mode)}
                                    class="{viewItem} w-7.5 justify-center px-0!"
                                    title={label} aria-label={label}>
                                    <Reicon name={icon} class="size-3.5" />
                                </button>
                            {/each}
                        </span>
                        <AppLink href={urls.canvas}
                            class={viewItem} title="Canvas view (experimental): see everything and how it connects">
                            <Reicon name="deploy-canvas" class="size-3.5" />
                            Canvas
                            <span
                                class="ml-0.5 inline-flex items-center rounded-full bg-coollabs px-1.5 py-px text-[10px] leading-4 font-semibold text-white">
                                Try it
                            </span>
                        </AppLink>
                    </div>
                </div>
            </div>

            <div style:display={hidden(viewMode === 'grid')}
                class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                {#each servers as server (server.uuid)}
                    {@const cardPatchBadges = server.patchBadges.filter((badge) => badge.type !== 'success')}
                    <AppLink style="display: {visibleUuids.has(server.uuid) ? '' : 'none'}"
                        href={server.href}
                        class="group relative flex min-h-28 flex-col rounded-xl border border-neutral-200 bg-white p-3 shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:no-underline hover:shadow-md dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]">
                        {#if server.metricsUrl}
                            <ServerMetricsChart uuid={server.uuid} url={server.metricsUrl} />
                        {/if}

                        <div class="relative z-10 flex items-start gap-3">
                            <div
                                class="resource-glyph flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500">
                                <Reicon name="servers" />
                            </div>
                            <div class="min-w-0 flex-1 self-center">
                                <h2 class="truncate text-[13px]! leading-4! font-semibold! text-black dark:text-fg">
                                    {server.name}
                                </h2>
                                {#if server.description}
                                    <p class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint">
                                        {server.description}
                                    </p>
                                {/if}
                            </div>
                            {#if server.statusType !== 'success'}
                                <span data-tooltip={server.status}
                                    aria-label="Server status: {server.status}"
                                    class={[
                                        'ml-auto flex size-6 shrink-0 items-center justify-center rounded-md',
                                        server.statusType === 'warning' && 'text-orange-500 dark:text-warning',
                                        server.statusType === 'error' && 'text-red-500 dark:text-red-400',
                                    ]}>
                                    <Reicon name="alert-triangle" />
                                </span>
                            {/if}
                        </div>

                        <div class="relative z-10 mt-auto flex items-center gap-1.5 pt-3">
                            <span class="shrink-0 text-[11px] text-neutral-400 dark:text-fg-faint">Address</span>
                            {@render addressCell(server)}
                        </div>

                        {#if cardPatchBadges.length > 0}
                            <div class="relative z-10 flex cursor-pointer flex-wrap gap-1.5 pt-2"
                                role="link" tabindex="0" aria-label="Open patches"
                                onclick={(event) => onPatchesClick(event, server.patchesHref)}
                                onkeydown={(event) => onPatchesKeydown(event, server.patchesHref)}
                                data-tooltip={server.patchCheckedAt}>
                                {#each cardPatchBadges as badge (badge.label)}
                                    <StatusBadge label={badge.label} type={badge.type} />
                                {/each}
                            </div>
                        {/if}
                    </AppLink>
                {/each}
            </div>

            <div style:display={hidden(viewMode === 'table')}
                class="overflow-x-auto rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
                <div class={[
                    'grid min-w-[480px] grid-cols-[minmax(0,1fr)_9.5rem] border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 md:min-w-[756px] md:grid-cols-[minmax(0,1fr)_12rem_6rem_9.5rem] dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint',
                    showPatches && 'lg:min-w-[956px] lg:grid-cols-[minmax(0,1fr)_12rem_6rem_12rem_9.5rem]',
                ]}>
                    <div>Server</div>
                    <div class="hidden md:block">Address</div>
                    <div class="hidden md:block">Resources</div>
                    {#if showPatches}
                        <div class="hidden lg:block">Patches</div>
                    {/if}
                    <div>Status</div>
                </div>
                {#each filteredServers as server (server.uuid)}
                    <AppLink href={server.href}
                        class={[
                            'grid min-h-14 min-w-[480px] grid-cols-[minmax(0,1fr)_9.5rem] items-center border-b border-neutral-200 px-4 py-2.5 text-[12px] transition-colors last:border-b-0 hover:bg-neutral-50 hover:no-underline md:min-w-[756px] md:grid-cols-[minmax(0,1fr)_12rem_6rem_9.5rem] dark:border-white/[0.07] dark:hover:bg-white/[0.025]',
                            showPatches && 'lg:min-w-[956px] lg:grid-cols-[minmax(0,1fr)_12rem_6rem_12rem_9.5rem]',
                        ]}>
                        <div class="flex min-w-0 items-center gap-3">
                            <div
                                class="resource-glyph flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500">
                                <Reicon name="servers" />
                            </div>
                            <div class="min-w-0">
                                <p class="truncate text-[13px] font-semibold text-black dark:text-fg">{server.name}</p>
                                <p class="truncate text-[11px] text-neutral-500 dark:text-fg-faint">{server.description ?? ''}</p>
                            </div>
                            <span style:display={hidden(server.statusType !== 'success')} data-tooltip={server.status}
                                aria-label="Server status: {server.status}"
                                class="ml-auto flex size-6 shrink-0 items-center justify-center rounded-md md:hidden {server.statusType === 'warning' ? 'text-orange-500 dark:text-warning' : 'text-red-500 dark:text-red-400'}">
                                <Reicon name="alert-triangle" />
                            </span>
                        </div>
                        <div class="hidden min-w-0 md:block">
                            {@render addressCell(server)}
                        </div>
                        <div class="hidden items-center text-[12px] font-medium text-neutral-600 md:flex dark:text-fg-dim">
                            <span class="inline-flex items-center gap-1" title="{server.resourceCount} {server.resourceCount === 1 ? 'resource' : 'resources'}">
                                <Reicon name="grid" class="size-3.5 text-neutral-400 dark:text-fg-faint" />
                                <span>{server.resourceCount}</span>
                            </span>
                        </div>
                        {#if showPatches}
                            <div class="hidden cursor-pointer flex-wrap gap-1 lg:flex" data-tooltip={server.patchCheckedAt}
                                role="link" tabindex="0" aria-label="Open patches"
                                onclick={(event) => onPatchesClick(event, server.patchesHref)}
                                onkeydown={(event) => onPatchesKeydown(event, server.patchesHref)}>
                                {#each server.patchBadges as badge (badge.label)}
                                    <span class="inline-flex max-w-full items-center whitespace-nowrap text-neutral-700 dark:text-fg gap-1.5 text-[13px]">
                                        <span class="relative inline-flex size-1.5 shrink-0 rounded-full {dotClass(badge.type)}"></span>
                                        <span class="truncate">{badge.label}</span>
                                    </span>
                                {/each}
                            </div>
                        {/if}
                        <div class="flex items-center gap-1.5 text-[13px] text-neutral-700 dark:text-fg">
                            <span class="hidden size-1.5 shrink-0 rounded-full md:inline-block {dotClass(server.statusType)}"></span>
                            <span>{server.status}</span>
                        </div>
                    </AppLink>
                {/each}
            </div>

            <div style:display={hidden(filteredServers.length === 0)}
                class="flex min-h-52 flex-col items-center justify-center rounded-xl border border-neutral-200 bg-white px-6 text-center dark:border-white/[0.08] dark:bg-white/[0.05]">
                <Reicon name="search" class="mb-3 size-6 text-neutral-300 dark:text-fg-faint" />
                <p class="text-[13px] font-medium">No matching servers</p>
                <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">Try a different search.</p>
            </div>
        {/if}
    </div>
</div>
