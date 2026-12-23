<script lang="ts">
    // livewire/fleet/security.blade.php (Web\Fleet\SecurityController): the dashboard Security tab. The security
    // findings of the servers, resources, and team, most severe first, with the search, the severity and category
    // filters, and the pages.
    import DashboardTabs, { type DashboardTab } from '@/components/dashboard/DashboardTabs.svelte';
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

    type ListState = { search: string; severities: string[]; categories: string[]; page: number; perPage: number };
    type Row = {
        key: string;
        severity: string;
        severityLabel: string;
        badgeType: StatusBadgeType;
        title: string;
        detail: string | null;
        subject: string;
        subjectUrl: string | null;
        category: string;
        actionLabel: string;
        actionUrl: string | null;
    };
    type Listing = {
        state: ListState;
        severityOptions: { value: string; label: string; badgeType: StatusBadgeType; count: number }[];
        categoryOptions: { value: string; label: string }[];
        hasFilters: boolean;
        hasFindings: boolean;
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
        list.severities.forEach((severity, index) => query.set(`severities[${index}]`, severity));
        list.categories.forEach((category, index) => query.set(`categories[${index}]`, category));
        if (withPage) {
            query.set('page', String(list.page));
            query.set('perPage', String(list.perPage));
        }
        return query;
    }

    // The #[Url] properties of the Livewire component (search, severities, categories) and the page of
    // WithPagination (?page=N, not for the first page) are in the address.
    function syncAddress(): void {
        const query = params(false);
        if (list.page > 1) {
            query.set('page', String(list.page));
        }
        for (const [key, value] of new URLSearchParams(window.location.search)) {
            if (!['search', 'page'].includes(key) && !key.startsWith('severities') && !key.startsWith('categories')) {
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

    function toggle(key: 'severities' | 'categories', value: string): void {
        list[key] = list[key].includes(value) ? list[key].filter((item) => item !== value) : [...list[key], value];
        reload();
    }

    function resetFilters(): void {
        list.severities = [];
        list.categories = [];
        reload();
    }

    const groupLabel = 'px-2 pb-1 pt-2 text-[10px] font-medium uppercase tracking-wider text-neutral-400 dark:text-fg-faint';
    const muted = 'text-[11px] text-neutral-500 dark:text-fg-faint';
    const secondary = 'truncate text-[11px] text-neutral-600 dark:text-fg-dim';
    const link = 'text-[12px] font-medium text-neutral-800 underline decoration-neutral-400/40 underline-offset-4 transition-colors hover:text-neutral-950 hover:decoration-current dark:text-fg dark:decoration-white/25 dark:hover:decoration-current';
    const checkboxClass = (selected: boolean): string => selected
        ? 'flex size-4 shrink-0 items-center justify-center rounded-[5px] border border-coollabs bg-coollabs text-white dark:border-brand dark:bg-brand dark:text-white'
        : 'flex size-4 shrink-0 items-center justify-center rounded-[5px] border border-neutral-300 bg-white dark:border-white/[0.14] dark:bg-white/[0.045]';
    const activeCount = $derived(list.severities.length + list.categories.length);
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
    <DashboardTabs tabs={dashboardTabs} active="security" />

    <div class="min-w-0">
        <h1 class="min-w-0 text-[24px]! leading-7! font-semibold! tracking-tight!">Security</h1>
        <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
            What to fix on your servers, resources, and team, most severe first.
        </p>
    </div>

    <div class="min-w-0 overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
        <TableToolbar class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
            {#snippet search()}
                <TableSearch placeholder="Search findings" bind:value={list.search} oninput={onSearch} loading={loading && list.search !== ''} />
            {/snippet}

            <TableFilter {activeCount} onreset={resetFilters}>
                {#snippet children()}
                    <span class={groupLabel}>Severity</span>
                    {#each data.severityOptions as option (option.value)}
                        {@const selected = list.severities.includes(option.value)}
                        <button type="button" class="listbox-option" role="option" aria-selected={selected ? 'true' : 'false'}
                            onclick={() => toggle('severities', option.value)}>
                            <StatusBadge type={option.badgeType} label={option.label} size="sm" />
                            <span class="flex shrink-0 items-center gap-2">
                                <span class="text-[11px] tabular-nums text-neutral-500 dark:text-fg-faint">{option.count.toLocaleString('en-US')}</span>
                                {@render checkbox(selected)}
                            </span>
                        </button>
                    {/each}
                    <span class={groupLabel}>Category</span>
                    {#each data.categoryOptions as option (option.value)}
                        {@const selected = list.categories.includes(option.value)}
                        <button type="button" class="listbox-option" role="option" aria-selected={selected ? 'true' : 'false'}
                            onclick={() => toggle('categories', option.value)}>
                            <span class="truncate">{option.label}</span>
                            {@render checkbox(selected)}
                        </button>
                    {/each}
                {/snippet}
            </TableFilter>
        </TableToolbar>

        <div class="relative">
            <TableLoading {loading} />

            {#if data.rows.length === 0}
                {#if !data.hasFindings}
                    <Empty size="sm" iconName="check-circle" title="No findings"
                        description="Your servers, resources, and team pass every security check." />
                {:else if data.hasFilters}
                    <Empty size="sm" title="No matching findings" description="Try other filters, or reset them." />
                {/if}
            {:else}
                <div class="data-table">
                    <div class="data-table-header security-fleet-grid">
                        <span>Severity</span>
                        <span>Finding</span>
                        <span class="security-fleet-tertiary">Subject</span>
                        <span class="security-fleet-secondary">Category</span>
                        <span class="security-fleet-tertiary">Action</span>
                    </div>
                    {#each data.rows as finding (finding.key)}
                        <div class="data-table-row security-fleet-grid relative border-b border-neutral-200 last:border-b-0 dark:border-white/[0.08]">
                            <div class="flex min-w-0 items-center">
                                <StatusBadge type={finding.badgeType} label={finding.severityLabel} />
                            </div>

                            <div class="min-w-0">
                                <span class="block min-w-0 wrap-anywhere text-[12px] font-medium text-neutral-950 sm:truncate dark:text-fg"
                                    title={finding.title}>{finding.title}</span>
                                {#if finding.detail}
                                    <span class="block truncate {muted}" title={finding.detail}>{finding.detail}</span>
                                {/if}
                            </div>

                            <span class="security-fleet-tertiary min-w-0">
                                {#if finding.subjectUrl}
                                    <a href={finding.subjectUrl} use:visit
                                        class="relative z-10 block min-w-0 truncate text-[12px] text-neutral-800 hover:underline dark:text-fg-dim"
                                        title={finding.subject}>{finding.subject}</a>
                                {:else}
                                    <span class="block {secondary}" title={finding.subject}>{finding.subject}</span>
                                {/if}
                            </span>

                            <span class="security-fleet-secondary {secondary}">{finding.category}</span>

                            <span class="security-fleet-action min-w-0">
                                {#if finding.actionUrl}
                                    <a href={finding.actionUrl} use:visit class="{link} after:absolute after:inset-0"
                                        aria-label="{finding.title} — {finding.subject}">
                                        <span>{finding.actionLabel}</span>
                                    </a>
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
                <PageSizeSelect selected={list.perPage} storageKey="coolify.page-size.security-fleet"
                    onapply={(size) => { if (size !== list.perPage) { list.perPage = size; reload(); } }} />
            {/snippet}
        </TablePagination>
    </div>
</div>
