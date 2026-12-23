<script lang="ts">
    // livewire/project/application/deployment/index.blade.php (Livewire Project\Application\Deployment\Index): the
    // deployment history with search, filters, sort, and pages. `embedded` is the history next to the logs of the
    // deployment page: its links select a deployment (onselect) instead of opening it. The search, the filters, the
    // sort, and the page are client state; each change and the live refresh of the first page (DeploymentQueueChanged
    // of the team, or every 5 s without Reverb) read DeploymentController::history().
    import { onDestroy, onMount, untrack } from 'svelte';
    import { page } from '@inertiajs/svelte';
    import { listenTeamEvent } from '@/components/server/api';
    import { livePoll } from '@/lib/livePoll';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import PageSizeSelect from '@/components/ui/PageSizeSelect.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import TableFilter from '@/components/ui/table/Filter.svelte';
    import TableLoading from '@/components/ui/table/Loading.svelte';
    import TableSearch from '@/components/ui/table/Search.svelte';
    import TableSort from '@/components/ui/table/Sort.svelte';
    import SortHeader from '@/components/ui/table/SortHeader.svelte';
    import TableToolbar from '@/components/ui/table/Toolbar.svelte';
    import type { DeploymentUrls, FilterOption, HistoryPage, HistoryProps } from './types';

    let {
        history,
        urls,
        embedded = false,
        selectedUuid = null,
        onselect,
    }: {
        history: HistoryProps;
        urls: DeploymentUrls;
        embedded?: boolean;
        selectedUuid?: string | null;
        /** The embedded history: swaps the logs to another deployment. */
        onselect?: (uuid: string) => Promise<void>;
    } = $props();

    type Action = 'page' | 'filter' | 'sort' | 'search' | 'take' | 'poll';

    // svelte-ignore state_referenced_locally (the first page of the server; later pages come from history())
    let current = $state<HistoryPage>(history);
    const options = $derived(history.options);
    let searchText = $state('');
    let filters = $state<string[]>([]);
    // svelte-ignore state_referenced_locally
    let pullRequestId = $state<string | null>(history.pullRequestId);
    let sort = $state<'newest' | 'oldest'>('newest');
    // svelte-ignore state_referenced_locally
    let skip = $state(history.skip);
    // svelte-ignore state_referenced_locally
    let take = $state(history.take);
    let pending = $state<Action | null>(null);
    let selecting = $state<string | null>(null);
    let requestId = 0;

    const activeCount = $derived(filters.length + (pullRequestId ? 1 : 0));
    const hasActiveQuery = $derived(searchText.trim() !== '' || activeCount > 0);
    const filterValues = $derived(new Set([...options.statusFilterOptions, ...options.sourceFilterOptions, ...options.serverFilterOptions].map((option) => option.value)));

    /** The render() of the component: one page for the current state. */
    async function load(action: Action): Promise<void> {
        // A poll waits for a running action and never drops its answer, like a Livewire poll behind an action.
        if (action === 'poll' && pending !== null) {
            return;
        }
        const id = action === 'poll' ? requestId : ++requestId;
        if (action !== 'poll') {
            pending = action;
        }
        const query = new URLSearchParams({ skip: String(skip), take: String(take), search: searchText, sort });
        if (pullRequestId) {
            query.set('pull_request_id', pullRequestId);
        }
        filters.forEach((filter) => query.append('filters[]', filter));
        try {
            const response = await fetch(`${urls.history}?${query}`, { headers: { Accept: 'application/json', 'X-Requested-With': 'XMLHttpRequest' }, credentials: 'same-origin' });
            if (id !== requestId) {
                return;
            }
            if (response.ok) {
                const body = (await response.json()) as HistoryPage;
                if (id === requestId) {
                    current = body;
                }
            }
        } catch {
            // A failed poll keeps the rows, like a failed Livewire poll.
        } finally {
            if (id === requestId) {
                pending = null;
            }
        }
    }

    function resetPagination(): void {
        skip = 0;
    }

    /** Livewire $queryString = ['pull_request_id']. */
    function syncQueryString(): void {
        if (embedded) {
            return;
        }
        const url = new URL(window.location.href);
        if (pullRequestId) {
            url.searchParams.set('pull_request_id', pullRequestId);
        } else {
            url.searchParams.delete('pull_request_id');
        }
        window.history.replaceState(window.history.state, '', url);
    }

    function toggleFilter(filter: string): void {
        if (!filterValues.has(filter)) {
            return;
        }
        filters = filters.includes(filter) ? filters.filter((value) => value !== filter) : [...filters, filter];
        pullRequestId = null;
        syncQueryString();
        resetPagination();
        load('filter');
    }

    function setPullRequestFilter(value: string): void {
        if (!options.pullRequestOptions.some((option) => option.value === value)) {
            return;
        }
        pullRequestId = value === '' ? null : value;
        filters = [];
        syncQueryString();
        resetPagination();
        load('filter');
    }

    function clearFilter(): void {
        pullRequestId = null;
        filters = [];
        syncQueryString();
        resetPagination();
        load('filter');
    }

    function setSort(value: string): void {
        if (value !== 'newest' && value !== 'oldest') {
            return;
        }
        sort = value;
        resetPagination();
        load('sort');
    }

    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    // wire:model.live.debounce.300ms="search"; updatedSearch() resets the page.
    function onSearchInput(): void {
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => {
            resetPagination();
            load('search');
        }, 300);
    }

    function goToPage(target: number): void {
        const lastPage = Math.max(1, Math.ceil(current.total / take));
        skip = (Math.max(1, Math.min(target, lastPage)) - 1) * take;
        load('page');
    }

    function previousPage(): void {
        skip = Math.max(0, skip - take);
        load('page');
    }

    /** updatedDefaultTake(): 1..100, back to the first page. */
    function setTake(value: number): void {
        take = Math.max(1, Math.min(100, value));
        skip = 0;
        load('take');
    }

    // The live refresh of the first page (wire:poll.5000ms only while skip is 0): DeploymentQueueChanged of the team
    // (it names no deployment, so members without access to an application learn nothing about it) and the
    // ServiceChecked team event, or every 5 s without Reverb.
    let stopPolling: () => void = () => {};
    onMount(() => {
        const teamId = (page.props.auth as { team?: { id: number } | null } | undefined)?.team?.id;
        stopPolling = livePoll({
            refresh: () => {
                if (skip === 0) {
                    void load('poll');
                }
            },
            interval: 5000,
            // The duration of a running deployment comes from the server, so it needs the 5 s poll also with Reverb.
            keepPolling: () => current.rows.some((deployment) => deployment.status === 'in_progress'),
            listen: (refresh) => [
                listenTeamEvent(teamId, 'DeploymentQueueChanged', refresh),
                listenTeamEvent(teamId, 'ServiceChecked', () => void load('poll')),
            ],
        });
    });
    onDestroy(() => {
        clearTimeout(searchTimer);
        stopPolling();
    });

    // Livewire Index::mount(): an invalid ?pull_request_id= was cleared on the server (the toast is a flash).
    $effect(() => {
        void history;
        untrack(() => {
            current = history;
        });
    });

    // The embedded history fits as many rows as the column has room for on 2xl screens, else 3 (fit() of the Blade).
    let root = $state<HTMLDivElement>();
    function fit(): void {
        const scroll = root?.querySelector<HTMLElement>('.deployment-table-scroll');
        const header = scroll?.querySelector<HTMLElement>('.data-table-header');
        const row = scroll?.querySelector<HTMLElement>('.data-table-row');
        if (!scroll || !header || !row) {
            return;
        }
        const fitted = window.matchMedia('(min-width: 1536px)').matches ? Math.max(1, Math.floor((scroll.clientHeight - header.offsetHeight) / row.offsetHeight)) : 3;
        if (fitted !== take) {
            setTake(fitted);
        }
    }
    $effect(() => {
        if (!embedded || !root) {
            return;
        }
        let timer: ReturnType<typeof setTimeout> | undefined;
        const observer = new ResizeObserver(() => {
            clearTimeout(timer);
            timer = setTimeout(fit, 100);
        });
        observer.observe(root);
        return () => {
            clearTimeout(timer);
            observer.disconnect();
        };
    });
    $effect(() => {
        if (embedded && current) {
            requestAnimationFrame(fit);
        }
    });

    async function select(event: MouseEvent, uuid: string): Promise<void> {
        if (!embedded || !onselect || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) {
            return;
        }
        event.preventDefault();
        event.stopPropagation();
        selecting = uuid;
        try {
            await onselect(uuid);
        } finally {
            selecting = null;
        }
    }

    const tableBusy = $derived(pending === 'page' || pending === 'filter' || pending === 'sort');
    const navigate = $derived(!embedded);
