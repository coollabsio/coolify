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
        queued_jobs: { id: string; class: string; queue: string; queued_at: number | null; available_at: number | null }[];
    };

    /** App\Services\FailedJobs::latest(). */
    type FailedJob = { uuid: string; class: string; error: string; failed_at: number };

    /** App\Services\FailedJobs::find(). */
    type FailedJobDetails = FailedJob & { queue: string | null; tags: string[]; exception: string };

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
    import { requestJson } from '@/components/server/api';
    import SettingsLayout from '@/components/settings/SettingsLayout.svelte';
    import Button from '@/components/ui/Button.svelte';
    import ClientPagination from '@/components/ui/ClientPagination.svelte';
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ExperimentalBadge from '@/components/ui/ExperimentalBadge.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import { submitConfirmation } from '@/lib/confirmation';

    // An installation without PHP has no Horizon.
    let { workers, failedJobs, withoutHorizon = false }: { workers: Workers; failedJobs: FailedJob[]; withoutHorizon?: boolean } = $props();

    const nodeGrid = 'grid-cols-[minmax(9rem,1fr)_5rem_6rem_5rem_10rem_6rem_5rem_5.5rem]';
    const jobGrid = 'grid-cols-[minmax(12rem,1fr)_8rem_5rem_7rem_minmax(12rem,1fr)]';
    const queuedGrid = 'grid-cols-[minmax(12rem,1fr)_8rem_12rem_10rem]';
    const queueGrid = 'grid-cols-[minmax(10rem,1fr)_6rem_6rem_6rem]';
    const failedGrid = 'grid-cols-[minmax(12rem,16rem)_minmax(16rem,1fr)_12rem_8rem]';
    const row = 'data-table-row border-b border-neutral-200 text-[13px] text-neutral-700 last:border-b-0 dark:border-white/[0.07] dark:text-fg-dim';
    const strong = 'min-w-0 truncate font-medium text-neutral-950 dark:text-fg';
    const states: Record<string, [string, StatusBadgeType]> = { running: ['Running', 'success'], paused: ['Paused', 'warning'], stopping: ['Stopping', 'warning'] };

    const sum = (pools: WorkerNode['pools'], key: 'busy' | 'slots'): number => pools.reduce((total, pool) => total + pool[key], 0);
    const jobs = $derived(workers.nodes.flatMap((node) => node.jobs.map((job) => ({ ...job, node }))));
    // The time of the last load, so "Last report" changes with the data.
    const loadedAt = $derived((void workers, Date.now() / 1000));

    let queuedPerPage = $state(10);
    let selectedQueuedPage = $state(1);
    const lastQueuedPage = $derived(Math.max(1, Math.ceil(workers.queued_jobs.length / queuedPerPage)));
    const queuedPage = $derived(Math.min(selectedQueuedPage, lastQueuedPage));
    const firstQueuedRow = $derived((queuedPage - 1) * queuedPerPage);
    const shownQueuedJobs = $derived(workers.queued_jobs.slice(firstQueuedRow, firstQueuedRow + queuedPerPage));

    let perPage = $state(10);
    let selectedPage = $state(1);
    const lastPage = $derived(Math.max(1, Math.ceil(failedJobs.length / perPage)));
    // The list can get shorter while the page is open.
    const page = $derived(Math.min(selectedPage, lastPage));
    const firstRow = $derived((page - 1) * perPage);
    const shownFailedJobs = $derived(failedJobs.slice(firstRow, firstRow + perPage));

    let selected = $state<FailedJobDetails | null>(null);
    let detailsOpen = $state(false);

    /** requestJson() shows the reason of an error, for example when the job is gone. */
    async function show(uuid: string): Promise<void> {
        const job = await requestJson<FailedJobDetails>(`/settings/workers/failed-jobs/${uuid}`);
        if (job) {
            selected = job;
            detailsOpen = true;
        }
    }

    /** A host can have two processes for a short time during a restart. */
    const safeToRestart = (host: string): boolean => workers.nodes.every((node) => node.host !== host || (node.state === 'paused' && node.jobs.length === 0));
    const workerUrl = (host: string, action: 'pause' | 'continue'): string => `/settings/workers/${encodeURIComponent(host)}/${action}`;
    let continuing = $state<string | null>(null);

    async function continueWorker(host: string): Promise<void> {
        continuing = host;
        try {
            await submitConfirmation(workerUrl(host, 'continue'), { password: '', selectedActions: [] }, { only: ['workers'] });
        } catch {
            // submitConfirmation() shows the reason.
        } finally {
            continuing = null;
        }
    }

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

    /** wire:poll.1s, and at once when the tab is visible again. A slow answer does not start a second request. */
    $effect(() => {
        let loading = false;
        const refresh = () => {
            if (loading || document.visibilityState !== 'visible') {
                return;
            }
            loading = true;
            router.reload({ only: ['workers', 'failedJobs'], onFinish: () => (loading = false) });
        };
        const timer = setInterval(refresh, 1000);
        document.addEventListener('visibilitychange', refresh);
        return () => {
            clearInterval(timer);
            document.removeEventListener('visibilitychange', refresh);
        };
    });
