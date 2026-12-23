<script lang="ts">
    // livewire/project/service/backup-executions.blade.php (Livewire Project\Service\BackupExecutions): the runs of
    // every database and storage schedule of a service, sorted on the server, with the execution dialog and the
    // download. Like the Livewire list it refreshes every 5 seconds on the first page and on BackupCreated
    // (ServiceBackupExecutions::index()).
    import { page } from '@inertiajs/svelte';
    import { onDestroy } from 'svelte';
    import { listenTeamEvent, requestJson } from '@/components/server/api';
    import { livePoll } from '@/lib/livePoll';
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import PageSizeSelect from '@/components/ui/PageSizeSelect.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import TableLoading from '@/components/ui/table/Loading.svelte';
    import SortHeader from '@/components/ui/table/SortHeader.svelte';
    import { download as startDownload } from './download';
    import type { ServiceExecutionRow, ServiceExecutionsPage } from './types';

    let { executions, urls, resourceKind = 'service' }: {
        executions: ServiceExecutionsPage;
        urls: { list: string; download: string; downloadStatus: string };
        /** The service stack or the Docker Compose application of the runs (helper text). */
        resourceKind?: 'service' | 'application';
    } = $props();

    // svelte-ignore state_referenced_locally (the first page of render())
    let data = $state<ServiceExecutionsPage>(executions);
    // svelte-ignore state_referenced_locally
    let sortBy = $state(executions.sort);
    let loading = $state(false);
    let selected = $state<ServiceExecutionRow | null>(null);
    let modalOpen = $state(false);
    let destroyed = false;

    async function load(pageNumber = data.page, perPage = data.perPage): Promise<void> {
        const query = new URLSearchParams({ page: String(pageNumber), perPage: String(perPage), sort: sortBy });
        const body = await requestJson<ServiceExecutionsPage>(`${urls.list}?${query}`);
        if (body && !destroyed) {
            data = body;
            if (selected) {
                selected = body.executions.find((row) => row.id === selected?.id) ?? selected;
            }
        }
    }

    async function go(pageNumber: number, perPage = data.perPage): Promise<void> {
        loading = true;
        try {
            await load(pageNumber, perPage);
        } finally {
            loading = false;
        }
    }

    // wire:poll.5000ms (on the first page) and BackupCreated ($refresh). A running execution has no event for its
    // running time or for a crashed job, so it keeps the 5 s poll.
    const teamId = (page.props.auth as { team?: { id: number } | null } | undefined)?.team?.id;
    const stopPolling = livePoll({
        refresh: () => {
            if (data.page === 1) {
                void load();
            }
        },
        interval: 5000,
        listen: (refresh) => [listenTeamEvent(teamId, 'BackupCreated', refresh)],
        keepPolling: () => data.executions.some((execution) => execution.status === 'running'),
    });
    onDestroy(() => {
        destroyed = true;
        stopPolling();
    });

    function open(row: ServiceExecutionRow): void {
        selected = row;
        modalOpen = true;
    }

    function download(row: ServiceExecutionRow): void {
        void startDownload({
            direct: data.s3Downloads ? null : row.downloadUrl,
            url: urls.download,
            data: { uuid: row.uuid },
            statusUrl: urls.downloadStatus,
            isDestroyed: () => destroyed,
        });
    }
</script>

