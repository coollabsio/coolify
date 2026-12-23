<script lang="ts">
    // livewire/fleet/backups.blade.php (Web\Fleet\BackupsController): the dashboard Backups tab. Which databases and
    // storages of the team have backups, and whether they work, most urgent first, with the search, the status,
    // server, and project filters, and the pages.
    import DashboardTabs, { type DashboardTab } from '@/components/dashboard/DashboardTabs.svelte';
    import ResourceLogo, { type ResourceLogoData } from '@/components/resource/ResourceLogo.svelte';
    import { requestJson } from '@/components/server/api';
    import Empty from '@/components/ui/Empty.svelte';
    import PageSizeSelect from '@/components/ui/PageSizeSelect.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import TableFilter from '@/components/ui/table/Filter.svelte';
    import TableLoading from '@/components/ui/table/Loading.svelte';
    import TableSearch from '@/components/ui/table/Search.svelte';
    import TableToolbar from '@/components/ui/table/Toolbar.svelte';
    import { visit } from '@/lib/shell.svelte';

    type Option = { value: string; label: string };
    type ListState = { search: string; servers: string[]; projects: string[]; statuses: string[]; page: number; perPage: number };
    type Row = {
        key: string;
        name: string;
        logo: ResourceLogoData | null;
        icon: string;
        url: string | null;
        place: string;
        server: string | null;
        statusLabel: string;
        badgeType: StatusBadgeType;
        notCovered: boolean;
        running: boolean;
        lastSuccess: { human: string; title: string } | null;
        schedules: number;
        enabledSchedules: number;
        destination: string;
    };
    type Listing = {
        state: ListState;
        statusOptions: { value: string; label: string; badgeType: StatusBadgeType; count: number }[];
        serverOptions: Option[];
        projectOptions: Option[];
        hasFilters: boolean;
        hasResources: boolean;
        pagination: { from: number; to: number; total: number; currentPage: number; lastPage: number };
        rows: Row[];
    };

    let { dashboardTabs, listing: initialListing, urls }: {
        dashboardTabs: DashboardTab[];
        listing: Listing;
        urls: { data: string };
    } = $props();

    // svelte-ignore state_referenced_locally (the render of mount(); each answer replaces it)
    let data = $state<Listing>(initialListing);
    // svelte-ignore state_referenced_locally
    let list = $state<ListState>({ ...initialListing.state });
    let loading = $state(false);
    let requestId = 0;
    let searchTimer: ReturnType<typeof setTimeout> | undefined;

    function params(withPage: boolean): URLSearchParams {
        const query = new URLSearchParams();
        if (list.search !== '') {
            query.set('search', list.search);
        }
        list.statuses.forEach((status, index) => query.set(`statuses[${index}]`, status));
        if (withPage) {
            list.servers.forEach((server) => query.append('servers[]', server));
            list.projects.forEach((project) => query.append('projects[]', project));
            query.set('page', String(list.page));
            query.set('perPage', String(list.perPage));
        }
        return query;
    }

    // The #[Url] properties of the Livewire component (search, statuses; not servers and projects) and the page of
    // WithPagination (?page=N, not for the first page) are in the address.
    function syncAddress(): void {
        const query = params(false);
        if (list.page > 1) {
            query.set('page', String(list.page));
        }
        for (const [key, value] of new URLSearchParams(window.location.search)) {
            if (!['search', 'page'].includes(key) && !key.startsWith('statuses')) {
                query.append(key, value);
            }
        }
        const search = query.toString();
        window.history.replaceState(window.history.state, '', `${window.location.pathname}${search ? `?${search}` : ''}`);
    }

    async function load(): Promise<void> {
        const id = ++requestId;
        loading = true;
        syncAddress();
        try {
            const next = await requestJson<Listing>(`${urls.data}?${params(true).toString()}`);
            if (next && id === requestId) {
                data = next;
                list = { ...next.state, search: list.search };
            }
        } finally {
            if (id === requestId) {
                loading = false;
            }
        }
    }

    function reload(): void {
        list.page = 1;
        load();
    }

    function onSearch(): void {
        clearTimeout(searchTimer);
        searchTimer = setTimeout(reload, 300);
    }

    function toggle(key: 'statuses' | 'servers' | 'projects', value: string): void {
        list[key] = list[key].includes(value) ? list[key].filter((item) => item !== value) : [...list[key], value];
        reload();
    }

    function resetFilters(): void {
        list.servers = [];
        list.projects = [];
        list.statuses = [];
        reload();
    }

    const groupLabel = 'px-2 pb-1 pt-2 text-[10px] font-medium uppercase tracking-wider text-neutral-400 dark:text-fg-faint';
    const muted = 'text-[11px] text-neutral-500 dark:text-fg-faint';
    const secondary = 'truncate text-[11px] text-neutral-600 dark:text-fg-dim';
    const link = 'text-[12px] font-medium text-neutral-800 underline decoration-neutral-400/40 underline-offset-4 transition-colors hover:text-neutral-950 hover:decoration-current dark:text-fg dark:decoration-white/25 dark:hover:decoration-current';
    const checkboxClass = (selected: boolean): string => selected
        ? 'flex size-4 shrink-0 items-center justify-center rounded-[5px] border border-coollabs bg-coollabs text-white dark:border-brand dark:bg-brand dark:text-white'
        : 'flex size-4 shrink-0 items-center justify-center rounded-[5px] border border-neutral-300 bg-white dark:border-white/[0.14] dark:bg-white/[0.045]';
    const activeCount = $derived(list.statuses.length + list.servers.length + list.projects.length);
