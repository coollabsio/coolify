<script lang="ts">
    // livewire/project/shared/storages/volume-backups/executions.blade.php: the runs of one storage backup schedule,
    // with download, retry of a pending recovery, delete, and the two cleanups. Like the Livewire list it refreshes
    // every 5 seconds and on BackupCreated of the team channel (VolumeBackupController::executions()).
    import { page } from '@inertiajs/svelte';
    import { onDestroy } from 'svelte';
    import { listenTeamEvent, requestJson } from '@/components/server/api';
    import { livePoll } from '@/lib/livePoll';
    import { sectionRequest } from '@/components/resource/section';
    import CopyInput from '@/components/ui/CopyInput.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import PageSizeSelect from '@/components/ui/PageSizeSelect.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import { submitConfirmation, type ConfirmationPayload, type ConfirmationResult } from '@/lib/confirmation';
    import { download as startDownload } from './download';
    import type { ExecutionsPage, ScheduleProps } from './types';

    let { schedule }: { schedule: ScheduleProps } = $props();

    // svelte-ignore state_referenced_locally (the first page of render())
    let data = $state<ExecutionsPage>(schedule.executions ?? { total: 0, page: 1, lastPage: 1, perPage: 10, from: 0, to: 0, executions: [] });
    let loading = $state(false);
    let retrying = $state<number | null>(null);
    let destroyed = false;

    async function load(pageNumber = data.page, perPage = data.perPage): Promise<void> {
        const body = await requestJson<ExecutionsPage>(`${schedule.urls.executions}?page=${pageNumber}&perPage=${perPage}`);
        if (body && !destroyed) {
            data = body;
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

    // An error keeps the confirmation dialog open.
    async function cleanupFailed(): Promise<ConfirmationResult> {
        const result = await sectionRequest(schedule.urls.cleanupFailed, {}, { reload: [] });
        if (!result.ok) {
            throw new Error('The cleanup of the failed backups failed.');
        }
        await load();

        return true;
    }

    async function retry(id: number): Promise<void> {
        retrying = id;
        try {
            await sectionRequest(schedule.urls.retry, { executionId: id }, { reload: [] });
            await load();
        } finally {
            retrying = null;
        }
    }

    // A confirmation dialog: the endpoint answers with a toast; the list then reloads its current page.
    async function confirm(url: string, payload: ConfirmationPayload, extra: Record<string, unknown> = {}): Promise<ConfirmationResult> {
        const result = await submitConfirmation(url, payload, { data: extra, only: ['schedule'] });
        if (result === true) {
            await load();
        }
        return result;
    }

    function download(id: number): void {
        void startDownload({
            direct: !schedule.s3Downloads ? `/download/volume-backup/${id}` : null,
            url: schedule.urls.download,
            data: { executionId: id },
            statusUrl: schedule.urls.downloadStatus,
            isDestroyed: () => destroyed,
        });
    }
</script>

{#snippet deleteConfirmation(execution: ExecutionsPage['executions'][number], inMenu: boolean)}
    <ModalConfirmation title="Confirm Backup Deletion?" isErrorButton={!inMenu} buttonFullWidth={inMenu}
        checkboxes={execution.deleteCheckboxes} actions={execution.deleteActions}
        confirmationText={execution.filename ?? ''}
        confirmationLabel="Please confirm the execution of the actions by entering the Backup Filename below"
        shortConfirmationLabel="Backup Filename"
        onsubmit={(payload) => confirm(schedule.urls.deleteExecution, payload, { executionId: execution.id })}>
        {#snippet trigger()}
            {#if inMenu}
                <RowAction>Delete</RowAction>
            {:else}
                <button type="button"
                    class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                    title="Delete backup" aria-label="Delete backup">
                    <Reicon name="trash" class="size-3.5" />
                </button>
            {/if}
        {/snippet}
    </ModalConfirmation>
{/snippet}

<div>
    <SettingsSection title="Executions" description="Review generated archives, availability, and cleanup status." flush>
        {#snippet actions()}
            <RowActions button>
                {#snippet danger()}
                    <ModalConfirmation title="Cleanup Failed Backup Entries?" isErrorButton buttonFullWidth
                        actions={['This permanently deletes the entries of failed backups that have no local archive, with their error messages.', 'This only removes database entries, not backup files.']}
                        confirmationText="cleanup failed backups"
                        confirmationLabel="Please confirm by typing 'cleanup failed backups' below"
                        shortConfirmationLabel="Confirmation" confirmWithPassword={false} step2ButtonText="Delete entries"
                        onsubmit={cleanupFailed}>
                        {#snippet trigger()}
                            <RowAction>Cleanup failed</RowAction>
                        {/snippet}
                    </ModalConfirmation>
                    <ModalConfirmation title="Cleanup Deleted Backup Entries?" isErrorButton buttonFullWidth
                        actions={['This permanently deletes backup execution entries whose local and S3 files have already been deleted.', 'This only removes database entries, not backup files.']}
                        confirmationText="cleanup deleted backups"
                        confirmationLabel="Please confirm by typing 'cleanup deleted backups' below"
                        shortConfirmationLabel="Confirmation" confirmWithPassword={false} step2ButtonText="Delete entries"
                        onsubmit={(payload) => confirm(schedule.urls.cleanupDeleted, payload)}>
                        {#snippet trigger()}
                            <RowAction>Cleanup deleted</RowAction>
                        {/snippet}
                    </ModalConfirmation>
                {/snippet}
            </RowActions>
        {/snippet}

        {#if data.total > 0}
            <div class="data-table w-full overflow-x-auto">
                <div class="data-table-header volume-backup-executions-grid border-b border-neutral-200 bg-neutral-50 dark:border-white/[0.08] dark:bg-white/[0.05]">
                    <span>Status</span>
                    <span>Archive</span>
                    <span>Time</span>
                    <span>Size</span>
                    <span>Availability</span>
                    <span class="text-right">Actions</span>
                </div>

                {#each data.executions as execution (execution.id)}
                    <div class="data-table-row volume-backup-executions-grid min-h-16 items-center gap-x-3 border-b border-neutral-200 text-[12px] last:border-b-0 dark:border-white/[0.07]">
                        <span>
                            <StatusBadge status={execution.statusLabel} type={execution.statusType} pulse={execution.status === 'running'} />
                        </span>

                        <span class="min-w-0">
                            <CopyInput text={execution.filename ?? 'No archive name'} />
                        </span>

                        <span class="text-[11px] text-neutral-500 dark:text-fg-faint" title={execution.title}>
                            {#if execution.status === 'running'}
                                Running for {execution.runningFor}
                            {:else}
                                <span class="block text-black dark:text-fg">{execution.finishedAt}</span>
                                {execution.finishedAgo} · {execution.duration}
                            {/if}
                        </span>

                        <span class="tabular-nums text-neutral-500 dark:text-fg-dim">{execution.size}</span>

                        <span class="flex flex-wrap gap-1">
                            <StatusBadge status={execution.localDeleted ? 'Local deleted' : 'Local'} type={execution.localDeleted ? 'neutral' : 'success'} />
                            {#each execution.replicas as replica (replica.id)}
                                <StatusBadge label={replica.label} status={replica.status} type={replica.type} title={replica.title ?? undefined} />
                            {/each}
                            {#if execution.legacyS3}
                                <StatusBadge status={execution.legacyS3.status} type={execution.legacyS3.type} />
                            {/if}
                            {#if execution.recoveryPending}
                                {#if execution.recoveryNeedsAttention}
                                    <StatusBadge status="Needs attention ({execution.recoveryErrorLabel})" type="error" />
                                {:else}
                                    <StatusBadge status="Recovery pending" type="warning" title={execution.recoveryTitle ?? undefined} />
                                {/if}
                            {/if}
                        </span>

                        <span class="flex items-center justify-end gap-1">
                            {#if execution.downloadable}
                                <button type="button" class="icon-button shrink-0" onclick={() => download(execution.id)}
                                    title="Download backup" aria-label="Download backup">
                                    <Reicon name="upload" class="size-3.5 rotate-180" />
                                </button>
                            {/if}
                            {#if execution.recoveryPending && execution.status !== 'running'}
                                <RowActions label="Backup actions">
                                    <RowAction disabled={retrying === execution.id} onclick={() => retry(execution.id)}>Retry recovery</RowAction>
                                    {#snippet danger()}
                                        {@render deleteConfirmation(execution, true)}
                                    {/snippet}
                                </RowActions>
                            {:else if execution.status !== 'running'}
                                {@render deleteConfirmation(execution, false)}
                            {/if}
                        </span>

                        {#if execution.message}
                            <pre class="volume-backup-execution-message col-span-6 min-w-0 max-w-full max-h-20 overflow-y-auto overflow-x-hidden bg-transparent py-2 text-[11px] break-words whitespace-pre-wrap text-neutral-600 dark:text-fg-dim">{execution.message}</pre>
                        {/if}
                    </div>
                {/each}
                <TablePagination from={data.from} to={data.to} total={data.total} currentPage={data.page} lastPage={data.lastPage}
                    {loading} onprevious={() => go(data.page - 1)} onnext={() => go(data.page + 1)}>
                    {#snippet pageSize()}
                        <PageSizeSelect selected={data.perPage} storageKey="coolify.page-size.volume-backup-executions"
                            onapply={(size) => go(1, size)} />
                    {/snippet}
                </TablePagination>
            </div>
        {:else}
            <Empty size="sm" title="No executions" description="Run the backup schedule to create its first execution." iconName="storages" />
        {/if}
    </SettingsSection>
</div>
