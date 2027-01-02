<script lang="ts" module>
    import type { StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

    export type FleetFilterGroup = {
        label: string;
        /** The filter in the list state. */
        filter: string;
        options: { value: string; label: string; badgeType?: StatusBadgeType; count?: number }[];
        /** The labels are names of the user: shown in full in a tooltip. */
        names?: boolean;
    };
</script>

<script lang="ts" generics="S extends FleetListState, D extends FleetListing<S>">
    // The card of a dashboard tab with a FleetList: the search, the Filter menu, the rows (children), and the pages.
    import type { Snippet } from 'svelte';
    import PageSizeSelect from '@/components/ui/PageSizeSelect.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import TableFilter from '@/components/ui/table/Filter.svelte';
    import FilterOption from '@/components/ui/table/FilterOption.svelte';
    import TableLoading from '@/components/ui/table/Loading.svelte';
    import TableSearch from '@/components/ui/table/Search.svelte';
    import TableToolbar from '@/components/ui/table/Toolbar.svelte';
    import type { FleetList, FleetListing, FleetListState } from './list.svelte';

    let { list, searchPlaceholder, filterGroups, pageSizeKey, actions, children, footer }: {
        list: FleetList<S, D>;
        searchPlaceholder: string;
        filterGroups: FleetFilterGroup[];
        /** The localStorage key of the page size. */
        pageSizeKey: string;
        /** Controls after the Filter menu. */
        actions?: Snippet;
        children: Snippet;
        footer?: Snippet;
    } = $props();

    const loading = $derived(list.loading);
    const pagination = $derived(list.data.pagination);
</script>

<div class="min-w-0 overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
    <TableToolbar class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
        {#snippet search()}
            <TableSearch placeholder={searchPlaceholder} bind:value={list.state.search} oninput={list.onSearch} loading={loading && list.state.search !== ''} />
        {/snippet}

        <TableFilter activeCount={list.activeCount} onreset={() => list.resetFilters()}>
            {#snippet children()}
                {#each filterGroups as group (group.filter)}
                    {#if group.options.length > 0}
                        <span class="px-2 pb-1 pt-2 text-[10px] font-medium uppercase tracking-wider text-neutral-400 dark:text-fg-faint">{group.label}</span>
                        {#each group.options as option (option.value)}
                            <FilterOption selected={list.isSelected(group.filter, option.value)} count={option.count}
                                onclick={() => list.toggle(group.filter, option.value)}>
                                {#if option.badgeType}
                                    <StatusBadge type={option.badgeType} label={option.label} size="sm" />
                                {:else}
                                    <span class="truncate" title={group.names ? option.label : undefined}>{option.label}</span>
                                {/if}
                            </FilterOption>
                        {/each}
                    {/if}
                {/each}
            {/snippet}
        </TableFilter>
        {@render actions?.()}
    </TableToolbar>

    <div class="relative">
        <TableLoading {loading} />
        {@render children()}
    </div>

    <TablePagination from={pagination.from} to={pagination.to} total={pagination.total}
        currentPage={pagination.currentPage} lastPage={pagination.lastPage} {loading}
        onprevious={() => list.goTo(list.state.page - 1)} onnext={() => list.goTo(list.state.page + 1)}>
        {#snippet pageSize()}
            <PageSizeSelect selected={list.state.perPage} storageKey={pageSizeKey} onapply={(size) => list.setPageSize(size)} />
        {/snippet}
    </TablePagination>

    {@render footer?.()}
</div>
