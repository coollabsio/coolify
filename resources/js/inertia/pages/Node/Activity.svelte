<script lang="ts">
    // livewire/node/activity.blade.php (Livewire\Node\Activity).
    import { untrack } from 'svelte';
    import NodeLayout from '@/components/cluster/NodeLayout.svelte';
    import type { NodeLayoutData } from '@/components/cluster/types';
    import { nodeAction } from '@/components/node/action';
    import { requestJson } from '@/components/server/api';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import Filter from '@/components/ui/table/Filter.svelte';
    import Loading from '@/components/ui/table/Loading.svelte';
    import Toolbar from '@/components/ui/table/Toolbar.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import { toast } from '@/lib/toast';

    type Option = { value: string; label: string };
    /** NodeActivityList::page(). */
    type ActivityData = {
        rows: {
            uuid: string; action: string; actionHref: string | null; application: string | null; applicationHref: string | null;
            status: string; statusType: StatusBadgeType; error: string | null; canRecover: boolean; requestedBy: string;
            createdAt: string; created: string;
        }[];
        applicationOptions: Option[];
        statusOptions: Option[];
        hasActiveFilter: boolean;
        pagination: { total: number; currentPage: number; lastPage: number; from: number; to: number };
    };
    type Filters = { statuses: string[]; applications: string[] };

    let { nodeLayout, canUpdate, activity: initialActivity, urls }: {
        nodeLayout: NodeLayoutData;
        canUpdate: boolean;
        activity: ActivityData;
        urls: { list: string; retry: string };
    } = $props();

    let activity = $state.raw(untrack(() => initialActivity));
    let filters = $state<Filters>({ statuses: [], applications: [] });
    let loading = $state<'refresh' | 'filter' | 'page' | null>(null);
    let recovering = $state<string | null>(null);
    let request = 0;

    /** Reads one page of the list. A newer request makes the answer of an older one void. */
    async function load(reason: 'refresh' | 'filter' | 'page', page: number): Promise<boolean> {
        const current = ++request;
        loading = reason;
        const query = new URLSearchParams({ page: String(page) });
        filters.statuses.forEach((status) => query.append('statuses[]', status));
        filters.applications.forEach((application) => query.append('applications[]', application));
        const answer = await requestJson<ActivityData>(`${urls.list}?${query}`);
        if (current !== request) {
            return false;
        }
        loading = null;
        if (answer) {
            activity = answer;
        }
        return answer !== null;
    }

    async function refresh(): Promise<void> {
        if (await load('refresh', activity.pagination.currentPage)) {
            toast('info', 'Info', 'Activity refreshed.');
        }
    }

    function toggleFilter(group: keyof Filters, value: string): void {
        const selected = filters[group];
        filters[group] = selected.includes(value) ? selected.filter((item) => item !== value) : [...selected, value];
        void load('filter', 1);
    }

    function clearFilters(): void {
        filters = { statuses: [], applications: [] };
        void load('filter', 1);
    }

    /** retryOperation(): sends an operation whose result is uncertain to Sentinel again. */
    async function recover(operation: string): Promise<void> {
        recovering = operation;
        await nodeAction(urls.retry, { operation });
        recovering = null;
        await load('refresh', activity.pagination.currentPage);
    }

    const filterGroups = $derived([
        { key: 'statuses' as const, label: 'Status', options: activity.statusOptions },
        { key: 'applications' as const, label: 'Application', options: activity.applicationOptions },
    ].filter((group) => group.options.length > 0));
</script>