</script>

{#snippet checkboxOption(option: FilterOption, truncate: boolean)}
    {@const selected = filters.includes(option.value)}
    <button type="button" class="listbox-option" role="option" aria-selected={selected ? 'true' : 'false'} onclick={() => toggleFilter(option.value)}>
        <span class={truncate ? 'truncate' : undefined}>{option.label}</span>
        <span class={['flex size-4 shrink-0 items-center justify-center rounded-[5px] border', selected ? 'border-coollabs bg-coollabs text-white dark:border-brand dark:bg-brand dark:text-white' : 'border-neutral-300 bg-white dark:border-white/[0.14] dark:bg-white/[0.045]']}>
            {#if selected}
                <svg class="size-3" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                    <path d="m2.25 6.15 2.35 2.3 5.15-5" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
                </svg>
            {/if}
        </span>
    </button>
{/snippet}

{#snippet groupLabel(label: string)}
    <span class="px-2 pb-1 pt-2 text-[10px] font-medium uppercase tracking-wider text-neutral-400 dark:text-fg-faint">{label}</span>
{/snippet}

{#snippet check()}
    <svg class="size-3.5 shrink-0" viewBox="0 0 24 24" fill="none">
        <path d="m4.5 12.75 6 6 9-13.5" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" />
    </svg>
{/snippet}

<div bind:this={root} class={['application-settings-form min-w-0', embedded && 'deployment-history-fit']}>
    <SettingsSection title="Deployment history" helper="Search, filter, and open a deployment to inspect its build logs." flush>
        <TableToolbar class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
            {#snippet search()}
                <TableSearch placeholder="Search deployments" loading={pending === 'search'} bind:value={searchText} oninput={onSearchInput} />
            {/snippet}
            <TableFilter {activeCount} activeText={pullRequestId ? `Pull request #${pullRequestId}` : null} onreset={clearFilter}>
                {#snippet children(close)}
                    {#if options.statusFilterOptions.length > 0}
                        {@render groupLabel('Status')}
                        {#each options.statusFilterOptions as option (option.value)}
                            {@render checkboxOption(option, false)}
                        {/each}
                    {/if}
                    {#if options.sourceFilterOptions.length > 0}
                        {@render groupLabel('Source')}
                        {#each options.sourceFilterOptions as option (option.value)}
                            {@render checkboxOption(option, false)}
                        {/each}
                    {/if}
                    {#if options.serverFilterOptions.length > 0}
                        {@render groupLabel('Server')}
                        {#each options.serverFilterOptions as option (option.value)}
                            {@render checkboxOption(option, true)}
                        {/each}
                    {/if}
                    {#if options.pullRequestOptions.length > 1}
                        {@render groupLabel('Pull request')}
                        {#each options.pullRequestOptions.slice(1) as option (option.value)}
                            <button type="button" class="listbox-option" role="option" aria-selected={pullRequestId === option.value ? 'true' : 'false'}
                                onclick={() => { setPullRequestFilter(option.value); close(); }}>
                                <span>{option.label}</span>
                                {#if pullRequestId === option.value}
                                    {@render check()}
                                {/if}
                            </button>
                        {/each}
                    {/if}
                {/snippet}
            </TableFilter>
            <!-- The Started header sorts the full table; the embedded history has no such header. -->
            {#if embedded}
                <TableSort>
                    {#snippet children(close)}
                        {#each [['newest', 'Newest first'], ['oldest', 'Oldest first']] as [sortValue, sortLabel] (sortValue)}
                            <button type="button" class="listbox-option" role="option" aria-selected={sort === sortValue ? 'true' : 'false'}
                                onclick={() => { setSort(sortValue); close(); }}>
                                <span>{sortLabel}</span>
                                {#if sort === sortValue}
                                    {@render check()}
                                {/if}
                            </button>
                        {/each}
                    {/snippet}
                </TableSort>
            {/if}
        </TableToolbar>

        {#if current.rows.length > 0}
            <div class={['data-table relative w-full transition-opacity', tableBusy && 'opacity-50 pointer-events-none']}>
                <TableLoading loading={pending === 'filter'} text="Filtering deployments..." class="rounded-lg" />
                <div class={['deployment-table-scroll', embedded && 'deployment-table-embedded']}>
                    <div class="data-table-header deployment-table-grid rounded-none!">
                        {#if !embedded}
                            <span>Status</span>
                        {/if}
                        <span>Source</span>
                        <span>Commit</span>
                        {#if !embedded}
                            <SortHeader label="Started" asc="oldest" desc="newest" first="desc" bind:sortBy={sort} loading={pending === 'sort'}
                                then={() => setSort(sort)} />
                        {/if}
                        <span>Duration</span>
                        <span>Server</span>
                        {#if embedded}
                            <span class="text-right">Status</span>
                        {/if}
                    </div>

                    {#each current.rows as deployment (deployment.uuid)}
                        {@const active = selectedUuid === deployment.uuid || selecting === deployment.uuid}
                        <div class={['data-table-row deployment-table-row deployment-table-grid group relative border-b border-neutral-200 text-[13px] text-neutral-600 hover:text-neutral-950 dark:border-white/[0.08] dark:text-fg-dim dark:hover:text-white', active && 'data-table-row-active']}
                            aria-busy={embedded ? selecting === deployment.uuid : undefined}>
                            {#if !embedded}
                                <span class="min-w-0">
                                    <StatusBadge as="button" status={deployment.statusLabel} type={deployment.statusType} spinning={deployment.status === 'in_progress'}
                                        class="table-filter-value table-filter-badge" title="Filter by {deployment.statusLabel}"
                                        onclick={() => toggleFilter(`status:${deployment.status}`)} />
                                </span>
                            {/if}
                            {#if embedded}
                                <AppLink href={deployment.url} {navigate} data-select-deployment={deployment.uuid} onclick={(event) => select(event, deployment.uuid)}>{deployment.sourceLabel}</AppLink>
                            {:else}
                                <span class="min-w-0">
                                    <button type="button" class="table-filter-value truncate" title="Filter by {deployment.sourceLabel}"
                                        onclick={() => toggleFilter(`source:${deployment.sourceKey}`)}>{deployment.sourceLabel}</button>
                                </span>
                            {/if}
                            <span class="min-w-0">
                                {#if deployment.commit}
                                    <span class="flex min-w-0 items-center gap-2">
                                        {#if deployment.commitUrl}
                                            <a href={deployment.commitUrl} target="_blank" rel="noopener noreferrer"
                                                class="shrink-0 font-mono text-xs text-neutral-950 underline decoration-neutral-400 underline-offset-2 dark:text-fg dark:decoration-neutral-600 group-hover:text-neutral-950 dark:group-hover:text-white">
                                                {deployment.commit}
                                            </a>
                                        {:else}
                                            <span class="shrink-0 font-mono text-xs text-neutral-950 dark:text-fg group-hover:text-neutral-950 dark:group-hover:text-white">
                                                {deployment.commit}
                                            </span>
                                        {/if}
                                        {#if deployment.commitMessage}
                                            <AppLink href={deployment.url} {navigate} data-select-deployment={embedded ? deployment.uuid : undefined} onclick={(event) => select(event, deployment.uuid)}
                                                class="truncate text-neutral-500 dark:text-fg-faint group-hover:text-neutral-950 dark:group-hover:text-white"
                                                title={deployment.commitMessage}>{deployment.commitMessage}</AppLink>
                                        {/if}
                                    </span>
                                {:else}
                                    <span class="text-neutral-400 dark:text-fg-faint group-hover:text-neutral-950 dark:group-hover:text-white">-</span>
                                {/if}
                                {#if embedded}
                                    <span class="mt-0.5 hidden truncate text-xs text-neutral-500 group-hover:text-neutral-950 dark:text-fg-faint dark:group-hover:text-white 2xl:block">
                                        {deployment.sourceLabel} · <span class="tabular-nums">{deployment.duration}</span> · {deployment.serverName}
                                    </span>
                                {/if}
                            </span>
                            {#if !embedded}
                                <AppLink href={deployment.url} title={deployment.startedTitle}>{deployment.startedHuman}</AppLink>
                            {/if}
                            <AppLink href={deployment.url} {navigate} data-select-deployment={embedded ? deployment.uuid : undefined} onclick={(event) => select(event, deployment.uuid)}
                                class="tabular-nums">{deployment.duration}</AppLink>
                            <!-- `$serverId` is falsy for the localhost server (id 0): its cell is a link, like the Blade. -->
                            {#if !embedded && deployment.serverId}
                                <span class="min-w-0">
                                    <button type="button" class="table-filter-value truncate" title="Filter by {deployment.serverName}"
                                        onclick={() => toggleFilter(`server:${deployment.serverId}`)}>{deployment.serverName}</button>
                                </span>
                            {:else}
                                <AppLink href={deployment.url} {navigate} data-select-deployment={embedded ? deployment.uuid : undefined} onclick={(event) => select(event, deployment.uuid)}
                                    class="truncate">{deployment.serverName}</AppLink>
                            {/if}
                            {#if embedded}
                                <AppLink href={deployment.url} {navigate} data-select-deployment={deployment.uuid} onclick={(event) => select(event, deployment.uuid)}
                                    class="flex items-center justify-end gap-2 pr-1 tabular-nums" title="{deployment.statusLabel} · {deployment.startedTitle}">
                                    <span>{deployment.startedShort}</span>
                                    {#if selecting === deployment.uuid}
                                        <Loading compact aria-label="Loading deployment logs..." />
                                    {:else if deployment.status === 'in_progress'}
                                        <Loading compact aria-label="Deployment in progress" />
                                    {:else}
                                        <span class={['size-2 shrink-0 rounded-full', {
                                            success: 'bg-emerald-500',
                                            warning: 'bg-warning motion-safe:animate-pulse',
                                            error: 'bg-red-500',
                                        }[deployment.statusType as string] ?? 'bg-neutral-400 dark:bg-neutral-500']}></span>
                                    {/if}
                                </AppLink>
                            {/if}
                            <AppLink href={deployment.url} {navigate} data-select-deployment={embedded ? deployment.uuid : undefined} onclick={(event) => select(event, deployment.uuid)}
                                class="deployment-row-link absolute inset-0" aria-hidden="true" tabindex={-1}></AppLink>
                        </div>
                    {/each}

                    {#if embedded && pending === 'take'}
                        <div class="flex justify-center py-6">
                            <Loading aria-label="Loading deployments..." class="[&_.loading-indicator]:size-5" />
                        </div>
                    {/if}
                </div>

                <TablePagination from={current.from} to={current.to} total={current.total} currentPage={current.currentPage} lastPage={current.lastPage}
                    loading={pending === 'page'} onprevious={previousPage} onnext={() => goToPage(current.currentPage + 1)}
                    pageSize={embedded ? undefined : pageSize} />
            </div>
        {:else}
            <Empty size="sm" title="No deployments found"
                description={hasActiveQuery ? 'No deployments match the current search and filters.' : 'Deploy the application to create its first deployment record.'}
                iconName="layers" />
        {/if}
    </SettingsSection>
</div>

{#snippet pageSize()}
    <PageSizeSelect storageKey="coolify.page-size.deployments" selected={take} onapply={(size) => { if (size !== take) setTake(size); }} />
{/snippet}
