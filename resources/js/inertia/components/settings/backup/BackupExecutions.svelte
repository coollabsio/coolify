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
    import type { BackupPageUrls } from './BackupSchedule.svelte';
    import { download as startDownload } from '@/components/backups/download';
    import { cleanupFailedBackups, refreshExecutions } from '@/components/backups/executions';
    import CleanupMenu from '@/components/backups/CleanupMenu.svelte';
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { submitConfirmation, type ConfirmationPayload, type ConfirmationResult } from '@/lib/confirmation';
    import { onPropReload } from '@/lib/propReload';
    import { requestJson } from '@/lib/http';

    let { initial, urls, s3Downloads }: { initial: ExecutionsPage; urls: BackupPageUrls; s3Downloads: boolean } = $props();

    // svelte-ignore state_referenced_locally (the first page of mount())
    let data = $state<ExecutionsPage>(initial);

    const showPrev = $derived(data.skip > 0);
    const showNext = $derived(data.executions.length >= data.take);

    async function load(skip = data.skip, quiet = false): Promise<void> {
        const next = await requestJson<ExecutionsPage>(`${urls.executions}?skip=${skip}`, { quiet });
        if (next && !isDestroyed()) {
            data = next;
        }
    }

    const isDestroyed = refreshExecutions({
        canRefresh: () => data.skip === 0,
        refresh: () => load(0, true),
        statuses: () => data.executions,
    });

    // A reload of the executions (for example after "Back up now"). It reads the list again, because BackupCreated can
    // bring a newer list than the prop while the reload runs.
    onPropReload('executions', () => {
        if (data.skip === 0) {
            void load(0, true);
        }
    });

    // A confirmation dialog: the endpoint answers with a toast; the list then reloads its current page.
    async function confirm(url: string, payload: ConfirmationPayload, extra: Record<string, unknown> = {}): Promise<ConfirmationResult> {
        const result = await submitConfirmation(url, payload, { data: extra, only: ['executions'] });
        if (result === true) {
            await load();
        }

        return result;
    }

    // download_file(): without the instance download S3 storage the browser opens the download route.
    const download = (id: number): Promise<void> => startDownload({
        direct: s3Downloads ? null : `/download/backup/${id}`,
        url: urls.download,
        data: { executionId: id },
        statusUrl: urls.downloadStatus,
        isDestroyed,
    });
</script>

<div>
    <section class="application-settings-section overflow-hidden">
        <div class="application-settings-section-header">
            <div>
                <h2>Executions</h2>
            </div>
            <div class="flex flex-wrap items-center gap-2">
                <CleanupMenu oncleanfailed={() => cleanupFailedBackups(urls.cleanupFailed, load)} oncleandeleted={(payload) => confirm(urls.cleanupDeleted, payload)} />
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
