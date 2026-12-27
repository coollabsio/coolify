<script lang="ts">
    // livewire/project/database/backup/execution-history.blade.php: the executions of every schedule of the database,
    // sorted and paged on the server (DatabaseBackupsController::executions()). The first page refreshes every 5
    // seconds and on BackupCreated of the team channel; a row opens the execution dialog.
    import { keepSvelteUi } from '@/lib/shell.svelte';
    import { page } from '@inertiajs/svelte';
    import { onDestroy } from 'svelte';
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import PageSizeSelect from '@/components/ui/PageSizeSelect.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import Loading from '@/components/ui/table/Loading.svelte';
    import SortHeader from '@/components/ui/table/SortHeader.svelte';
    import { sectionRequest } from '@/components/resource/section';
    import { submitConfirmation, type ConfirmationPayload, type ConfirmationResult } from '@/lib/confirmation';
    import { toast } from '@/lib/toast';
    import S3StorageLabel from './S3StorageLabel.svelte';
    import type { DatabaseBackupsCan, DatabaseBackupsUrls, ExecutionRow, ExecutionsPage } from './types';
    import { listenTeamEvent } from '@/components/server/api';
    import { livePoll } from '@/lib/livePoll';
    import { onPropReload } from '@/lib/propReload';

    let { initial, can, urls }: { initial: ExecutionsPage; can: DatabaseBackupsCan; urls: DatabaseBackupsUrls } = $props();

    // svelte-ignore state_referenced_locally (the first page of render())
    let data = $state<ExecutionsPage>(initial);
    let sortBy = $state(initial.sort);
    let loading = $state(false);
    let selected = $state<ExecutionRow | null>(null);
    let executionOpen = $state(false);
    let destroyed = false;

    function headers(): Record<string, string> {
        return { Accept: 'application/json', 'X-Requested-With': 'XMLHttpRequest' };
    }

    async function load({ page: pageNumber = data.currentPage, perPage = data.perPage, sort = sortBy, quiet = false } = {}): Promise<void> {
        if (!quiet) {
            loading = true;
        }
        try {
            const query = new URLSearchParams({ page: String(pageNumber), perPage: String(perPage), sort });
            const response = await fetch(`${urls.executions}?${query}`, { headers: headers(), credentials: 'same-origin' });
            if (response.ok && !destroyed) {
                data = (await response.json()) as ExecutionsPage;
                sortBy = data.sort;
            }
        } finally {
            loading = false;
        }
    }

    // wire:poll.5000ms while the first page is shown, and BackupCreated on the team channel ($refresh). A running
    // execution has no event for its running time or for a crashed job, so it keeps the 5 s poll.
    const teamId = (page.props.auth as { team?: { id: number } | null } | undefined)?.team?.id;
    const stopPolling = livePoll({
        refresh: () => {
            if (data.currentPage === 1 && !loading) {
                void load({ quiet: true });
            }
        },
        interval: 5000,
        listen: (refresh) => [listenTeamEvent(teamId, 'BackupCreated', refresh)],
        keepPolling: () => data.rows.some((row) => row.status === 'running'),
    });

    // A reload of the executions (for example after "Back up now"). It reads the list again, because BackupCreated can
    // bring a newer list than the prop while the reload runs.
    onPropReload('executions', () => {
        if (data.currentPage === 1) {
            void load({ quiet: true });
        }
    });

    onDestroy(() => {
        destroyed = true;
        stopPolling();
    });

    function open(row: ExecutionRow): void {
        selected = row;
        executionOpen = true;
    }

    function onRowKeydown(event: KeyboardEvent, row: ExecutionRow): void {
        if (event.key === 'Enter' && event.target === event.currentTarget) {
            open(row);
        }
    }

    // An error keeps the confirmation dialog open.
    async function cleanupFailed(): Promise<ConfirmationResult> {
        const result = await sectionRequest(urls.cleanupFailed, {}, { reload: ['schedules'] });
        if (!result.ok) {
            throw new Error('The cleanup of the failed backups failed.');
        }
        await load();

        return true;
    }

    async function confirm(url: string, payload: ConfirmationPayload, extra: Record<string, unknown> = {}): Promise<ConfirmationResult> {
        const result = await submitConfirmation(url, payload, { data: extra, only: ['schedules', 'executions'] });
        if (result === true) {
            if (selected && extra.executionUuid === selected.uuid) {
                executionOpen = false;
            }
            await load();
        }

        return result;
    }

    // downloadExecution() with the instance download S3 storage: open the URL now, or wait for the prepared file.
    async function download(row: ExecutionRow): Promise<void> {
        const result = await sectionRequest<{ url?: string; downloadId?: string }>(urls.download, { executionUuid: row.uuid }, { reload: [] });
        if (typeof result.body?.url === 'string') {
            window.location.href = keepSvelteUi(result.body.url);
        } else if (typeof result.body?.downloadId === 'string') {
            void waitForDownload(result.body.downloadId);
        }
    }

    // checkDownloads(), polled every 3 seconds while the download is prepared.
    async function waitForDownload(downloadId: string): Promise<void> {
        while (!destroyed) {
            await new Promise((resolve) => setTimeout(resolve, 3000));
            const response = await fetch(`${urls.downloadStatus}?id=${encodeURIComponent(downloadId)}`, { headers: headers(), credentials: 'same-origin' });
            const body = (await response.json().catch(() => ({}))) as { status?: string; url?: string; message?: string };
            if (body.status === 'ready' && body.url) {
                window.location.href = keepSvelteUi(body.url);

                return;
            }
            if (body.status === 'failed') {
                toast('error', 'Error', body.message ?? '');

                return;
            }
        }
    }

    const showActions = $derived(data.total > 10 || (can.delete && data.rows.length > 0));