</script>

<Modal title="Failed job" bind:open={detailsOpen} isLarge>
    {#if selected}
        <div class="flex flex-col gap-5">
            <div class="grid gap-4 sm:grid-cols-2">
                <div class="min-w-0"><p class="text-xs text-neutral-500 dark:text-fg-dim">Job</p><p class="mt-1 text-sm font-medium break-all">{selected.class}</p></div>
                <div class="min-w-0"><p class="text-xs text-neutral-500 dark:text-fg-dim">Failed</p><p class="mt-1 text-sm font-medium">{formatTime(selected.failed_at)} UTC</p></div>
                <div class="min-w-0"><p class="text-xs text-neutral-500 dark:text-fg-dim">Queue</p><p class="mt-1 text-sm font-medium">{selected.queue ?? '-'}</p></div>
                <div class="min-w-0"><p class="text-xs text-neutral-500 dark:text-fg-dim">UUID</p><p class="mt-1 text-sm font-medium break-all">{selected.uuid}</p></div>
                {#if selected.tags.length > 0}
                    <div class="min-w-0 sm:col-span-2"><p class="text-xs text-neutral-500 dark:text-fg-dim">Related records</p><p class="mt-1 text-sm font-medium break-all">{selected.tags.join(', ')}</p></div>
                {/if}
            </div>
            <div>
                <div class="flex items-center justify-between"><p class="text-xs text-neutral-500 dark:text-fg-dim">Error</p><CopyButton value={selected.exception} label="Copy error" /></div>
                <pre class="mt-1 max-h-[60vh] overflow-auto rounded-md bg-neutral-100 p-3 font-mono text-xs whitespace-pre-wrap break-words dark:bg-black/20">{selected.exception || 'The job has no error text.'}</pre>
            </div>
        </div>
    {/if}
</Modal>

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
                    <div class="data-table min-w-[58rem]">
                        <div class="data-table-header {nodeGrid}">
                            <span>Host</span>
                            <span>Version</span>
                            <span>State</span>
                            <span>Scheduler</span>
                            <span>Started</span>
                            <span>Last report</span>
                            <span>Busy slots</span>
                            <span class="text-right">Actions</span>
                        </div>
                        {#each workers.nodes as node (node.id)}
                            <div class="border-b border-neutral-200 last:border-b-0 dark:border-white/[0.07]">
                                <div class="{row} {nodeGrid} border-b-0">
                                    <span class={strong} title={node.host}>{node.host}</span>
                                    <span class="min-w-0 truncate" title={node.version}>{node.version}</span>
                                    <span><StatusBadge status={states[node.state]?.[0] ?? node.state} type={states[node.state]?.[1] ?? 'neutral'} />
                                        {#if safeToRestart(node.host)}<span class="block text-xs text-emerald-700 dark:text-emerald-400">Safe to restart</span>{/if}</span>
                                    <span>{node.scheduler ? 'Yes' : 'No'}</span>
                                    <span class="tabular-nums">{formatTime(node.started_at)} UTC</span>
                                    <span class="tabular-nums">{formatDuration(loadedAt - node.seen_at)} ago</span>
                                    <span class="tabular-nums">{sum(node.pools, 'busy')} / {sum(node.pools, 'slots')}</span>
                                    <span class="flex justify-end">
                                        {#if node.state === 'paused'}
                                            <Button onclick={() => continueWorker(node.host)} loading={continuing === node.host} disabled={continuing !== null} aria-label="Continue {node.host}">Continue</Button>
                                        {:else if node.state === 'running'}
                                            <ModalConfirmation title="Pause worker?" confirmWithText={false} confirmWithPassword={false} step2ButtonText="Pause worker"
                                                warningMessage="You can continue this worker at any time. A pause ends after 7 days or when the worker restarts."
                                                actions={[`The worker ${node.host} finishes its running jobs and takes no new one.`, 'When no other worker runs, all jobs wait until you continue this worker.']}
                                                onsubmit={(payload) => submitConfirmation(workerUrl(node.host, 'pause'), payload, { only: ['workers'] })}>
                                                {#snippet trigger()}
                                                    <Button aria-label="Pause {node.host}">Pause</Button>
                                                {/snippet}
                                            </ModalConfirmation>
                                        {/if}
                                    </span>
                                </div>
                                <div class="grid grid-cols-[repeat(auto-fit,minmax(6.75rem,1fr))] gap-x-4 gap-y-3 px-4 pt-1 pb-4">
                                    {#each node.pools as pool (pool.name)}
                                        <div class="min-w-0 text-xs" title="Queues: {(pool.queues ?? []).join(', ')}">
                                            <div class="truncate text-neutral-500 dark:text-fg-dim">{pool.name}</div>
                                            <div class="tabular-nums {pool.busy > 0 ? 'font-medium text-neutral-950 dark:text-fg' : 'text-neutral-500 dark:text-fg-dim'}">{pool.busy} / {pool.slots}</div>
                                            <div role="meter" aria-label="Busy slots of {pool.name}" aria-valuemin="0" aria-valuemax={pool.slots} aria-valuenow={pool.busy} class="mt-1.5 h-1.5 overflow-hidden rounded-full bg-neutral-200 dark:bg-white/10">
                                                {#if pool.busy > 0}
                                                    <div class="h-full min-w-1.5 rounded-full transition-[width] duration-300 {pool.busy >= pool.slots ? 'bg-orange-400 dark:bg-warning' : 'bg-accent'}" style="width: {Math.min(100, pool.busy / pool.slots * 100)}%"></div>
                                                {/if}
                                            </div>
                                        </div>
                                    {/each}
                                </div>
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

        <SettingsSection title="Queued jobs" flush={workers.queued_jobs.length > 0} helper="The next 50 jobs of each queue that no worker runs now. A new job is in the inbox until a worker moves it to its queue.">
            {#if workers.queued_jobs.length === 0}
                <Empty size="sm" title="No queued jobs" />
            {:else}
                <div class="overflow-x-auto">
                    <div class="data-table min-w-[44rem]">
                        <div class="data-table-header {queuedGrid}">
                            <span>Job</span>
                            <span>Queue</span>
                            <span>Queued</span>
                            <span>Status</span>
                        </div>
                        <!-- No key: a job can be in two queues for a moment. -->
                        {#each shownQueuedJobs as job}
                            <div class="{row} {queuedGrid}">
                                <span class={strong} title={job.class}>{job.class.split('\\').pop()}</span>
                                <span>{job.queue}</span>
                                <span class="tabular-nums">{job.queued_at === null ? '-' : `${formatTime(job.queued_at)} UTC`}</span>
                                <span class="tabular-nums">
                                    {#if job.available_at !== null}Starts in {formatDuration(job.available_at - loadedAt)}{:else if job.queued_at !== null}Waiting {formatDuration(loadedAt - job.queued_at)}{:else}Waiting{/if}
                                </span>
                            </div>
                        {/each}
                    </div>
                </div>
                <ClientPagination total={workers.queued_jobs.length} summary="{firstQueuedRow + 1}-{firstQueuedRow + shownQueuedJobs.length} of {workers.queued_jobs.length}"
                    bind:page={() => queuedPage, (value) => (selectedQueuedPage = value)} totalPages={lastQueuedPage}
                    storageKey="coolify.page-size.queued-jobs" onpagesize={(size) => { queuedPerPage = size; selectedQueuedPage = 1; }} />
            {/if}
        </SettingsSection>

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
                                <button type="button" onclick={() => show(job.uuid)} aria-label="Show details of {name}"
                                    class="col-span-3 grid cursor-pointer grid-cols-subgrid items-center rounded-sm text-left outline-0 focus-visible:ring-1 focus-visible:ring-accent">
                                    <span class={strong} title={job.class}>{name}</span>
                                    <span class="min-w-0 truncate" title={job.error}>{job.error}</span>
                                    <span class="tabular-nums">{formatTime(job.failed_at)} UTC</span>
                                </button>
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
