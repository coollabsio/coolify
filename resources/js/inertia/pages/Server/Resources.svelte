<script lang="ts" module>
    import type { ResourceLogoData } from '@/components/resource/ResourceLogo.svelte';
    import type { ImageScanMarkerData } from '@/components/resource/ImageScanMarker.svelte';

    /** ServerResourcesController::managedRows(). */
    export type ManagedResource = {
        key: string;
        name: string;
        url: string;
        project: string;
        environment: string;
        type: string;
        typeLabel: string;
        status: string;
        statusLabel: string;
        statusType: 'success' | 'error' | 'neutral';
        /** Set when the container stopped after its restart limit (the restart count to show). */
        restartLimitCount: number | null;
        logo: ResourceLogoData | null;
        icon: string;
        marker: ImageScanMarkerData | null;
    };

    /** ServerResourcesController::unmanagedRows(). */
    export type UnmanagedContainer = { id: string; name: string; image: string; state: string; stateLabel: string };

    /** strnatcasecmp(): case-insensitive, with runs of digits compared as numbers (SORT_NATURAL | SORT_FLAG_CASE). */
    function naturalCompare(left: string, right: string): number {
        const chunks = (value: string): string[] => value.trimStart().toLowerCase().match(/\d+|\D+/g) ?? [];
        const a = chunks(left);
        const b = chunks(right);
        for (let i = 0; i < Math.min(a.length, b.length); i++) {
            const x = a[i];
            const y = b[i];
            if (/^\d/.test(x) && /^\d/.test(y)) {
                const difference = Number(x) - Number(y);
                if (difference !== 0) {
                    return difference;
                }
                continue;
            }
            if (x !== y) {
                return x < y ? -1 : 1;
            }
        }
        return a.length - b.length;
    }

    /** Collection::sortBy($callback, SORT_NATURAL | SORT_FLAG_CASE, $descending): a stable sort. */
    export function sortRows<T>(rows: T[], value: (row: T) => string, descending = false): T[] {
        return [...rows].sort((a, b) => (descending ? -1 : 1) * naturalCompare(value(a), value(b)));
    }
</script>

