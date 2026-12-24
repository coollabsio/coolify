<script lang="ts">
    // The "Executions" card of livewire/project/cluster-application/{database-backups,volume-backups}.blade.php. The page polls
    // while a listed execution runs (ClusterBackupsSection pollInterval).
    import type { SectionRefresh } from '@/components/resource/section';
    import CopyInput from '@/components/ui/CopyInput.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import { submitConfirmation, type ConfirmationPayload, type ConfirmationResult } from '@/lib/confirmation';
    import type { Schedule } from './types';

    let { schedule, refresh }: { schedule: Schedule; refresh: SectionRefresh } = $props();

    const isDatabase = $derived(schedule.kind === 'database');
    const executions = $derived(schedule.executions);
    const columns = $derived(isDatabase
        ? 'grid-cols-[6.5rem_6rem_minmax(11rem,1fr)_9.5rem_5rem_4.5rem]'
        : 'grid-cols-[6.5rem_minmax(11rem,1fr)_9.5rem_5rem_8rem_4.5rem]');
    let loading = $state(false);

    async function go(page: number): Promise<void> {
        loading = true;
        await refresh({ query: `?page=${page}` });
        loading = false;
    }

    function confirm(url: string, executionId: number, payload: ConfirmationPayload): Promise<ConfirmationResult> {
        return submitConfirmation(url, payload, { data: { executionId }, only: ['sectionProps'] });
    }
</script>

<div>
    <SettingsSection title="Executions" flush
        description={isDatabase
            ? 'Dumps in S3, with their size and SHA-256 checksum. Import one into the running database.'
            : 'Archives in S3, with their size and SHA-256 checksum.'}>
        {#if executions.total > 0}
            <div class="data-table w-full overflow-x-auto">
                <div class={['data-table-header grid border-b border-neutral-200 bg-neutral-50 dark:border-white/[0.08] dark:bg-white/[0.05]', columns]}>
                    <span>Status</span>
                    {#if isDatabase}
                        <span>Database</span>
                    {/if}
                    <span>Archive</span>
                    <span>Time</span>
                    <span>Size</span>
                    {#if !isDatabase}
                        <span>Availability</span>
                    {/if}
                    <span class="text-right">Actions</span>
                </div>
                {#each executions.rows as execution (execution.id)}
                    <div class={['data-table-row grid min-h-16 items-center gap-x-3 border-b border-neutral-200 text-[12px] last:border-b-0 dark:border-white/[0.07]', columns]}>
                        <span>
                            <StatusBadge status={execution.statusLabel} type={execution.statusType} pulse={execution.running} />
                        </span>
                        {#if isDatabase}
                            <span class="truncate text-neutral-950 dark:text-fg">{execution.database}</span>
                        {/if}
                        <span class="min-w-0">
                            <CopyInput text={execution.filename ?? 'No archive name'} />
                            {#if execution.sha256}
                                <span class="mt-1 block truncate font-mono text-[10px] text-neutral-500 dark:text-fg-faint" title="SHA-256 {execution.sha256}">sha256 {execution.sha256}</span>
                            {/if}
                        </span>
                        <span class="text-[11px] text-neutral-500 dark:text-fg-faint">
                            {#if execution.running}
                                Running for {execution.runningFor}
                            {:else}
                                <span class="block text-black dark:text-fg">{execution.finishedAt}</span>
                                {execution.finishedAgo}
                            {/if}
                        </span>
                        <span class="tabular-nums text-neutral-500 dark:text-fg-dim">{execution.size}</span>
                        {#if !isDatabase}
                            <span class="flex flex-wrap gap-1">
                                {#each execution.replicas as replica (replica.id)}
                                    <StatusBadge label={replica.label} status={replica.status} type={replica.type} />
                                {/each}
                            </span>
                        {/if}
                        <span class="flex items-center justify-end gap-1">
                            {#if execution.canRestore && schedule.urls.restore}
                                {@const restoreUrl = schedule.urls.restore}
                                <ModalConfirmation title="Import this backup?"
                                    actions={[
                                        `The dump is imported into the running database ${schedule.databaseName}.`,
                                        'Tables, collections, or keys in the dump replace the current ones.',
                                        'Data that is not in the dump can stay. Redis, KeyDB, and Dragonfly replace the whole dataset.',
                                    ]}
                                    confirmationText={schedule.databaseName}
                                    confirmationLabel="Please confirm the execution of the actions by entering the Database Name below"
                                    shortConfirmationLabel="Database Name"
                                    onsubmit={(payload) => confirm(restoreUrl, execution.id, payload)}>
                                    {#snippet trigger()}
                                        <button type="button" class="icon-button shrink-0" title="Import backup" aria-label="Import backup">
                                            <Reicon name="time-back" class="size-3.5" />
                                        </button>
                                    {/snippet}
                                </ModalConfirmation>
                            {/if}
                            {#if !execution.running}
                                <ModalConfirmation title="Confirm Backup Deletion?" isErrorButton
                                    checkboxes={execution.inS3 ? [{ id: 'delete_backup_s3', label: 'Delete the archive permanently from S3', checked: true }] : []}
                                    actions={['This backup execution record will be deleted.']}
                                    confirmationText={execution.confirmationText}
                                    confirmationLabel="Please confirm the execution of the actions by entering the Backup Filename below"
                                    shortConfirmationLabel="Backup Filename"
                                    onsubmit={(payload) => confirm(schedule.urls.deleteExecution, execution.id, payload)}>
                                    {#snippet trigger()}
                                        <button type="button" title="Delete backup" aria-label="Delete backup"
                                            class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300">
                                            <Reicon name="trash" class="size-3.5" />
                                        </button>
                                    {/snippet}
                                </ModalConfirmation>
                            {/if}
                        </span>
                        {#if execution.message}
                            <pre class="volume-backup-execution-message col-span-6 min-w-0 max-w-full max-h-20 overflow-y-auto overflow-x-hidden bg-transparent py-2 text-[11px] break-words whitespace-pre-wrap text-neutral-600 dark:text-fg-dim">{execution.message}</pre>
                        {/if}
                    </div>
                {/each}
                <TablePagination from={executions.from} to={executions.to} total={executions.total} currentPage={executions.page}
                    lastPage={executions.lastPage} {loading} onprevious={() => go(executions.page - 1)} onnext={() => go(executions.page + 1)} />
            </div>
        {:else}
            <Empty size="sm" title="No executions" description="Run the backup schedule to create its first execution." iconName="storages" />
        {/if}
    </SettingsSection>
</div>