</script>

{#snippet empty()}<span></span>{/snippet}

<div>
    {#if selected}
        <ModalInput title="Backup execution" bind:open={executionOpen} onclose={() => (selected = null)} isLarge content={empty}>
            <div class="flex flex-col gap-5">
                <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-5">
                    <div><p class="text-xs text-neutral-500 dark:text-fg-dim">Schedule</p><p class="mt-1 text-sm font-medium">{selected.schedule}</p></div>
                    <div><p class="text-xs text-neutral-500 dark:text-fg-dim">Status</p><p class="mt-1 text-sm font-medium">{selected.statusLabel}</p></div>
                    <div><p class="text-xs text-neutral-500 dark:text-fg-dim">Started</p><p class="mt-1 text-sm font-medium" title={selected.startedAgo}>{selected.startedAt}</p></div>
                    <div>
                        <p class="text-xs text-neutral-500 dark:text-fg-dim">{selected.status === 'running' ? 'Running for' : 'Ended'}</p>
                        <p class="mt-1 text-sm font-medium">
                            {#if selected.status === 'running'}{selected.runningFor}{:else}{selected.finishedAt}<span class="block text-xs font-normal text-neutral-500 dark:text-fg-dim">Took {selected.duration}</span>{/if}
                        </p>
                    </div>
                    <div><p class="text-xs text-neutral-500 dark:text-fg-dim">Size</p><p class="mt-1 text-sm font-medium">{selected.size}</p></div>
                </div>
                {#if selected.filename}
                    <div>
                        <p class="text-xs text-neutral-500 dark:text-fg-dim">Backup path</p>
                        <div class="mt-1 flex items-center gap-2 rounded-md bg-neutral-100 p-3 dark:bg-black/20">
                            <code class="min-w-0 flex-1 overflow-x-auto text-xs">{selected.filename}</code>
                            <CopyButton value={selected.filename} label="Copy backup path" />
                        </div>
                    </div>
                {/if}
                {#if selected.message}
                    <div><p class="text-xs text-neutral-500 dark:text-fg-dim">Output</p><pre class="mt-1 max-h-80 overflow-auto rounded-md bg-neutral-100 p-3 font-mono text-xs whitespace-pre-wrap dark:bg-black/20">{selected.message}</pre></div>
                {/if}
            </div>
        </ModalInput>
    {/if}

    <SettingsSection title="Executions" helper="Review backup runs across every schedule of this database." flush
        actions={showActions ? sectionActions : undefined}>
        {#if data.rows.length === 0}
            <Empty size="sm" title="No backup executions"
                description="Execution history appears here after a backup schedule runs." iconName="browser-terminal" />
        {:else}
            <div class="data-table relative w-full overflow-x-auto">
                <Loading {loading} text="Loading executions..." />
                <div class="flex min-w-[48rem] flex-col">
                    <div class="data-table-header database-backup-table-grid">
                        <SortHeader label="Schedule" asc="schedule_asc" desc="schedule_desc" bind:sortBy then={() => load({ page: 1 })} />
                        <SortHeader label="Status" asc="status_asc" desc="status_desc" bind:sortBy then={() => load({ page: 1 })} />
                        <span>S3</span>
                        <SortHeader label="Time" asc="started_asc" desc="started_desc" first="desc" bind:sortBy then={() => load({ page: 1 })} />
                        <SortHeader label="Size" asc="size_asc" desc="size_desc" first="desc" bind:sortBy then={() => load({ page: 1 })} />
                        <span class="text-right">Actions</span>
                    </div>
                    {#each data.rows as row (row.id)}
                        <div onclick={() => open(row)} onkeydown={(event) => onRowKeydown(event, row)} role="button" tabindex="0"
                            class="data-table-row database-backup-table-grid cursor-pointer text-left text-[13px] text-neutral-700 dark:text-fg-dim">
                            <span class="truncate font-medium text-neutral-950 dark:text-fg">{row.schedule}</span>
                            <span><StatusBadge status={row.statusLabel} type={row.statusType} /></span>
                            <span class="min-w-0">
                                <S3StorageLabel enabled={row.s3Names.length > 0} names={row.s3Names} tooltip={row.s3Tooltip} />
                            </span>
                            <span>
                                <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
                                <span class="block text-[11px] text-neutral-500 dark:text-fg-faint" tabindex="0"
                                    title={`Started: ${row.startedAt}` + (row.status !== 'running' ? `\nEnded: ${row.finishedAt}` : '')}>
                                    {#if row.status === 'running'}
                                        Running for {row.runningFor}
                                    {:else}
                                        <span class="block text-[13px] text-black dark:text-fg">{row.finishedAt}</span>
                                        {row.finishedAgo} · {row.duration}
                                    {/if}
                                </span>
                            </span>
                            <span>{row.size}</span>
                            <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
                            <span class="flex items-center justify-end gap-1" onclick={(event) => event.stopPropagation()}
                                onkeydown={(event) => event.key === 'Enter' && event.stopPropagation()}>
                                {#if can.manageBackups}
                                    {#if row.downloadUrl && data.s3Downloads}
                                        <button type="button" onclick={() => download(row)}
                                            class="icon-button shrink-0" title="Download backup" aria-label="Download backup">
                                            <Reicon name="upload" class="size-3.5 rotate-180" />
                                        </button>
                                    {:else if row.downloadUrl}
                                        <a href={row.downloadUrl} target="_blank" rel="noopener" class="icon-button shrink-0"
                                            title="Download backup" aria-label="Download backup">
                                            <Reicon name="upload" class="size-3.5 rotate-180" />
                                        </a>
                                    {/if}
                                {/if}
                                {#if can.delete}
                                    <ModalConfirmation title="Confirm Backup Deletion?" isErrorButton
                                        checkboxes={row.hasLiveS3Copies ? [{ id: 'delete_backup_s3', label: 'Delete the selected backup permanently from every S3 storage' }] : []}
                                        actions={[row.localStorageDeleted || !row.filename ? 'This backup execution record will be deleted.' : 'This backup will be permanently deleted from local storage.']}
                                        confirmationText={row.filename || row.uuid}
                                        confirmationLabel="Enter the backup filename to confirm."
                                        shortConfirmationLabel="Backup Filename"
                                        onsubmit={(payload) => confirm(urls.deleteExecution, payload, { executionUuid: row.uuid })}>
                                        {#snippet trigger()}
                                            <button type="button"
                                                class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                                title="Delete backup" aria-label="Delete backup">
                                                <Reicon name="trash" class="size-3.5" />
                                            </button>
                                        {/snippet}
                                    </ModalConfirmation>
                                {/if}
                            </span>
                        </div>
                    {/each}
                </div>
                {#if data.lastPage > 1}
                    <TablePagination from={data.from} to={data.to} total={data.total} currentPage={data.currentPage} lastPage={data.lastPage}
                        {loading} onprevious={() => load({ page: data.currentPage - 1 })} onnext={() => load({ page: data.currentPage + 1 })} />
                {/if}
            </div>
        {/if}
    </SettingsSection>
</div>

{#snippet sectionActions()}
    {#if can.delete && data.rows.length > 0}
        <RowActions button>
            {#snippet danger()}
                <ModalConfirmation title="Cleanup Failed Backup Entries?" isErrorButton buttonFullWidth
                    actions={['Permanently delete the execution records of failed backups, with their error messages.', 'Backup files are not changed.']}
                    confirmationText="cleanup failed backups"
                    confirmationLabel="Type cleanup failed backups to confirm."
                    shortConfirmationLabel="Confirmation" confirmWithPassword={false} step2ButtonText="Delete entries"
                    onsubmit={cleanupFailed}>
                    {#snippet trigger()}
                        <RowAction>Clean failed backups</RowAction>
                    {/snippet}
                </ModalConfirmation>
                <ModalConfirmation title="Cleanup Deleted Backup Entries?" isErrorButton buttonFullWidth
                    actions={['Permanently delete execution records already removed from local storage.', 'Actual backup files are not changed.']}
                    confirmationText="cleanup deleted backups"
                    confirmationLabel="Type cleanup deleted backups to confirm."
                    shortConfirmationLabel="Confirmation" confirmWithPassword={false} step2ButtonText="Delete entries"
                    onsubmit={(payload) => confirm(urls.cleanupDeleted, payload)}>
                    {#snippet trigger()}
                        <RowAction>Clean deleted entries</RowAction>
                    {/snippet}
                </ModalConfirmation>
            {/snippet}
        </RowActions>
    {/if}
    {#if data.total > 10}
        <PageSizeSelect selected={data.perPage} onapply={(perPage) => load({ page: 1, perPage })} />
    {/if}
{/snippet}