<script lang="ts">
    // livewire/server/resources.blade.php (Livewire\Server\Resources): the Coolify-managed resources of the server
    // and its other Docker containers. Sorting, search, and pages run in the browser with the rules of the
    // Livewire render(). The unmanaged containers load over SSH when the user opens that tab.
    import { router } from '@inertiajs/svelte';
    import { listenTeamEvent } from '@/components/server/api';
    import { requestJson } from '@/lib/http';
    import { currentTeamId } from '@/lib/realtime';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';
    import ImageScanMarker from '@/components/resource/ImageScanMarker.svelte';
    import ResourceLogo from '@/components/resource/ResourceLogo.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import LoadingOnButton from '@/components/ui/LoadingOnButton.svelte';
    import PageSizeSelect from '@/components/ui/PageSizeSelect.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import TableLoading from '@/components/ui/table/Loading.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import SortHeader from '@/components/ui/table/SortHeader.svelte';
    import { toast } from '@/lib/toast';

    type Tab = 'managed' | 'unmanaged';

    let { serverLayout, resources, canUpdate, urls }: {
        serverLayout: ServerLayoutData;
        resources: ManagedResource[];
        canUpdate: boolean;
        urls: { list: string; canvas: string; unmanaged: string; containerAction: string };
    } = $props();

    let activeTab = $state<Tab>('managed');
    let unmanagedContainers = $state<UnmanagedContainer[]>([]);
    let loadingTab = $state<Tab | null>(null);
    let refreshing = $state(false);
    let workingContainerId = $state<string | null>(null);
    let search = $state('');
    let searchInput = $state('');
    let sort = $state('name_asc');
    let perPage = $state(10);
    let currentPage = $state(1);

    // wire:model.live.debounce.300ms="search"; updatedSearch() resets the page.
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    function onSearchInput(): void {
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => {
            search = searchInput;
            currentPage = 1;
        }, 300);
    }
    function clearSearch(): void {
        clearTimeout(searchTimer);
        searchInput = '';
        search = '';
        currentPage = 1;
    }
    $effect(() => () => clearTimeout(searchTimer));

    /** Livewire sortColumns(). */
    const managedColumns: Record<string, (row: ManagedResource) => string> = {
        name: (row) => row.name,
        project: (row) => row.project,
        environment: (row) => row.environment,
        type: (row) => row.type,
        status: (row) => row.status,
    };
    const unmanagedColumns: Record<string, (row: UnmanagedContainer) => string> = {
        name: (row) => row.name,
        image: (row) => row.image,
        status: (row) => row.state,
    };

    function sortAndFilter<T>(rows: T[], columns: Record<string, (row: T) => string>): T[] {
        const [column, direction = 'asc'] = sort.split('_');
        const sorted = sortRows(sortRows(rows, columns.name), columns[column] ?? columns.name, direction === 'desc');
        const query = search.trim().toLowerCase();

        return query === '' ? sorted : sorted.filter((row) => columns.name(row).toLowerCase().includes(query));
    }

    const managedRows = $derived(activeTab === 'managed' ? sortAndFilter(resources, managedColumns) : []);
    const unmanagedRows = $derived(activeTab === 'unmanaged' ? sortAndFilter(unmanagedContainers, unmanagedColumns) : []);
    const total = $derived(activeTab === 'managed' ? managedRows.length : unmanagedRows.length);
    const lastPage = $derived(Math.max(1, Math.ceil(total / perPage)));
    const pageNumber = $derived(Math.max(1, Math.min(currentPage, lastPage)));
    const pageStart = $derived((pageNumber - 1) * perPage);
    const pageManaged = $derived(managedRows.slice(pageStart, pageStart + perPage));
    const pageUnmanaged = $derived(unmanagedRows.slice(pageStart, pageStart + perPage));
    const from = $derived(total === 0 ? 0 : pageStart + 1);
    const to = $derived(Math.min(pageStart + perPage, total));

    /** Switching tabs resets the search, the sort, and the page (loadManagedContainers / loadUnmanagedContainers). */
    function enterTab(tab: Tab): void {
        if (activeTab !== tab) {
            clearSearch();
            sort = 'name_asc';
        }
        activeTab = tab;
    }

    function reloadManaged(): Promise<void> {
        return new Promise((resolve) => router.reload({ only: ['resources'], onFinish: () => resolve() }));
    }

    /** Livewire loadUnmanagedContainers(): false when the server could not list them (an error toast is shown). */
    async function fetchUnmanaged(): Promise<boolean> {
        const result = await requestJson<{ containers: UnmanagedContainer[] }>(urls.unmanaged, { method: 'POST' });
        if (result) {
            unmanagedContainers = result.containers;
        }
        return result !== null;
    }

    async function loadManaged(): Promise<void> {
        loadingTab = 'managed';
        await reloadManaged();
        enterTab('managed');
        loadingTab = null;
    }

    async function loadUnmanaged(): Promise<void> {
        loadingTab = 'unmanaged';
        await fetchUnmanaged();
        enterTab('unmanaged');
        loadingTab = null;
    }

    /** Livewire refreshStatus(): the button and the ApplicationStatusChanged event of the team. */
    async function refreshStatus(): Promise<void> {
        refreshing = true;
        if (activeTab === 'managed') {
            await reloadManaged();
        } else {
            await fetchUnmanaged();
        }
        refreshing = false;
        toast('success', 'Success', 'Resource statuses refreshed.');
    }

    const teamId = $derived(currentTeamId());
    $effect(() => listenTeamEvent(teamId, 'ApplicationStatusChanged', () => refreshStatus()));

    /** Livewire startUnmanaged(), stopUnmanaged(), restartUnmanaged(). */
    async function containerAction(id: string, action: 'start' | 'stop' | 'restart'): Promise<void> {
        workingContainerId = id;
        const result = await requestJson<{ message: string; containers: UnmanagedContainer[] }>(urls.containerAction, { method: 'POST', data: { id, action } });
        workingContainerId = null;
        if (result) {
            toast('success', 'Success', result.message);
            unmanagedContainers = result.containers;
            enterTab('unmanaged');
        }
    }

    const tabClass = (tab: Tab): string =>
        `inline-flex items-center gap-1.5 rounded-md px-3 py-1 text-xs font-medium transition-colors disabled:cursor-wait ${activeTab === tab ? 'bg-white text-neutral-950 shadow-sm dark:bg-brand/15 dark:text-brand-light' : 'text-neutral-500 hover:text-neutral-900 dark:text-fg-dim dark:hover:text-fg'}`;
    const canvasItem = 'relative flex h-7.5 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md px-2.5 text-[12px] font-medium transition-colors';
    const idle = 'text-neutral-400 hover:bg-neutral-100 hover:text-black dark:hover:text-white';
