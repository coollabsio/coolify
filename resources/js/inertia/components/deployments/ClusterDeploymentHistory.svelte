<script lang="ts">
    // livewire/project/cluster-application/partials/deployment-history.blade.php: the deployments, the builds that
    // deployed nothing, and the Sentinel events of a cluster application, with search, filters, sort, and pages. The view
    // state is in this component; `refresh` asks the server for the page of that state. Beside a log (`selectedUuid`) the
    // table folds into one column on 2xl screens. A click on a row opens its log without a visit.
    import { onDestroy } from 'svelte';
    import type { SectionRefresh } from '@/components/resource/section';
    import Empty from '@/components/ui/Empty.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import TableFilter from '@/components/ui/table/Filter.svelte';
    import TableSearch from '@/components/ui/table/Search.svelte';
    import TableSort from '@/components/ui/table/Sort.svelte';
    import TableToolbar from '@/components/ui/table/Toolbar.svelte';
    import { submitConfirmation } from '@/lib/confirmation';
    import type { ClusterDeploymentPage, ClusterDeploymentRow, ClusterFilterOption } from './clusterTypes';

    let { history, filterOptions, rollbackUrl, selectedUuid = null, refresh }: {
        history: ClusterDeploymentPage;
        filterOptions: { status: ClusterFilterOption[]; server: ClusterFilterOption[] };
        rollbackUrl: string;
        selectedUuid?: string | null;
        refresh: SectionRefresh;
    } = $props();

    let searchText = $state('');
    let filters = $state<string[]>([]);
    let sort = $state<'newest' | 'oldest'>('newest');
    let pending = $state<'search' | 'table' | null>(null);
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    let action = 0;

    const embedded = $derived(selectedUuid !== null);
    // Whether the shown rows are filtered: the text of the empty table changes together with the rows.
    let filtered = $state(false);

    async function show(page: number, kind: 'search' | 'table' = 'table'): Promise<void> {
        const query = new URLSearchParams({ page: String(page), sort });
        const search = searchText.trim();
        if (search !== '') {
            query.set('search', search.slice(0, 200));
        }
        filters.forEach((filter) => query.append('filters[]', filter));
        const nextFiltered = search !== '' || filters.length > 0;
        const id = ++action;
        pending = kind;
        const shown = await refresh({ query: `?${query}` });
        if (id !== action) {
            return;
        }
        pending = null;
        if (shown) {
            filtered = nextFiltered;
        }
    }

    // wire:model.live.debounce.300ms.
    function onSearchInput(): void {
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => show(1, 'search'), 300);
    }
    onDestroy(() => clearTimeout(searchTimer));

    function toggleFilter(value: string): void {
        filters = filters.includes(value) ? filters.filter((filter) => filter !== value) : [...filters, value];
        show(1);
    }

    function select(event: MouseEvent, row: ClusterDeploymentRow): void {
        if (row.href === null || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) {
            return;
        }
        event.preventDefault();
        refresh({ pathname: row.href });
    }

    const dot = (type: string): string =>
        ({ success: 'bg-emerald-500', warning: 'bg-warning motion-safe:animate-pulse', error: 'bg-red-500' })[type] ?? 'bg-neutral-400 dark:bg-neutral-500';

    const summary = (row: ClusterDeploymentRow): string =>
        [row.source, row.statusType === 'error' ? row.status : null, row.duration !== '-' ? row.duration : null, row.node].filter(Boolean).join(' · ');
</script>