{#snippet detail(label: string, value: string, title?: string)}
    <div><p class="text-xs text-neutral-500 dark:text-fg-dim">{label}</p><p class="mt-1 text-sm font-medium" {title}>{value}</p></div>
{/snippet}

<div>
    {#if selected}
        {@const execution = selected}
        <ModalInput title="Backup execution" bind:open={modalOpen} isLarge onclose={() => (selected = null)}>
            {#snippet content()}<span></span>{/snippet}
            <div class="flex flex-col gap-5">
                <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-5">
                    {@render detail('Target', execution.target)}
                    {@render detail('Status', execution.statusLabel)}
                    {@render detail('Started', execution.started, execution.startedAgo)}
                    <div>
                        <p class="text-xs text-neutral-500 dark:text-fg-dim">{execution.status === 'running' ? 'Running for' : 'Ended'}</p>
                        <p class="mt-1 text-sm font-medium">
                            {#if execution.status === 'running'}{execution.runningFor}{:else}{execution.finishedAt}<span class="block text-xs font-normal text-neutral-500 dark:text-fg-dim">Took {execution.duration}</span>{/if}
                        </p>
                    </div>
                    {@render detail('Size', execution.size)}
                </div>
                {#if execution.filename}
                    <div>
                        <p class="text-xs text-neutral-500 dark:text-fg-dim">Backup path</p>
                        <div class="mt-1 flex items-center gap-2 rounded-md bg-neutral-100 p-3 dark:bg-black/20">
                            <code class="min-w-0 flex-1 overflow-x-auto text-xs">{execution.filename}</code>
                            <CopyButton value={execution.filename} label="Copy backup path" />
                        </div>
                    </div>
                {/if}
                {#if execution.message}
                    <div><p class="text-xs text-neutral-500 dark:text-fg-dim">Output</p><pre class="mt-1 max-h-80 overflow-auto rounded-md bg-neutral-100 p-3 font-mono text-xs whitespace-pre-wrap dark:bg-black/20">{execution.message}</pre></div>
                {/if}
            </div>
        </ModalInput>
    {/if}

    {#snippet pageSize()}
        <PageSizeSelect selected={data.perPage} onapply={(size) => go(1, size)} />
    {/snippet}
    <!-- The actions slot only with more than 10 runs, like the Blade view (an empty slot adds a row on mobile). -->
    <SettingsSection title="Executions" helper="Review backup runs across every database and storage target in this {resourceKind}." flush
        actions={data.total > 10 ? pageSize : undefined}>

        {#if data.total === 0}
            <Empty size="sm" title="No backup executions" description="Execution history appears here after a backup schedule runs."
                iconName="browser-terminal" />
        {:else}
            <div class="data-table relative w-full overflow-x-auto">
                <TableLoading {loading} text="Loading executions..." />
                <div class="flex min-w-[64rem] flex-col">
                    <div class="data-table-header service-backup-table-grid">
                        <SortHeader label="Target" asc="target_asc" desc="target_desc" bind:sortBy then={() => go(1)} {loading} />
                        <SortHeader label="Type" asc="type_asc" desc="type_desc" bind:sortBy then={() => go(1)} {loading} />
                        <SortHeader label="Schedule" asc="schedule_asc" desc="schedule_desc" bind:sortBy then={() => go(1)} {loading} />
                        <SortHeader label="Status" asc="status_asc" desc="status_desc" bind:sortBy then={() => go(1)} {loading} />
                        <SortHeader label="Time" asc="started_asc" desc="started_desc" first="desc" bind:sortBy then={() => go(1)} {loading} />
                        <SortHeader label="Size" asc="size_asc" desc="size_desc" first="desc" bind:sortBy then={() => go(1)} {loading} />
                        <span class="text-right">Actions</span>
                    </div>
                    {#each data.executions as execution (execution.id)}
                        <div onclick={() => open(execution)} onkeydown={(event) => { if (event.key === 'Enter') { open(execution); } }}
                            role="button" tabindex="0"
                            class="data-table-row service-backup-table-grid cursor-pointer text-left text-[13px] text-neutral-700 dark:text-fg-dim">
                            <span class="flex min-w-0 items-center gap-2 font-medium text-neutral-950 dark:text-fg">
                                <span class="truncate" title={execution.target}>{execution.target}</span>
                                {#if execution.s3Tooltip}
                                    <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
                                    <span tabindex="0" data-tooltip={execution.s3Tooltip} aria-label={execution.s3Tooltip}
                                        class="shrink-0 rounded-full bg-neutral-100 px-1.5 py-0.5 text-[10px] font-semibold leading-none text-neutral-600 dark:bg-white/[0.06] dark:text-fg-dim">S3</span>
                                {/if}
                            </span>
                            <span>{execution.type}</span><span>{execution.schedule}</span>
                            <span><StatusBadge status={execution.statusLabel} type={execution.statusType} /></span>
                            <span>
                                <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
                                <span class="block text-[11px] text-neutral-500 dark:text-fg-faint" tabindex="0" title={execution.title}>
                                    {#if execution.status === 'running'}
                                        Running for {execution.runningFor}
                                    {:else}
                                        <span class="block text-[13px] text-black dark:text-fg">{execution.finishedAt}</span>
                                        {execution.finishedAgo} · {execution.duration}
                                    {/if}
                                </span>
                            </span>
                            <span>{execution.size}</span>
                            <span class="flex justify-end">
                                {#if execution.downloadUrl && data.s3Downloads}
                                    <button type="button" onclick={(event) => { event.stopPropagation(); download(execution); }}
                                        class="icon-button shrink-0" title="Download backup" aria-label="Download backup">
                                        <Reicon name="upload" class="size-3.5 rotate-180" />
                                    </button>
                                {:else if execution.downloadUrl}
                                    <a href={execution.downloadUrl} target="_blank" rel="noopener" onclick={(event) => event.stopPropagation()}
                                        class="icon-button shrink-0" title="Download backup" aria-label="Download backup">
                                        <Reicon name="upload" class="size-3.5 rotate-180" />
                                    </a>
                                {/if}
                            </span>
                        </div>
                    {/each}
                </div>
                {#if data.lastPage > 1}
                    <TablePagination from={data.from} to={data.to} total={data.total} currentPage={data.page} lastPage={data.lastPage}
                        {loading} onprevious={() => go(data.page - 1)} onnext={() => go(data.page + 1)} />
                {/if}
            </div>
        {/if}
    </SettingsSection>
</div>
