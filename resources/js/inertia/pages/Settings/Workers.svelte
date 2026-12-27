<script lang="ts" module>
    /** App\Services\GoWorkers::status(). All times are Unix seconds. */
    type WorkerNode = {
        id: string;
        host: string;
        version: string;
        state: string;
        scheduler: boolean;
        started_at: number;
        seen_at: number;
        pools: { name: string; queues: string[] | null; slots: number; busy: number }[];
        jobs: { id: string; class: string; queue: string; attempt: number; started_at: number }[];
    };

    type Workers = {
        nodes: WorkerNode[];
        queues: { name: string; waiting: number; delayed: number; running: number }[];
    };

    /** App\Services\FailedJobs::latest(). */
    type FailedJob = { uuid: string; class: string; error: string; failed_at: number };

    /** The two largest units of a time, for example "1h 5m". Livewire\Settings\Workers::formatDuration(). */
    function formatDuration(seconds: number): string {
        let rest = Math.max(0, Math.floor(seconds));
        const parts: string[] = [];
        for (const [unit, size] of [['d', 86400], ['h', 3600], ['m', 60], ['s', 1]] as const) {
            if (parts.length > 0 || rest >= size || unit === 's') {
                parts.push(`${Math.floor(rest / size)}${unit}`);
                rest %= size;
            }
        }
        return parts.slice(0, 2).join(' ');
    }

    /** gmdate('Y-m-d H:i:s') */
    const formatTime = (seconds: number): string => new Date(seconds * 1000).toISOString().slice(0, 19).replace('T', ' ');
</script>

<script lang="ts">
    // livewire/settings/workers.blade.php: the Go worker nodes, their running jobs, and the Go queues.
    import { router } from '@inertiajs/svelte';
    import SettingsLayout from '@/components/settings/SettingsLayout.svelte';
    import Button from '@/components/ui/Button.svelte';
    import ClientPagination from '@/components/ui/ClientPagination.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ExperimentalBadge from '@/components/ui/ExperimentalBadge.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import { submitConfirmation } from '@/lib/confirmation';

    // An installation without PHP has no Horizon.
    let { workers, failedJobs, withoutHorizon = false }: { workers: Workers; failedJobs: FailedJob[]; withoutHorizon?: boolean } = $props();

    const nodeGrid = 'grid-cols-[minmax(12rem,1fr)_7rem_6rem_6rem_12rem_7rem_9rem]';
    const jobGrid = 'grid-cols-[minmax(12rem,1fr)_8rem_5rem_7rem_minmax(12rem,1fr)]';
    const queueGrid = 'grid-cols-[minmax(10rem,1fr)_6rem_6rem_6rem]';
    const failedGrid = 'grid-cols-[minmax(12rem,16rem)_minmax(16rem,1fr)_12rem_8rem]';
    const row = 'data-table-row border-b border-neutral-200 text-[13px] text-neutral-700 last:border-b-0 dark:border-white/[0.07] dark:text-fg-dim';
    const strong = 'min-w-0 truncate font-medium text-neutral-950 dark:text-fg';
    const states: Record<string, [string, StatusBadgeType]> = { running: ['Running', 'success'], paused: ['Paused', 'warning'], stopping: ['Stopping', 'warning'] };

    const jobs = $derived(workers.nodes.flatMap((node) => node.jobs.map((job) => ({ ...job, node }))));
    // The time of the last load, so "Last report" changes with the data.
    const loadedAt = $derived((void workers, Date.now() / 1000));

    let perPage = $state(10);
    let selectedPage = $state(1);
    const lastPage = $derived(Math.max(1, Math.ceil(failedJobs.length / perPage)));
    // The list can get shorter while the page is open.
    const page = $derived(Math.min(selectedPage, lastPage));
    const firstRow = $derived((page - 1) * perPage);
    const shownFailedJobs = $derived(failedJobs.slice(firstRow, firstRow + perPage));

    let retrying = $state<string | null>(null);

    async function retry(uuid: string): Promise<void> {
        retrying = uuid;
        try {
            await submitConfirmation(`/settings/workers/failed-jobs/${uuid}/retry`, { password: '', selectedActions: [] }, { only: ['workers', 'failedJobs'] });
        } catch {
            // submitConfirmation() shows the reason. The job can be gone, so the list loads again.
            router.reload({ only: ['workers', 'failedJobs'] });
        } finally {
            retrying = null;
        }
    }

    /** wire:poll.5s */
    $effect(() => {
        const timer = setInterval(() => {
            if (document.visibilityState === 'visible') {
                router.reload({ only: ['workers', 'failedJobs'] });
            }
        }, 5000);
        return () => clearInterval(timer);
    });
</script>

