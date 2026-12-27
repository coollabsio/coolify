<script lang="ts" module>
    import type { StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

    /** One row of BackupController::executionRow(). */
    export type ExecutionRow = {
        id: number;
        status: string;
        statusLabel: string;
        statusType: StatusBadgeType;
        databaseName: string;
        filename: string | null;
        basename: string | null;
        title: string;
        runningFor: string | null;
        finishedAt: string;
        finishedAgo: string;
        duration: string;
        size: string;
        localDeleted: boolean;
        replicas: { id: number; label: string; status: string | null; type: StatusBadgeType; title: string | null }[];
        legacyS3: { status: string; type: StatusBadgeType } | null;
        deleteActions: string[];
        deleteCheckboxes: { id: string; label: string }[];
        message: string | null;
    };

    export type ExecutionsPage = { count: number; skip: number; take: number; executions: ExecutionRow[] };
</script>

<script lang="ts">
    // livewire/project/database/backup-executions.blade.php: the runs of the schedule, ten per page. The first
    // page refreshes every 5 seconds and on BackupCreated of the team channel, like the Livewire list.
    import { keepSvelteUi } from '@/lib/shell.svelte';
    import { page } from '@inertiajs/svelte';
    import { onDestroy } from 'svelte';
    import type { BackupPageUrls } from './BackupSchedule.svelte';
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import { submitConfirmation, type ConfirmationPayload, type ConfirmationResult } from '@/lib/confirmation';
    import { toast, type ToastType } from '@/lib/toast';
    import { listenTeamEvent } from '@/components/server/api';
    import { livePoll } from '@/lib/livePoll';
    import { onPropReload } from '@/lib/propReload';

    let { initial, urls, s3Downloads }: { initial: ExecutionsPage; urls: BackupPageUrls; s3Downloads: boolean } = $props();

    // svelte-ignore state_referenced_locally (the first page of mount())
    let data = $state<ExecutionsPage>(initial);
    let destroyed = false;

    const showPrev = $derived(data.skip > 0);
    const showNext = $derived(data.executions.length >= data.take);

    function headers(): Record<string, string> {
        return {
            Accept: 'application/json',
            'Content-Type': 'application/json',
            'X-Requested-With': 'XMLHttpRequest',
            'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '',
        };
    }

    async function load(skip = data.skip): Promise<void> {
        const response = await fetch(`${urls.executions}?skip=${skip}`, { headers: headers(), credentials: 'same-origin' });
        if (response.ok && !destroyed) {
            data = (await response.json()) as ExecutionsPage;
        }
    }

    // wire:poll.5000ms on the first page only, and BackupCreated on the team channel (refreshBackupExecutions()). A
    // running execution has no event for its running time or for a crashed job, so it keeps the 5 s poll.
    const teamId = (page.props.auth as { team?: { id: number } | null } | undefined)?.team?.id;
    const stopPolling = livePoll({
        refresh: () => {
            if (data.skip === 0) {
                void load(0);
            }
        },
        interval: 5000,
        listen: (refresh) => [listenTeamEvent(teamId, 'BackupCreated', refresh)],
        keepPolling: () => data.executions.some((execution) => execution.status === 'running'),
    });

    // A reload of the executions (for example after "Back up now"). It reads the list again, because BackupCreated can
    // bring a newer list than the prop while the reload runs.
    onPropReload('executions', () => {
        if (data.skip === 0) {
            void load(0);
        }
    });

    onDestroy(() => {
        destroyed = true;
        stopPolling();
    });

    async function postJson(url: string, body: Record<string, unknown> = {}): Promise<{ ok: boolean; body: Record<string, unknown> }> {
        const response = await fetch(url, { method: 'POST', headers: headers(), credentials: 'same-origin', body: JSON.stringify(body) });

        return { ok: response.ok, body: (await response.json().catch(() => ({}))) as Record<string, unknown> };
    }

    function showToast(body: Record<string, unknown>): void {
        const bodyToast = body.toast as { type: ToastType; title: string; description?: string } | undefined;
        if (bodyToast) {
            toast(bodyToast.type, bodyToast.title, bodyToast.description);
        } else if (typeof body.message === 'string') {
            toast('error', 'Error', body.message);
        }
    }

    // An error keeps the confirmation dialog open.
    async function cleanupFailed(): Promise<ConfirmationResult> {
        const result = await postJson(urls.cleanupFailed);
        showToast(result.body);
        if (!result.ok) {
            throw new Error('The cleanup of the failed backups failed.');
        }
        await load();

        return true;
    }

    // A confirmation dialog: the endpoint answers with a toast; the list then reloads its current page.
    async function confirm(url: string, payload: ConfirmationPayload, extra: Record<string, unknown> = {}): Promise<ConfirmationResult> {
        const result = await submitConfirmation(url, payload, { data: extra, only: ['executions'] });
        if (result === true) {
            await load();
        }

        return result;
    }

    // download_file(): without the instance download S3 storage the browser opens the download route.
    async function download(id: number): Promise<void> {
        if (!s3Downloads) {
            window.open(`/download/backup/${id}`, '_blank');

            return;
        }
        const result = await postJson(urls.download, { executionId: id });
        showToast(result.body);
        if (typeof result.body.url === 'string') {
            window.location.href = keepSvelteUi(result.body.url);
        } else if (typeof result.body.downloadId === 'string') {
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
</script>

<div>
    <section class="application-settings-section overflow-hidden">
        <div class="application-settings-section-header">
            <div>
                <h2>Executions</h2>
            </div>
            <div class="flex flex-wrap items-center gap-2">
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
            </div>
        </div>

        <div class="application-settings-section-body p-0!">
            {#if data.count === 0}
                <div class="p-4">
                    <Empty size="sm" title="No backup executions"
                        description="Execution history appears here after the schedule runs."
                        iconName="browser-terminal" />
                </div>
            {:else}
                <div class="data-table deployment-table-scroll backup-executions-table-scroll">
                    <div class="data-table-header backup-executions-table-grid h-auto rounded-none px-4 py-2.5 text-[11px]">
                        <span>Status</span>
                        <span>Database</span>
                        <span>Archive</span>
                        <span>Time</span>
                        <span>Size</span>
                        <span>Availability</span>
                        <span class="text-right">Actions</span>
                    </div>
                    {#each data.executions as execution (execution.id)}
                        <div class="backup-execution-row border-b border-neutral-200 dark:border-white/[0.06]">
                            <div class="data-table-row backup-executions-table-grid min-h-14 px-4 py-2.5">
                                <div class="flex items-center gap-2">
                                    <StatusBadge status={execution.statusLabel} type={execution.statusType} pulse={execution.status === 'running'} />
                                </div>
                                <div class="truncate text-[12px] font-medium text-black dark:text-fg">
                                    {execution.databaseName}
                                </div>
                                <div class="flex min-w-0 items-center gap-1">
                                    {#if execution.filename}
                                        <span class="truncate font-mono text-[12px] text-black dark:text-fg" title={execution.filename}>{execution.basename}</span>
                                        <CopyButton value={execution.filename} label="Copy archive path" />
                                    {:else}
                                        <span class="text-neutral-500 dark:text-fg-faint">-</span>
                                    {/if}
                                </div>
                                <div class="text-[11px] text-neutral-500 dark:text-fg-faint" title={execution.title}>
                                    {#if execution.status === 'running'}
                                        Running for {execution.runningFor}
                                    {:else}
                                        <div class="text-black dark:text-fg">
                                            {execution.finishedAt}
                                        </div>
                                        <div>{execution.finishedAgo} · {execution.duration}</div>
                                    {/if}
                                </div>
                                <div class="tabular-nums text-neutral-500 dark:text-fg-dim">
                                    {execution.size}
                                </div>
                                <div class="flex flex-wrap items-center gap-1.5">
                                    <StatusBadge status={execution.localDeleted ? 'Local deleted' : 'Local'} type={execution.localDeleted ? 'neutral' : 'success'} />
                                    {#each execution.replicas as replica (replica.id)}
                                        <StatusBadge label={replica.label} status={replica.status} type={replica.type} title={replica.title ?? undefined} />
                                    {/each}
                                    {#if execution.legacyS3}
                                        <StatusBadge status={execution.legacyS3.status} type={execution.legacyS3.type} />
                                    {/if}
                                </div>
                                <div class="flex items-center justify-end gap-1">
                                    {#if execution.status === 'success'}
                                        <button type="button" class="icon-button shrink-0" onclick={() => download(execution.id)}
                                            title="Download backup" aria-label="Download backup">
                                            <Reicon name="upload" class="size-3.5 rotate-180" />
                                        </button>
                                    {/if}
                                    <ModalConfirmation title="Confirm Backup Deletion?" isErrorButton
                                        checkboxes={execution.deleteCheckboxes} actions={execution.deleteActions}
                                        confirmationText={execution.filename ?? ''}
                                        confirmationLabel="Enter the backup filename to confirm."
                                        shortConfirmationLabel="Backup Filename"
                                        onsubmit={(payload) => confirm(urls.deleteExecution, payload, { executionId: execution.id })}>
                                        {#snippet trigger()}
                                            <button type="button"
                                                class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                                title="Delete backup" aria-label="Delete backup">
                                                <Reicon name="trash" class="size-3.5" />
                                            </button>
                                        {/snippet}
                                    </ModalConfirmation>
                                </div>
                            </div>
                            {#if execution.message}
                                <div class="px-4 pb-3">
                                    <pre class={[
                                        'max-h-48 overflow-auto whitespace-pre-wrap break-words font-mono text-[11px] leading-5',
                                        execution.status === 'failed' ? 'text-red-600 dark:text-red-400' : 'text-neutral-500 dark:text-fg-faint',
                                    ]}>{execution.message}</pre>
                                </div>
                            {/if}
                        </div>
                    {/each}
                </div>

                <div class="flex min-h-11 items-center justify-between border-t border-neutral-200 px-4 text-[11px] text-neutral-500 dark:border-white/[0.08] dark:text-fg-faint">
                    <span>
                        {data.skip + 1}-{Math.min(data.skip + data.take, data.count)} of
                        {data.count}
                    </span>
                    <div class="flex items-center gap-1">
                        <button type="button" class="icon-button" disabled={!showPrev}
                            onclick={() => load(Math.max(0, data.skip - data.take))} aria-label="Previous page">
                            <Reicon name="arrow-right" class="size-3.5 rotate-180" />
                        </button>
                        <button type="button" class="icon-button" disabled={!showNext}
                            onclick={() => load(data.skip + data.take)} aria-label="Next page">
                            <Reicon name="arrow-right" class="size-3.5" />
                        </button>
                    </div>
                </div>
            {/if}
        </div>
    </section>
</div>