</script>

<ServerLayout {serverLayout} activeMenu="resources">
    <div class="application-settings-form min-w-0 w-full">
        <SettingsSection id="server-resources-section" title="Resources"
            helper="Review Coolify-managed resources and other Docker containers running on this server." flush>
            {#snippet actions()}
                <div class="inline-flex w-fit rounded-[10px] bg-neutral-100 p-1 dark:bg-white/[0.05]">
                    <button type="button" onclick={loadManaged} disabled={loadingTab !== null} class={tabClass('managed')}>
                        {#if loadingTab === 'managed'}<LoadingOnButton />{/if}
                        Managed
                    </button>
                    <button type="button" onclick={loadUnmanaged} disabled={loadingTab !== null} class={tabClass('unmanaged')}>
                        {#if loadingTab === 'unmanaged'}<LoadingOnButton />{/if}
                        Unmanaged
                    </button>
                </div>
                <Button loading={refreshing} onclick={refreshStatus}>
                    <Reicon name="refresh" class="size-3.5" />
                    Refresh
                </Button>
                <!-- components/canvas-view-toggle.blade.php with one list view: only the canvas link. -->
                <div class="view-toggle">
                    <AppLink href={urls.canvas} class="{canvasItem} {idle}" title="Canvas view (experimental): see everything and how it connects">
                        <Reicon name="deploy-canvas" class="size-3.5" />
                        Canvas
                        <span class="ml-0.5 inline-flex items-center rounded-full bg-coollabs px-1.5 py-px text-[10px] leading-4 font-semibold text-white">
                            Try it
                        </span>
                    </AppLink>
                </div>
            {/snippet}

            <div class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
                <div class="relative w-full max-w-sm">
                    <Reicon name="search"
                        class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                    <input bind:value={searchInput} oninput={onSearchInput} type="search" placeholder="Search resources by name"
                        aria-label="Search resources by name"
                        class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
                    <button type="button" onclick={clearSearch} aria-label="Clear search"
                        class={['absolute top-1/2 right-2 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg',
                            search.trim() === '' && 'hidden']}>
                        <Reicon name="x" class="size-3" />
                    </button>
                </div>
            </div>

            <div class="relative">
                <div class="transition-all">
                    {#if activeTab === 'managed'}
                        {#if total > 0}
                            <div class="data-table transition-opacity">
                                <div class="data-table-header server-resources-managed-table-grid">
                                    <SortHeader label="Name" asc="name_asc" desc="name_desc" bind:sortBy={sort} then={() => (currentPage = 1)} />
                                    <SortHeader label="Project" asc="project_asc" desc="project_desc" bind:sortBy={sort} then={() => (currentPage = 1)} />
                                    <SortHeader label="Environment" asc="environment_asc" desc="environment_desc" bind:sortBy={sort} then={() => (currentPage = 1)} />
                                    <SortHeader label="Type" asc="type_asc" desc="type_desc" bind:sortBy={sort} then={() => (currentPage = 1)} />
                                    <SortHeader label="Status" asc="status_asc" desc="status_desc" bind:sortBy={sort} then={() => (currentPage = 1)} />
                                </div>
                                {#each pageManaged as resource (resource.key)}
                                    <div class="data-table-row server-resources-managed-table-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.08]">
                                        <div class="flex min-w-0 items-center gap-2">
                                            <span class="flex size-5 shrink-0 items-center justify-center overflow-hidden rounded text-neutral-500 dark:text-fg-dim">
                                                <ResourceLogo logo={resource.logo} icon={resource.icon} iconClass="size-3.5" />
                                            </span>
                                            <AppLink class="block min-w-0 truncate text-[12px] font-medium text-neutral-950 hover:underline dark:text-fg" href={resource.url}>
                                                {resource.name}
                                            </AppLink>
                                            <ImageScanMarker marker={resource.marker} />
                                        </div>
                                        <div class="truncate text-[11px] text-neutral-600 dark:text-fg-dim">
                                            {resource.project}
                                        </div>
                                        <div class="truncate text-[11px] text-neutral-600 dark:text-fg-dim">
                                            {resource.environment}
                                        </div>
                                        <div class="text-[11px] text-neutral-600 dark:text-fg-dim">
                                            {resource.typeLabel}
                                        </div>
                                        <div>
                                            {#if resource.restartLimitCount !== null}
                                                <StatusBadge status="Restart limit reached" type="warning"
                                                    title="Container has crashed and Coolify stopped it after {resource.restartLimitCount} restart attempts." />
                                            {:else}
                                                <StatusBadge status={resource.statusLabel} type={resource.statusType} />
                                            {/if}
                                        </div>
                                    </div>
                                {/each}
                            </div>
                        {:else}
                            <div class="p-6">
                                <Empty size="sm" title={search.trim() !== '' ? 'No matching resources' : 'No managed resources'}
                                    description={search.trim() !== '' ? 'Try another name or clear the search.' : 'Resources assigned to this server will appear here.'}
                                    iconName="projects" />
                            </div>
                        {/if}
                    {:else if total > 0}
                        <div class="data-table transition-opacity">
                            <div class="data-table-header server-resources-unmanaged-table-grid">
                                <SortHeader label="Name" asc="name_asc" desc="name_desc" bind:sortBy={sort} then={() => (currentPage = 1)} />
                                <SortHeader label="Image" asc="image_asc" desc="image_desc" bind:sortBy={sort} then={() => (currentPage = 1)} />
                                <SortHeader label="Status" asc="status_asc" desc="status_desc" bind:sortBy={sort} then={() => (currentPage = 1)} />
                                <span class="text-right">Actions</span>
                            </div>
                            {#each pageUnmanaged as container (container.id)}
                                <div class="data-table-row server-resources-unmanaged-table-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.08]">
                                    <div class="min-w-0 truncate text-[12px] font-medium text-neutral-950 dark:text-fg">
                                        {container.name}
                                    </div>
                                    <div class="min-w-0 truncate font-mono text-[11px] text-neutral-600 dark:text-fg-dim">
                                        {container.image}
                                    </div>
                                    <div>
                                        <StatusBadge status={container.stateLabel}
                                            type={container.state === 'running' ? 'success' : container.state === 'exited' ? 'error' : 'warning'} />
                                    </div>
                                    <div class="flex justify-end">
                                        {#if ['running', 'exited', 'restarting'].includes(container.state) && canUpdate}
                                            {#if workingContainerId === container.id}
                                                <span class="inline-flex"><LoadingOnButton text="Working..." class="text-[11px] text-neutral-500 dark:text-fg-dim" /></span>
                                            {:else if container.state === 'running'}
                                                <RowActions label="Container actions">
                                                    <RowAction onclick={() => containerAction(container.id, 'restart')}>
                                                        Restart
                                                    </RowAction>
                                                    <RowAction onclick={() => containerAction(container.id, 'stop')}>
                                                        Stop
                                                    </RowAction>
                                                </RowActions>
                                            {:else if container.state === 'exited'}
                                                <button type="button" class="icon-button shrink-0" onclick={() => containerAction(container.id, 'start')}
                                                    title="Start container" aria-label="Start container">
                                                    <Reicon name="play-circle" class="size-3.5" />
                                                </button>
                                            {:else}
                                                <button type="button"
                                                    class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                                    onclick={() => containerAction(container.id, 'stop')}
                                                    title="Stop container" aria-label="Stop container">
                                                    <Reicon name="stop-circle" class="size-3.5" />
                                                </button>
                                            {/if}
                                        {/if}
                                    </div>
                                </div>
                            {/each}
                        </div>
                    {:else}
                        <div class="p-6">
                            <Empty size="sm" title={search.trim() !== '' ? 'No matching containers' : 'No unmanaged containers'}
                                description={search.trim() !== '' ? 'Try another name or clear the search.' : 'All detected Docker containers are managed by Coolify.'}
                                iconName="servers" />
                        </div>
                    {/if}
                    {#if total > 0}
                        <TablePagination {from} {to} {total} currentPage={pageNumber} {lastPage}
                            onprevious={() => (currentPage = pageNumber - 1)} onnext={() => (currentPage = pageNumber + 1)}>
                            {#snippet pageSize()}
                                <PageSizeSelect storageKey="coolify.page-size.server-resources" selected={perPage}
                                    onapply={(size) => { perPage = Math.max(1, Math.min(100, size)); currentPage = 1; }} />
                            {/snippet}
                        </TablePagination>
                    {/if}
                </div>
                <TableLoading loading={false} text="Searching resources..." />
            </div>
        </SettingsSection>
    </div>
</ServerLayout>
