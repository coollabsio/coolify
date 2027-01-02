<script lang="ts">
    // livewire/project/database/backup/execution-history.blade.php: the executions of every schedule of the database,
    // sorted and paged on the server (DatabaseBackupsController::executions()). The first page refreshes every 5
    // seconds and on BackupCreated of the team channel; a row opens the execution dialog.
    import { download as startDownload } from '@/components/backups/download';
    import { cleanupFailedBackups, refreshExecutions } from '@/components/backups/executions';
    import CleanupMenu from '@/components/backups/CleanupMenu.svelte';
    import ExecutionDialog from '@/components/backups/ExecutionDialog.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import PageSizeSelect from '@/components/ui/PageSizeSelect.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import Loading from '@/components/ui/table/Loading.svelte';
    import SortHeader from '@/components/ui/table/SortHeader.svelte';
    import { submitConfirmation, type ConfirmationPayload, type ConfirmationResult } from '@/lib/confirmation';
    import S3StorageLabel from './S3StorageLabel.svelte';
    import type { DatabaseBackupsCan, DatabaseBackupsUrls, ExecutionRow, ExecutionsPage } from './types';
    import { onPropReload } from '@/lib/propReload';
    import { requestJson } from '@/lib/http';

    let { initial, can, urls }: { initial: ExecutionsPage; can: DatabaseBackupsCan; urls: DatabaseBackupsUrls } = $props();

    // svelte-ignore state_referenced_locally (the first page of render())
    let data = $state<ExecutionsPage>(initial);
    let sortBy = $state(initial.sort);
    let loading = $state(false);
    let selected = $state<ExecutionRow | null>(null);
    let executionOpen = $state(false);

    async function load({ page: pageNumber = data.currentPage, perPage = data.perPage, sort = sortBy, quiet = false } = {}): Promise<void> {
        if (!quiet) {
            loading = true;
        }
        const query = new URLSearchParams({ page: String(pageNumber), perPage: String(perPage), sort });
        const next = await requestJson<ExecutionsPage>(`${urls.executions}?${query}`, { quiet });
        loading = false;
        if (next && !isDestroyed()) {
            data = next;
            sortBy = data.sort;
        }
    }

    const isDestroyed = refreshExecutions({
        canRefresh: () => data.currentPage === 1 && !loading,
        refresh: () => load({ quiet: true }),
        statuses: () => data.rows,
    });

    // A reload of the executions (for example after "Back up now"). It reads the list again, because BackupCreated can
    // bring a newer list than the prop while the reload runs.
    onPropReload('executions', () => {
        if (data.currentPage === 1) {
            void load({ quiet: true });
        }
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

    // downloadExecution() with the instance download S3 storage.
    const download = (row: ExecutionRow): Promise<void> =>
        startDownload({ direct: null, url: urls.download, data: { executionUuid: row.uuid }, statusUrl: urls.downloadStatus, isDestroyed });

    const showActions = $derived(data.total > 10 || (can.delete && data.rows.length > 0));
</script>

<div>
    {#if selected}
        <ExecutionDialog execution={selected} label="Schedule" name={selected.schedule} started={selected.startedAt} bind:open={executionOpen} onclose={() => (selected = null)} />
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
        <CleanupMenu oncleanfailed={() => cleanupFailedBackups(urls.cleanupFailed, load, ['schedules'])} oncleandeleted={(payload) => confirm(urls.cleanupDeleted, payload)} />
    {/if}
    {#if data.total > 10}
        <PageSizeSelect selected={data.perPage} onapply={(perPage) => load({ page: 1, perPage })} />
    {/if}
{/snippet}