<SettingsLayout>
    <div class="application-settings-form flex min-w-0 flex-col gap-6">
        <SettingsSection title="Workers" flush={workers.nodes.length > 0}
            helper={withoutHorizon ? 'Each worker process of this Coolify instance.' : 'Each Go worker process of this Coolify instance. Horizon runs the jobs that no Go worker runs.'}>
            {#snippet actions()}
                <ExperimentalBadge />
            {/snippet}
            {#if workers.nodes.length === 0}
                <Empty size="sm" title="No Go worker is active" description={withoutHorizon ? 'No job runs until a worker starts.' : 'Horizon runs all jobs.'} iconName="servers" />
            {:else}
                <div class="overflow-x-auto">
                    <div class="data-table min-w-[68rem]">
                        <div class="data-table-header {nodeGrid}">
                            <span>Host</span>
                            <span>Version</span>
                            <span>State</span>
                            <span>Scheduler</span>
                            <span>Started</span>
                            <span>Last report</span>
                            <span>Busy slots</span>
                        </div>
                        {#each workers.nodes as node (node.id)}
                            <div class="{row} {nodeGrid}">
                                <span class={strong} title={node.host}>{node.host}</span>
                                <span class="min-w-0 truncate" title={node.version}>{node.version}</span>
                                <span><StatusBadge status={states[node.state]?.[0] ?? node.state} type={states[node.state]?.[1] ?? 'neutral'} /></span>
                                <span>{node.scheduler ? 'Yes' : 'No'}</span>
                                <span class="tabular-nums">{formatTime(node.started_at)} UTC</span>
                                <span class="tabular-nums">{formatDuration(loadedAt - node.seen_at)} ago</span>
                                <span class="flex min-w-0 flex-col">
                                    {#each node.pools as pool (pool.name)}
                                        <span class="truncate tabular-nums" title={(pool.queues ?? []).join(', ')}>{pool.name}: {pool.busy} / {pool.slots}</span>
                                    {/each}
                                </span>
                            </div>
                        {/each}
                    </div>
                </div>
            {/if}
        </SettingsSection>

        {#if workers.nodes.length > 0}
            <SettingsSection title="Running jobs" flush={jobs.length > 0}>
                {#if jobs.length === 0}
                    <Empty size="sm" title="No running jobs" description="No Go worker runs a job now." />
                {:else}
                    <div class="overflow-x-auto">
                        <div class="data-table min-w-[52rem]">
                            <div class="data-table-header {jobGrid}">
                                <span>Job</span>
                                <span>Queue</span>
                                <span>Attempt</span>
                                <span>Running for</span>
                                <span>Host</span>
                            </div>
                            {#each jobs as job (`${job.node.id}-${job.id}`)}
                                <div class="{row} {jobGrid}">
                                    <span class={strong} title={job.class}>{job.class.split('\\').pop()}</span>
                                    <span>{job.queue}</span>
                                    <span class="tabular-nums">{job.attempt}</span>
                                    <!-- Both times are from the clock of the node. -->
                                    <span class="tabular-nums">{formatDuration(job.node.seen_at - job.started_at)}</span>
                                    <span class="min-w-0 truncate" title={job.node.host}>{job.node.host}</span>
                                </div>
                            {/each}
                        </div>
                    </div>
                {/if}
            </SettingsSection>
        {/if}

        <SettingsSection title="Queues" flush
            helper={withoutHorizon ? 'The jobs that wait for a worker.' : 'The jobs that wait for a Go worker. The queues of Horizon are not in this list.'}>
            <div class="overflow-x-auto">
                <div class="data-table min-w-[34rem]">
                    <div class="data-table-header {queueGrid}">
                        <span>Queue</span>
                        <span class="text-right">Waiting</span>
                        <span class="text-right">Delayed</span>
                        <span class="text-right">Running</span>
                    </div>
                    {#each workers.queues as queue (queue.name)}
                        <div class="{row} {queueGrid}">
                            <span class={strong}>{queue.name}</span>
                            <span class="text-right tabular-nums">{queue.waiting}</span>
                            <span class="text-right tabular-nums">{queue.delayed}</span>
                            <span class="text-right tabular-nums">{queue.running}</span>
                        </div>
                    {/each}
                </div>
            </div>
        </SettingsSection>

        <SettingsSection title="Failed jobs" flush={failedJobs.length > 0}
            helper="The newest 100 jobs that failed. Coolify deletes a failed job after one day.">
            {#if failedJobs.length === 0}
                <Empty size="sm" title="No failed jobs" />
            {:else}
                <div class="overflow-x-auto">
                    <div class="data-table min-w-[56rem]">
                        <div class="data-table-header {failedGrid}">
                            <span>Job</span>
                            <span>Error</span>
                            <span>Failed</span>
                            <span class="text-right">Actions</span>
                        </div>
                        {#each shownFailedJobs as job (job.uuid)}
                            {@const name = job.class.split('\\').pop()}
                            <div class="{row} {failedGrid}">
                                <span class={strong} title={job.class}>{name}</span>
                                <span class="min-w-0 truncate" title={job.error}>{job.error}</span>
                                <span class="tabular-nums">{formatTime(job.failed_at)} UTC</span>
                                <span class="flex items-center justify-end gap-1">
                                    <Button onclick={() => retry(job.uuid)} loading={retrying === job.uuid} disabled={retrying !== null} aria-label="Retry {name}">Retry</Button>
                                    <ModalConfirmation title="Delete failed job?" confirmWithText={false} confirmWithPassword={false} step2ButtonText="Delete job"
                                        actions={[`The failed job ${name} is removed from this list. It does not run again.`]}
                                        onsubmit={(payload) => submitConfirmation(`/settings/workers/failed-jobs/${job.uuid}`, payload, { method: 'DELETE', only: ['failedJobs'] })}>
                                        {#snippet trigger()}
                                            <button type="button" title="Delete" aria-label="Delete {name}"
                                                class="icon-button text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300">
                                                <Reicon name="trash" class="size-3.5" />
                                            </button>
                                        {/snippet}
                                    </ModalConfirmation>
                                </span>
                            </div>
                        {/each}
                    </div>
                </div>
                <ClientPagination total={failedJobs.length} summary="{firstRow + 1}-{firstRow + shownFailedJobs.length} of {failedJobs.length}"
                    bind:page={() => page, (value) => (selectedPage = value)} totalPages={lastPage}
                    storageKey="coolify.page-size.failed-jobs" onpagesize={(size) => { perPage = size; selectedPage = 1; }} />
            {/if}
        </SettingsSection>
    </div>
</SettingsLayout>