{#snippet check()}
    <svg class="size-3.5 shrink-0" viewBox="0 0 24 24" fill="none">
        <path d="m4.5 12.75 6 6 9-13.5" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" />
    </svg>
{/snippet}

<SettingsSection id="cluster-application-deployments" title="Deployment history" flush
    helper="A deploy of a Git application builds the image first, then deploys it to each server. Open a deploy to see its build and deploy logs.">
    <TableToolbar class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
        {#snippet search()}
            <TableSearch placeholder="Search deployments" loading={pending === 'search'} bind:value={searchText} oninput={onSearchInput} />
        {/snippet}
        <TableFilter activeCount={filters.length} onreset={() => { filters = []; show(1); }}>
            {#each [{ label: 'Status', options: filterOptions.status }, { label: 'Server', options: filterOptions.server }] as group (group.label)}
                {#if group.options.length > 0}
                    <span class="px-2 pb-1 pt-2 text-[10px] font-medium uppercase tracking-wider text-neutral-400 dark:text-fg-faint">{group.label}</span>
                    {#each group.options as option (option.value)}
                        {@const selected = filters.includes(option.value)}
                        <button type="button" class="listbox-option" role="option" aria-selected={selected ? 'true' : 'false'} onclick={() => toggleFilter(option.value)}>
                            <span class="truncate">{option.label}</span>
                            <span class={['flex size-4 shrink-0 items-center justify-center rounded-[5px] border', selected ? 'border-coollabs bg-coollabs text-white dark:border-brand dark:bg-brand dark:text-white' : 'border-neutral-300 bg-white dark:border-white/[0.14] dark:bg-white/[0.045]']}>
                                {#if selected}
                                    <svg class="size-3" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                                        <path d="m2.25 6.15 2.35 2.3 5.15-5" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
                                    </svg>
                                {/if}
                            </span>
                        </button>
                    {/each}
                {/if}
            {/each}
        </TableFilter>
        <TableSort>
            {#snippet children(close)}
                {#each [['newest', 'Newest first'], ['oldest', 'Oldest first']] as const as [value, label] (value)}
                    <button type="button" class="listbox-option" role="option" aria-selected={sort === value ? 'true' : 'false'}
                        onclick={() => { sort = value; close(); show(1); }}>
                        <span>{label}</span>
                        {#if sort === value}{@render check()}{/if}
                    </button>
                {/each}
            {/snippet}
        </TableSort>
    </TableToolbar>
    {#if history.total > 0}
        <div class={['data-table relative w-full transition-opacity', pending && 'opacity-50 pointer-events-none']}>
            <div class={['deployment-table-scroll deployment-table-compact', embedded && 'deployment-table-embedded']}>
                <div class="data-table-header deployment-table-grid rounded-none!">
                    <span>Source</span>
                    <span>Revision</span>
                    <span>Duration</span>
                    <span>Server</span>
                    <span class="text-right">Status</span>
                </div>

                {#each history.rows as row (`${row.kind}-${row.uuid}`)}
                    {@const link = { href: row.href ?? undefined, onclick: (event: MouseEvent) => select(event, row) }}
                    <div class={['data-table-row deployment-table-row deployment-table-grid group relative border-b border-neutral-200 text-[13px] text-neutral-600 hover:text-neutral-950 dark:border-white/[0.08] dark:text-fg-dim dark:hover:text-white', selectedUuid === row.uuid && 'data-table-row-active']}>
                        <a {...link}>{row.source}</a>
                        <span class="min-w-0">
                            {#if row.revision}
                                <span class="flex min-w-0 items-center gap-2">
                                    {#if row.commitUrl}
                                        <a href={row.commitUrl} target="_blank" rel="noopener noreferrer" title="Open the commit"
                                            class="relative z-10 shrink-0 font-mono text-xs text-neutral-950 underline decoration-neutral-400 underline-offset-2 dark:text-fg dark:decoration-neutral-600">{row.revision}</a>
                                    {:else}
                                        <span class="shrink-0 font-mono text-xs text-neutral-950 dark:text-fg">{row.revision}</span>
                                    {/if}
                                    <span class="truncate text-neutral-500 group-hover:text-neutral-950 dark:text-fg-faint dark:group-hover:text-white" title={row.imageTitle ?? ''}>{row.image}</span>
                                    {#if row.rollbackDeploymentUuid}
                                        <span class="relative z-10 ml-auto shrink-0">
                                            <ModalConfirmation title="Roll back to this revision?" buttonTitle="Rollback"
                                                warningMessage="The application restarts with the image of this deployment. A later deploy or rollback can change it again."
                                                actions={[
                                                    `A new revision with the image of this deployment (${row.revision}) deploys on every server of the application.`,
                                                    'Environment variables, secrets, the start command, resource limits, volumes, and the health check keep their current values.',
                                                    'Volume data is not rolled back.',
                                                    'When no server keeps the image anymore, Coolify builds the same commit again before it deploys.',
                                                ]}
                                                confirmWithText={false} confirmWithPassword={false} step2ButtonText="Roll back"
                                                onsubmit={(payload) => submitConfirmation(rollbackUrl, payload, { data: { deployment_uuid: row.rollbackDeploymentUuid }, reload: () => refresh() })}>
                                                {#snippet trigger()}
                                                    <button type="button" class="icon-button" title="Roll back to this revision" aria-label="Roll back to this revision">
                                                        <Reicon name="time-back" class="size-3.5" />
                                                    </button>
                                                {/snippet}
                                            </ModalConfirmation>
                                        </span>
                                    {/if}
                                </span>
                            {:else if row.image}
                                <!-- A build that failed before it read the commit has no revision yet. -->
                                <span class="block truncate text-neutral-500 group-hover:text-neutral-950 dark:text-fg-faint dark:group-hover:text-white" title={row.imageTitle ?? ''}>{row.image}</span>
                            {:else}
                                <span class="text-neutral-400 dark:text-fg-faint">-</span>
                            {/if}
                            {#if embedded}
                                <span class="mt-0.5 hidden truncate text-xs text-neutral-500 group-hover:text-neutral-950 dark:text-fg-faint dark:group-hover:text-white 2xl:block">{summary(row)}</span>
                            {/if}
                        </span>
                        <a {...link} class="tabular-nums">{row.duration}</a>
                        <a {...link} class="truncate">{row.node ?? '-'}</a>
                        <a {...link} class="flex items-center justify-end gap-2 pr-1 tabular-nums" title="{row.status} · {row.createdAt}">
                            <span>{row.age}</span>
                            <span class={['size-2 shrink-0 rounded-full', dot(row.statusType)]}></span>
                        </a>
                        <!-- svelte-ignore a11y_consider_explicit_label -->
                        <a {...link} class="deployment-row-link absolute inset-0" aria-hidden="true" tabindex="-1"></a>
                    </div>
                {/each}
            </div>

            <TablePagination from={history.from} to={history.to} total={history.total} currentPage={history.currentPage} lastPage={history.lastPage}
                loading={pending === 'table'} onprevious={() => show(history.currentPage - 1)} onnext={() => show(history.currentPage + 1)} />
        </div>
    {:else if filtered}
        <Empty size="sm" title="No deployments match" description="Change the search or the filters." iconName="search" />
    {:else}
        <Empty size="sm" title="No deployments found" description="Deploy the application to create its first deployment record." iconName="layers" />
    {/if}
</SettingsSection>