</script>

{#snippet checkbox(selected: boolean)}
    <span class={checkboxClass(selected)}>
        {#if selected}
            <svg class="size-3" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                <path d="m2.25 6.15 2.35 2.3 5.15-5" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
            </svg>
        {/if}
    </span>
{/snippet}

<div class="flex w-full min-w-0 flex-col gap-6">
    <DashboardTabs tabs={dashboardTabs} active="backups" />

    <div class="min-w-0">
        <h1 class="min-w-0 text-[24px]! leading-7! font-semibold! tracking-tight!">Backups</h1>
        <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
            Which databases and storages of your team have backups, and whether they work.
        </p>
    </div>

    <div class="min-w-0 overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
        <TableToolbar class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
            {#snippet search()}
                <TableSearch placeholder="Search by name" bind:value={list.search} oninput={onSearch} loading={loading && list.search !== ''} />
            {/snippet}

            <TableFilter {activeCount} onreset={resetFilters}>
                {#snippet children()}
                    <span class={groupLabel}>Status</span>
                    {#each data.statusOptions as option (option.value)}
                        {@const selected = list.statuses.includes(option.value)}
                        <button type="button" class="listbox-option" role="option" aria-selected={selected ? 'true' : 'false'}
                            onclick={() => toggle('statuses', option.value)}>
                            <StatusBadge type={option.badgeType} label={option.label} size="sm" />
                            <span class="flex shrink-0 items-center gap-2">
                                <span class="text-[11px] tabular-nums text-neutral-500 dark:text-fg-faint">{option.count.toLocaleString('en-US')}</span>
                                {@render checkbox(selected)}
                            </span>
                        </button>
                    {/each}
                    {#if data.serverOptions.length > 0}
                        <span class={groupLabel}>Server</span>
                        {#each data.serverOptions as option (option.value)}
                            {@const selected = list.servers.includes(option.value)}
                            <button type="button" class="listbox-option" role="option" aria-selected={selected ? 'true' : 'false'}
                                onclick={() => toggle('servers', option.value)}>
                                <span class="truncate" title={option.label}>{option.label}</span>
                                {@render checkbox(selected)}
                            </button>
                        {/each}
                    {/if}
                    {#if data.projectOptions.length > 0}
                        <span class={groupLabel}>Project</span>
                        {#each data.projectOptions as option (option.value)}
                            {@const selected = list.projects.includes(option.value)}
                            <button type="button" class="listbox-option" role="option" aria-selected={selected ? 'true' : 'false'}
                                onclick={() => toggle('projects', option.value)}>
                                <span class="truncate" title={option.label}>{option.label}</span>
                                {@render checkbox(selected)}
                            </button>
                        {/each}
                    {/if}
                {/snippet}
            </TableFilter>
        </TableToolbar>

        <div class="relative">
            <TableLoading {loading} />

            {#if data.rows.length === 0}
                {#if !data.hasResources}
                    <Empty size="sm" iconName="database" title="Nothing to back up yet"
                        description="Databases of your team and storages with a backup schedule show here." />
                {:else if data.hasFilters}
                    <Empty size="sm" title="No matching backups" description="Try other filters, or reset them." />
                {/if}
            {:else}
                <div class="data-table">
                    <div class="data-table-header backups-fleet-grid">
                        <span>Resource</span>
                        <span class="backups-fleet-secondary">Server</span>
                        <span>Status</span>
                        <span class="backups-fleet-tertiary">Last success</span>
                        <span class="backups-fleet-secondary">Destination</span>
                        <span class="backups-fleet-secondary">Schedules</span>
                        <span class="backups-fleet-tertiary">Action</span>
                    </div>
                    {#each data.rows as row (row.key)}
                        <div class="data-table-row backups-fleet-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.08]">
                            <div class="flex min-w-0 items-center gap-2">
                                <span class="flex size-5 shrink-0 items-center justify-center overflow-hidden rounded text-neutral-500 dark:text-fg-dim">
                                    <ResourceLogo logo={row.logo} icon={row.icon} iconClass="size-3.5" />
                                </span>
                                <div class="min-w-0">
                                    {#if row.url}
                                        <a href={row.url} use:visit
                                            class="block min-w-0 truncate text-[12px] font-medium text-neutral-950 hover:underline dark:text-fg"
                                            title={row.name}>{row.name}</a>
                                    {:else}
                                        <span class="block min-w-0 truncate text-[12px] font-medium text-neutral-950 dark:text-fg"
                                            title={row.name}>{row.name}</span>
                                    {/if}
                                    <span class="block truncate {muted}" title={row.place}>{row.place}</span>
                                </div>
                            </div>

                            <span class="backups-fleet-secondary {secondary}" title={row.server ?? ''}>{row.server ?? ''}</span>

                            <div class="flex min-w-0 flex-col items-start justify-center gap-0.5">
                                <StatusBadge type={row.badgeType} label={row.statusLabel} />
                                {#if row.running}
                                    <span class={muted}>Running now</span>
                                {/if}
                            </div>

                            <span class="backups-fleet-tertiary {muted}" title={row.lastSuccess?.title}>
                                {#if row.lastSuccess}
                                    {row.lastSuccess.human}
                                {:else if row.schedules > 0}
                                    Never
                                {:else}
                                    -
                                {/if}
                            </span>

                            <span class="backups-fleet-secondary {secondary}">{row.destination}</span>

                            <span class="backups-fleet-secondary {secondary} tabular-nums"
                                title="{row.enabledSchedules} of {row.schedules} enabled">{row.enabledSchedules}/{row.schedules}</span>

                            <span class="backups-fleet-tertiary min-w-0">
                                {#if row.url}
                                    <a href={row.url} use:visit class={link}>{row.notCovered ? 'Add schedule' : 'Open'}</a>
                                {/if}
                            </span>
                        </div>
                    {/each}
                </div>
            {/if}
        </div>

        <TablePagination from={data.pagination.from} to={data.pagination.to} total={data.pagination.total}
            currentPage={data.pagination.currentPage} lastPage={data.pagination.lastPage} {loading}
            onprevious={() => { list.page = Math.max(1, list.page - 1); load(); }}
            onnext={() => { list.page = list.page + 1; load(); }}>
            {#snippet pageSize()}
                <PageSizeSelect selected={list.perPage} storageKey="coolify.page-size.backups-fleet"
                    onapply={(size) => { if (size !== list.perPage) { list.perPage = size; reload(); } }} />
            {/snippet}
        </TablePagination>

        <div class="border-t border-neutral-200 px-4 py-2.5 text-[12px] text-neutral-500 dark:border-white/[0.08] dark:text-fg-faint">
            Volumes and directories show here only when they have a backup schedule.
        </div>
    </div>
</div>
