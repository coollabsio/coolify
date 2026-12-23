<script lang="ts">
    // livewire/deployments/index.blade.php (Web\Deployments\DeploymentsController): every deployment of the team,
    // newest first. The search, the filters, the page size, and the page are query parameters; each change reloads
    // `deployments`. wire:poll.5000ms is a reload on DeploymentQueueChanged of the team, or every 5 s without Reverb.
    import { onMount } from 'svelte';
    import { page, router } from '@inertiajs/svelte';
    import { listenTeamEvent } from '@/components/server/api';
    import { visitWithQuery } from '@/components/team/queryVisit';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Listbox, { type ListboxOption, type ListboxValue } from '@/components/ui/Listbox.svelte';
    import PageSizeSelect from '@/components/ui/PageSizeSelect.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import TableLoading from '@/components/ui/table/Loading.svelte';
    import { livePoll } from '@/lib/livePoll';

    type Filters = { search: string; project: string; server: string; source: string; status: string; perPage: number };
    type Deployment = {
        uuid: string;
        url: string;
        applicationName: string;
        pullRequestId: number | null;
        environmentPath: string;
        serverName: string | null;
        status: string;
        statusType: StatusBadgeType;
        spinning: boolean;
        createdAtTitle: string | null;
        createdAtHuman: string | null;
    };
    type Page<T> = { data: T[]; from: number; to: number; total: number; currentPage: number; lastPage: number };

    let { filters, projectOptions, serverOptions, sourceOptions, statusOptions, deployments }: {
        filters: Filters;
        projectOptions: ListboxOption[] | null;
        serverOptions: ListboxOption[] | null;
        sourceOptions: ListboxOption[] | null;
        statusOptions: ListboxOption[];
        deployments: Page<Deployment>;
    } = $props();

    const reloadedProps = ['filters', 'deployments', 'projectOptions', 'serverOptions', 'sourceOptions', 'statusOptions'];
    const defaults = { search: '', project: 'all', server: 'all', source: 'all', status: 'all', perPage: 10, page: 1 };
    let loading = $state(false);
    // svelte-ignore state_referenced_locally (the input keeps what the user types while requests run)
    let searchInput = $state(filters.search);
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    $effect(() => () => clearTimeout(searchTimer));

    function load(changes: Partial<Filters & { page: number }>): void {
        visitWithQuery({ ...filters, page: 1, ...changes }, defaults, reloadedProps, {
            onStart: () => (loading = true),
            onFinish: () => (loading = false),
        });
    }
    // wire:model.live.debounce.300ms="search"; updated() resets the page.
    function onSearchInput(): void {
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => load({ search: searchInput }), 300);
    }
    const setFilter = (name: 'project' | 'server' | 'source' | 'status') => (value: ListboxValue): void => load({ [name]: String(value) });

    onMount(() => {
        let running = false;
        const teamId = (page.props.auth as { team?: { id: number } | null } | undefined)?.team?.id;
        return livePoll({
            refresh: () => {
                if (document.hidden || running || loading) {
                    return;
                }
                running = true;
                router.reload({ only: reloadedProps, onFinish: () => (running = false) });
            },
            interval: 5000,
            listen: (refresh) => [listenTeamEvent(teamId, 'DeploymentQueueChanged', refresh)],
        });
    });

    const rowClass = 'dashboard-deployment-table-grid group block border-b border-neutral-200 px-4 py-3 transition-colors last:border-b-0 hover:bg-neutral-50 focus-visible:z-10 focus-visible:bg-coollabs/10 focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-coollabs focus-visible:ring-offset-0 md:grid md:items-center md:gap-4 dark:border-white/[0.08] dark:hover:bg-white/[0.025] dark:focus-visible:bg-brand/10 dark:focus-visible:ring-brand-light';
</script>

