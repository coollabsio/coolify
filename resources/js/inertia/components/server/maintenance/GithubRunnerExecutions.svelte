<script lang="ts" module>
    /** ServerGithubRunnersController::executionRows(). */
    export type GithubRunnerExecutionRow = {
        id: number;
        uuid: string;
        statusLabel: string;
        statusType: 'success' | 'neutral' | 'error' | 'warning';
        repository: string;
        job: string;
        createdAt: string;
        createdTitle: string;
        createdAgo: string;
        details: string;
        url: string | null;
        active: boolean;
    };

    /** ServerGithubRunnersController::executionPage(). */
    export type GithubRunnerExecutionPage = {
        rows: GithubRunnerExecutionRow[];
        search: string;
        status: string;
        page: number;
        perPage: number;
        lastPage: number;
        from: number;
        to: number;
        total: number;
        hasAnyRunner: boolean;
    };
</script>

<script lang="ts">
    // livewire/server/github-runner-executions.blade.php (Livewire\Server\GithubRunnerExecutions): the search, the
    // status filter, and the pager; wire:poll.10s on the first page only.
    import { onDestroy, untrack } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ExternalLink from '@/components/ui/ExternalLink.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import PageSizeSelect from '@/components/ui/PageSizeSelect.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import { onPropReload } from '@/lib/propReload';
    import { toast, type ToastType } from '@/lib/toast';
    import { requestJson } from '../api';

    let { executions: initialExecutions, canUpdate, urls }: {
        executions: GithubRunnerExecutionPage;
        canUpdate: boolean;
        urls: { executions: string; cancel: string };
    } = $props();

    let data = $state<GithubRunnerExecutionPage>(untrack(() => initialExecutions));
    let search = $state(untrack(() => initialExecutions.search));
    let status = $state(untrack(() => initialExecutions.status));
    let loading = $state(false);
    let destroyed = false;
    // Answers of older requests (a slower search) do not replace the answer of a newer one.
    let requestNumber = 0;

    onPropReload('executions', () => (data = initialExecutions));

    function query(page: number, perPage: number): Record<string, string | number> {
        return { search, status, page, perPage };
    }

    async function load(page = data.page, perPage = data.perPage, showLoading = true): Promise<void> {
        const number = ++requestNumber;
        if (showLoading) {
            loading = true;
        }
        try {
            const body = await requestJson<{ executions: GithubRunnerExecutionPage }>(urls.executions, { method: 'POST', data: query(page, perPage) });
            if (body && !destroyed && number === requestNumber) {
                data = body.executions;
            }
        } finally {
            if (number === requestNumber) {
                loading = false;
            }
        }
    }

    // wire:model.live.debounce.300ms="search"
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    function onSearchInput(): void {
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => load(1), 300);
    }

    function resetFilters(): Promise<void> {
        search = '';
        status = 'all';
        return load(1);
    }

    // wire:poll.10s, rendered only on the first page.
    const timer = setInterval(() => {
        if (data.page === 1 && !loading && document.visibilityState === 'visible') {
            void load(1, data.perPage, false);
        }
    }, 10_000);
    onDestroy(() => {
        destroyed = true;
        clearInterval(timer);
        clearTimeout(searchTimer);
    });

    async function cancel(id: number): Promise<true> {
        const body = await requestJson<{ toast: { type: ToastType; title: string; description: string } | null; executions: GithubRunnerExecutionPage }>(urls.cancel, {
            method: 'POST',
            data: { execution: id, ...query(data.page, data.perPage) },
        });
        if (body) {
            if (body.toast) {
                toast(body.toast.type, body.toast.title, body.toast.description);
            }
            data = body.executions;
        }
        return true;
    }
</script>

<div>
    {#if data.hasAnyRunner}
        <div class="flex flex-col gap-2 border-b border-neutral-200 p-3 sm:flex-row sm:items-center dark:border-white/[0.08]">
            <div class="relative min-w-0 flex-1 sm:max-w-sm">
                <Reicon name="search"
                    class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                <input bind:value={search} oninput={onSearchInput} type="search" placeholder="Search repository or workflow"
                    aria-label="Search runners"
                    class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
            </div>
            <div class="sm:w-40">
                <Listbox id="github-runner-status-filter" value={status}
                    onchange={(value) => {
                        status = String(value);
                        return load(1);
                    }}
                    options={[
                        { value: 'all', label: 'All statuses' },
                        { value: 'active', label: 'Active', dot: 'warning' },
                        { value: 'completed', label: 'Completed', dot: 'success' },
                        { value: 'failed', label: 'Failed', dot: 'error' },
                        { value: 'cancelled', label: 'Cancelled', dot: 'neutral' },
                    ]} />
            </div>
        </div>
    {/if}

    <div class={['transition-opacity', loading && 'pointer-events-none opacity-50']}>
        {#each data.rows as execution (execution.uuid)}
            <div class="flex items-center gap-4 border-b border-neutral-200 px-4 py-3 last:border-b-0 dark:border-white/[0.08]">
                <div class="shrink-0 sm:w-28">
                    <StatusBadge status={execution.statusLabel} type={execution.statusType} pulse={execution.active} />
                </div>
                <div class="min-w-0 flex-1">
                    <p class="truncate text-sm font-medium text-neutral-950 dark:text-fg">
                        {execution.repository}
                        {#if execution.job}
                            <span class="font-normal text-neutral-500 dark:text-fg-dim">
                                · {execution.job}
                            </span>
                        {/if}
                    </p>
                    <p class="mt-0.5 truncate text-xs text-neutral-500 dark:text-fg-dim">
                        <time datetime={execution.createdAt} title={execution.createdTitle}>{execution.createdAgo}</time>{#if execution.details}
                            {' '}· {execution.details}{/if}
                    </p>
                </div>
                <div class="flex shrink-0 items-center gap-2">
                    {#if execution.url}
                        <a href={execution.url} target="_blank" rel="noopener noreferrer" class="button">
                            Open
                            <ExternalLink />
                        </a>
                    {/if}
                    {#if execution.active && canUpdate}
                        <ModalConfirmation title="Cancel this runner?" buttonTitle="Cancel"
                            actions={['The runner will be stopped and removed.', 'A running workflow job fails.']}
                            confirmWithText={false} confirmWithPassword={false} step2ButtonText="Cancel Runner" isErrorButton
                            onsubmit={() => cancel(execution.id)} />
                    {/if}
                </div>
            </div>
        {:else}
            {#if data.hasAnyRunner}
                <Empty size="sm" title="No matching runners" description="No runner matches the search or the status filter." iconName="search">
                    <Button onclick={resetFilters}>Reset filters</Button>
                </Empty>
            {:else}
                <Empty size="sm" title="No runners yet" description="Workflow jobs that ask for this server's labels appear here." iconName="servers" />
            {/if}
        {/each}
    </div>

    {#if data.total > 0}
        {#snippet pageSize()}
            <PageSizeSelect selected={data.perPage} storageKey="coolify.page-size.github-runners"
                onapply={(perPage) => {
                    if (perPage !== data.perPage) {
                        void load(1, perPage);
                    }
                }} />
        {/snippet}
        <TablePagination from={data.from} to={data.to} total={data.total} currentPage={data.page} lastPage={data.lastPage}
            minPageSize={Math.min(10, data.perPage)} {loading} {pageSize}
            onprevious={() => load(data.page - 1)} onnext={() => load(data.page + 1)} />
    {/if}
</div>