<NodeLayout {nodeLayout} activeMenu="activity">
    <SettingsSection id="node-activity-section" title="Activity" flush
        helper="Deploy, lifecycle, move, and server operations on this server. Background checks only appear when they fail.">
        {#snippet actions()}
            <Button title="Refresh activity" loading={loading === 'refresh' && recovering === null} onclick={refresh}>
                <Reicon name="refresh" class="size-3.5" />
                Refresh
            </Button>
        {/snippet}

        <Toolbar class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
            <Filter activeCount={filters.statuses.length + filters.applications.length} onreset={clearFilters}>
                {#each filterGroups as group (group.key)}
                    <span class="px-2 pb-1 pt-2 text-[10px] font-medium uppercase tracking-wider text-neutral-400 dark:text-fg-faint">{group.label}</span>
                    {#each group.options as option (option.value)}
                        {@const selected = filters[group.key].includes(option.value)}
                        <button type="button" class="listbox-option" role="option" aria-selected={selected} onclick={() => toggleFilter(group.key, option.value)}>
                            <span class="truncate" title={option.label}>{option.label}</span>
                            <span class={['flex size-4 shrink-0 items-center justify-center rounded-[5px] border',
                                selected
                                    ? 'border-coollabs bg-coollabs text-white dark:border-warning dark:bg-warning dark:text-black'
                                    : 'border-neutral-300 bg-white dark:border-white/[0.14] dark:bg-white/[0.045]']}>
                                {#if selected}
                                    <svg class="size-3" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                                        <path d="m2.25 6.15 2.35 2.3 5.15-5" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
                                    </svg>
                                {/if}
                            </span>
                        </button>
                    {/each}
                {/each}
            </Filter>
        </Toolbar>

        {#if activity.rows.length > 0}
            <div class={['data-table relative w-full transition-opacity', (loading === 'filter' || loading === 'page') && 'opacity-50 pointer-events-none']}>
                <Loading loading={loading === 'filter'} text="Filtering activity..." class="rounded-lg" />
                <div class="data-table-header node-activity-table-grid rounded-none!">
                    <span>Action</span>
                    <span class="hidden md:block">Application</span>
                    <span>Status</span>
                    <span class="hidden md:block">Requested by</span>
                    <span class="hidden md:block">Time</span>
                </div>

                {#each activity.rows as row (row.uuid)}
                    <div data-node-activity-row
                        class="data-table-row node-activity-table-grid border-b border-neutral-200 text-[13px] text-neutral-600 last:border-b-0 dark:border-white/[0.08] dark:text-fg-dim">
                        <div class="min-w-0">
                            {#if row.actionHref}
                                <AppLink href={row.actionHref} class="block truncate font-medium text-black hover:underline dark:text-fg">{row.action}</AppLink>
                            {:else}
                                <span class="block truncate font-medium text-black dark:text-fg" title={row.error || undefined}>{row.action}</span>
                            {/if}
                            <span class="mt-0.5 block truncate text-[12px] text-neutral-500 md:hidden dark:text-fg-faint">
                                {[row.application, row.created].filter(Boolean).join(' · ')}
                            </span>
                        </div>
                        <div class="hidden min-w-0 md:block">
                            {#if row.applicationHref}
                                <AppLink href={row.applicationHref} class="block truncate hover:underline">{row.application}</AppLink>
                            {:else}
                                <span class="block truncate">{row.application ?? '-'}</span>
                            {/if}
                        </div>
                        <div class="flex min-w-0 items-center gap-2">
                            <StatusBadge status={row.status} type={row.statusType} title={row.error ?? undefined} />
                            {#if row.canRecover && canUpdate}
                                <Button class="h-6! px-2! text-xs!" loading={recovering === row.uuid} onclick={() => recover(row.uuid)}>Recover</Button>
                            {/if}
                        </div>
                        <span class="hidden truncate md:block">{row.requestedBy}</span>
                        <span class="hidden md:block" title={row.createdAt}>{row.created}</span>
                    </div>
                {/each}

                {#if activity.pagination.lastPage > 1}
                    <TablePagination {...activity.pagination} loading={loading === 'page'}
                        onprevious={() => load('page', activity.pagination.currentPage - 1)}
                        onnext={() => load('page', activity.pagination.currentPage + 1)} />
                {/if}
            </div>
        {:else if activity.hasActiveFilter}
            <div class="p-4">
                <Empty size="sm" title="No matching activity" description="No operations match the selected filters." iconName="filter" />
            </div>
        {:else}
            <div class="p-4">
                <Empty size="sm" title="No activity yet" description="Deployments, lifecycle actions, and moves on this server appear here." iconName="time-back" />
            </div>
        {/if}
    </SettingsSection>
</NodeLayout>