<div class="application-settings-form w-full">
    <header class="mb-5">
        <h1 class="truncate text-[24px]! leading-7! font-semibold! tracking-tight!">Deployments</h1>
        <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
            Every deployment across the current team, newest first.
        </p>
    </header>

    <div
        class="overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
        <div
            class="flex flex-col gap-2 border-b border-neutral-200 p-3 sm:flex-row sm:items-center dark:border-white/[0.08]">
            <div class="relative min-w-0 flex-1 sm:max-w-sm">
                <Reicon name="search"
                    class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                <input bind:value={searchInput} oninput={onSearchInput} type="search"
                    placeholder="Search application, server or commit" aria-label="Search deployments"
                    class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
            </div>
            <div class="grid grid-cols-2 gap-2 sm:flex">
                {#if projectOptions}
                    <div class="sm:w-44">
                        <Listbox id="project" value={filters.project} onchange={setFilter('project')} options={projectOptions} />
                    </div>
                {/if}
                {#if serverOptions}
                    <div class="sm:w-44">
                        <Listbox id="server" value={filters.server} onchange={setFilter('server')} options={serverOptions} />
                    </div>
                {/if}
                {#if sourceOptions}
                    <div class="sm:w-40">
                        <Listbox id="source" value={filters.source} onchange={setFilter('source')} options={sourceOptions} />
                    </div>
                {/if}
                <div class="sm:w-40">
                    <Listbox id="status" value={filters.status} onchange={setFilter('status')} options={statusOptions} />
                </div>
            </div>
        </div>

        <div class="relative">
            <TableLoading {loading} text="Loading deployments..." />

            {#if deployments.data.length > 0}
                <div>
                    <div
                        class="dashboard-deployment-table-grid hidden items-center gap-4 border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 md:grid dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                        <span>Application</span>
                        <span>Environment</span>
                        <span>Server</span>
                        <span>Status</span>
                        <span>Started</span>
                    </div>

                    {#each deployments.data as deployment (deployment.uuid)}
                        <AppLink href={deployment.url} class={rowClass}>
                            <div class="min-w-0">
                                <p class="truncate text-[13px] font-semibold text-black dark:text-fg">
                                    {deployment.applicationName}
                                </p>
                                {#if deployment.pullRequestId}
                                    <p class="mt-0.5 text-[11px] text-neutral-500 dark:text-fg-faint">
                                        Pull request #{deployment.pullRequestId}
                                    </p>
                                {/if}
                            </div>

                            <p class="hidden truncate text-[12px] text-neutral-500 md:block dark:text-fg-dim">
                                {deployment.environmentPath || '-'}
                            </p>
                            <p class="hidden truncate text-[12px] text-neutral-500 md:block dark:text-fg-dim">
                                {deployment.serverName || '-'}
                            </p>
                            <span class="hidden md:block">
                                <StatusBadge status={deployment.status} type={deployment.statusType} spinning={deployment.spinning} />
                            </span>
                            <p class="hidden truncate text-[12px] text-neutral-500 md:block dark:text-fg-dim"
                                title={deployment.createdAtTitle ?? ''}>
                                {deployment.createdAtHuman ?? '-'}
                            </p>

                            <div class="mt-3 flex min-w-0 items-center gap-3 md:hidden">
                                <StatusBadge status={deployment.status} type={deployment.statusType} spinning={deployment.spinning} />
                                <p class="min-w-0 truncate text-[11px] text-neutral-500 dark:text-fg-faint">
                                    {deployment.environmentPath || '-'}
                                    <span class="px-1 text-neutral-300 dark:text-white/15">·</span>
                                    {deployment.serverName || '-'}
                                </p>
                            </div>
                        </AppLink>
                    {/each}
                </div>

                <TablePagination from={deployments.from} to={deployments.to} total={deployments.total}
                    currentPage={deployments.currentPage} lastPage={deployments.lastPage} {loading}
                    onprevious={() => load({ page: deployments.currentPage - 1 })}
                    onnext={() => load({ page: deployments.currentPage + 1 })}>
                    {#snippet pageSize()}
                        <PageSizeSelect storageKey="coolify.page-size.deployments"
                            onapply={(size) => { if (size !== filters.perPage) load({ perPage: size }); }} />
                    {/snippet}
                </TablePagination>
            {:else}
                <Empty title="No deployments found"
                    description="Deployments of this team's applications will appear here." iconName="time-back" size="sm" />
            {/if}
        </div>
    </div>
</div>
