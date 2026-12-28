<script lang="ts" module>
    /** live.Workers in backend/internal/live/status.go. All times are Unix seconds. */
    type WorkerNode = {
        id: string;
        host: string;
        version: string;
        state: string;
        scheduler: boolean;
        started_at: number;
        seen_at: number;
        pools: { name: string; queues: string[] | null; slots: number; default_slots?: number; busy: number }[];
        jobs: { id: string; class: string; queue: string; attempt: number; started_at: number }[];
    };

    type Workers = {
        nodes: WorkerNode[];
        queues: { name: string; waiting: number; delayed: number; running: number }[];
        queued_jobs: { id: string; class: string; queue: string; queued_at: number | null }[];
        delayed_jobs: { id: string; class: string; queue: string; queued_at: number | null; available_at: number }[];
        schedule: { name: string; cron: string; timezone: string; next_run_at: number | null }[];
    };

    /** horizon.FailedJobs() in backend/internal/horizon/failed.go. */
    type FailedJob = { uuid: string; class: string; error: string; failed_at: number };

    /** horizon.FindFailed(). */
    type FailedJobDetails = FailedJob & { queue: string | null; tags: string[]; exception: string };

    /** The two largest units of a time, for example "1h 5m". */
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

    const TABS = ['running', 'queued', 'delayed', 'failed', 'schedule', 'queues'] as const;
    type Tab = (typeof TABS)[number];

    /** gmdate('Y-m-d H:i:s') */
    const formatTime = (seconds: number): string => new Date(seconds * 1000).toISOString().slice(0, 19).replace('T', ' ');
</script>

<script lang="ts">
    // Only Go has this page: the worker nodes, and one tab for each list of jobs, the schedule and the Go queues.
    import { router } from '@inertiajs/svelte';
    import { requestJson } from '@/components/server/api';
    import SettingsLayout from '@/components/settings/SettingsLayout.svelte';
    import Button from '@/components/ui/Button.svelte';
    import ClientPagination from '@/components/ui/ClientPagination.svelte';
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ExperimentalBadge from '@/components/ui/ExperimentalBadge.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import { submitConfirmation } from '@/lib/confirmation';

    // An installation without PHP has no Horizon.
    let { workers, failedJobs }: { workers: Workers; failedJobs: FailedJob[] } = $props();

    const nodeGrid = 'grid-cols-[minmax(9rem,1fr)_5rem_6rem_5rem_10rem_6rem_5rem_5.5rem]';
    const jobGrid = 'grid-cols-[minmax(12rem,1fr)_8rem_5rem_7rem_minmax(12rem,1fr)]';
    const queuedGrid = 'grid-cols-[minmax(12rem,1fr)_8rem_12rem_10rem]';
    const scheduleGrid = 'grid-cols-[minmax(16rem,1fr)_8rem_10rem_12rem_10rem]';
    const queueGrid = 'grid-cols-[minmax(10rem,1fr)_6rem_6rem_6rem]';
    const failedGrid = 'grid-cols-[minmax(12rem,16rem)_minmax(16rem,1fr)_12rem_8rem]';
    const row = 'data-table-row border-b border-neutral-200 text-[13px] text-neutral-700 last:border-b-0 dark:border-white/[0.07] dark:text-fg-dim';
    const strong = 'min-w-0 truncate font-medium text-neutral-950 dark:text-fg';
    const states: Record<string, [string, StatusBadgeType]> = { running: ['Running', 'success'], paused: ['Paused', 'warning'], stopping: ['Stopping', 'warning'] };

    const sum = (pools: WorkerNode['pools'], key: 'busy' | 'slots'): number => pools.reduce((total, pool) => total + pool[key], 0);
    const jobs = $derived(workers.nodes.flatMap((node) => node.jobs.map((job) => ({ ...job, node }))));
    // The time of the last load, so "Last report" changes with the data.
    const loadedAt = $derived((void workers, Date.now() / 1000));

    /** The pages of a list. The list can get shorter while the page is open. */
    function paged<T>(all: () => T[]) {
        let perPage = $state(10);
        let selectedPage = $state(1);
        const totalPages = $derived(Math.max(1, Math.ceil(all().length / perPage)));
        const page = $derived(Math.min(selectedPage, totalPages));
        const first = $derived((page - 1) * perPage);
        const shown = $derived(all().slice(first, first + perPage));
        return {
            get shown() { return shown; },
            get total() { return all().length; },
            get totalPages() { return totalPages; },
            get summary() { return `${first + 1}-${first + shown.length} of ${all().length}`; },
            get page() { return page; },
            set page(value: number) { selectedPage = value; },
            resize(size: number) { perPage = size; selectedPage = 1; },
        };
    }

    const queued = paged(() => workers.queued_jobs);
    const delayed = paged(() => workers.delayed_jobs);
    const schedule = paged(() => workers.schedule);
    const failed = paged(() => failedJobs);

    const waiting = (key: 'waiting' | 'delayed'): number => workers.queues.reduce((total, queue) => total + queue[key], 0);
    // The queued and the delayed list have at most 50 jobs of each queue, so their counts come from the sizes of the queues.
    const lists: Record<Tab, { label: string; title: string; helper?: string; flush: boolean; count?: number }> = $derived({
        running: { label: 'Running', title: 'Running jobs', flush: jobs.length > 0, count: jobs.length },
        queued: {
            label: 'Queued', title: 'Queued jobs', flush: queued.total > 0, count: waiting('waiting'),
            helper: 'The next 50 jobs of each queue that wait for a worker. A new job is in the inbox until a worker moves it to its queue.',
        },
        delayed: {
            label: 'Delayed', title: 'Delayed jobs', flush: delayed.total > 0, count: waiting('delayed'),
            helper: 'The next 50 jobs of each queue that no worker can start yet, for example scheduled jobs with a delay and retries. The one that starts first is at the top.',
        },
        failed: {
            label: 'Failed', title: 'Failed jobs', flush: failed.total > 0, count: failed.total,
            helper: 'The newest 100 jobs that failed. Coolify deletes a failed job after one day.',
        },
        schedule: {
            label: 'Schedule', title: 'Schedule', flush: schedule.total > 0,
            helper: 'The recurring events that Coolify starts itself. Your backups and scheduled tasks start through scheduled:dispatch.',
        },
        queues: {
            label: 'Queues', title: 'Queues', flush: true,
            helper: 'The jobs that wait for a worker.',
        },
    });

    let tab = $state<Tab>(TABS.find((key) => key === new URLSearchParams(window.location.search).get('tab')) ?? 'running');

    function open(key: Tab): void {
        tab = key;
        const url = new URL(window.location.href);
        if (key === 'running') {
            url.searchParams.delete('tab');
        } else {
            url.searchParams.set('tab', key);
        }
        router.replace({ url: url.pathname + url.search, preserveScroll: true, preserveState: true });
    }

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
    const workerUrl = (host: string, action: 'pause' | 'continue' | 'slots'): string => `/settings/workers/${encodeURIComponent(host)}/${action}`;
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

    // GoWorkers::MAX_SLOTS
    const MAX_SLOTS = 500;
    let resized = $state<{ host: string; pool: string; default: number } | null>(null);
    let slotsOpen = $state(false);
    let slots = $state<string | number | null>('');
    let savingSlots = $state(false);

    function editSlots(host: string, pool: WorkerNode['pools'][number]): void {
        resized = { host, pool: pool.name, default: pool.default_slots || pool.slots };
        slots = pool.slots;
        slotsOpen = true;
    }

    /** An empty field gives the number of the environment again. */
    async function saveSlots(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (!resized) {
            return;
        }
        savingSlots = true;
        try {
            const data = { pool: resized.pool, slots: slots === '' || slots === null ? null : Number(slots) };
            await submitConfirmation(workerUrl(resized.host, 'slots'), { password: '', selectedActions: [] }, { data, only: ['workers'] });
            slotsOpen = false;
        } catch {
            // submitConfirmation() shows the reason.
        } finally {
            savingSlots = false;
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

<Modal title="Change slots" bind:open={slotsOpen}>
    {#if resized}
        <form onsubmit={saveSlots} class="application-settings-form flex flex-col gap-4">
            <p class="text-sm">The pool <strong>{resized.pool}</strong> runs at most this many jobs at the same time. The worker uses the new number in a few seconds and keeps it after a restart. A lower number stops no running job. More slots use more memory and CPU.</p>
            <Input id="slots" type="number" min="1" max={MAX_SLOTS} bind:value={slots} label="Slots" placeholder={String(resized.default)}
                helper="Leave it empty for the default of {resized.default}, which comes from the environment." />
            <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                <Button type="submit" isHighlighted loading={savingSlots}>Save</Button>
            </div>
        </form>
    {/if}
</Modal>

<SettingsLayout>
    <div class="application-settings-form flex min-w-0 flex-col gap-6">
        <SettingsSection title="Workers" flush={workers.nodes.length > 0}
            helper="Each worker process of this Coolify instance.">
            {#snippet actions()}
                <ExperimentalBadge />
            {/snippet}
            {#if workers.nodes.length === 0}
                <Empty size="sm" title="No Go worker is active" description="No job runs until a worker starts." iconName="servers" />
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
                                            <div class="flex items-center justify-between gap-1">
                                                <span class="truncate text-neutral-500 dark:text-fg-dim">{pool.name}</span>
                                                <button type="button" class="icon-button size-5" title="Change slots" aria-label="Change slots of {pool.name} on {node.host}" onclick={() => editSlots(node.host, pool)}>
                                                    <Reicon name="edit" class="size-3" />
                                                </button>
                                            </div>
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

        <SettingsSection title={lists[tab].title} helper={lists[tab].helper} flush={lists[tab].flush}>
            {#snippet actions()}
                <div role="group" aria-label="Lists" class="flex max-w-full min-w-0 items-center gap-0.5 overflow-x-auto rounded-[10px] border border-neutral-200 bg-neutral-100 p-1 dark:border-white/[0.07] dark:bg-white/[0.035]">
                    {#each TABS as key (key)}
                        {@const { label, count = 0 } = lists[key]}
                        <button type="button" onclick={() => open(key)} aria-pressed={key === tab} class={['app-tab shrink-0 cursor-pointer', key === tab && 'app-tab-active']}>
                            {label}
                            {#if count > 0}
                                <span class={['tabular-nums', key === 'failed' ? 'text-red-600 dark:text-red-400' : 'opacity-60']}>{count}</span>
                            {/if}
                        </button>
                    {/each}
                </div>
            {/snippet}
            {#if tab === 'running'}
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
            {:else if tab === 'queued'}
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
                            {#each queued.shown as job}
                                <div class="{row} {queuedGrid}">
                                    <span class={strong} title={job.class}>{job.class.split('\\').pop()}</span>
                                    <span>{job.queue}</span>
                                    <span class="tabular-nums">{job.queued_at === null ? '-' : `${formatTime(job.queued_at)} UTC`}</span>
                                    <span class="tabular-nums">
                                        {#if job.queued_at !== null}Waiting {formatDuration(loadedAt - job.queued_at)}{:else}Waiting{/if}
                                    </span>
                                </div>
                            {/each}
                        </div>
                    </div>
                    <ClientPagination total={queued.total} summary={queued.summary} bind:page={queued.page} totalPages={queued.totalPages}
                        storageKey="coolify.page-size.queued-jobs" onpagesize={queued.resize} />
                {/if}
            {:else if tab === 'delayed'}
                {#if delayed.total === 0}
                    <Empty size="sm" title="No delayed jobs" />
                {:else}
                    <div class="overflow-x-auto">
                        <div class="data-table min-w-[44rem]">
                            <div class="data-table-header {queuedGrid}">
                                <span>Job</span>
                                <span>Queue</span>
                                <span>Starts</span>
                                <span>Status</span>
                            </div>
                            <!-- No key: a job can be in two queues for a moment. -->
                            {#each delayed.shown as job}
                                <div class="{row} {queuedGrid}">
                                    <span class={strong} title={job.class}>{job.class.split('\\').pop()}</span>
                                    <span>{job.queue}</span>
                                    <span class="tabular-nums">{formatTime(job.available_at)} UTC</span>
                                    <span class="tabular-nums">Starts in {formatDuration(job.available_at - loadedAt)}</span>
                                </div>
                            {/each}
                        </div>
                    </div>
                    <ClientPagination total={delayed.total} summary={delayed.summary} bind:page={delayed.page} totalPages={delayed.totalPages}
                        storageKey="coolify.page-size.delayed-jobs" onpagesize={delayed.resize} />
                {/if}
            {:else if tab === 'failed'}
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
                            {#each failed.shown as job (job.uuid)}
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
                    <ClientPagination total={failed.total} summary={failed.summary} bind:page={failed.page} totalPages={failed.totalPages}
                        storageKey="coolify.page-size.failed-jobs" onpagesize={failed.resize} />
                {/if}
            {:else if tab === 'schedule'}
                {#if schedule.total === 0}
                    <Empty size="sm" title="No schedule" description="No worker runs the schedule now." />
                {:else}
                    <div class="overflow-x-auto">
                        <div class="data-table min-w-[52rem]">
                            <div class="data-table-header {scheduleGrid}">
                                <span>Event</span>
                                <span>Cron</span>
                                <span>Time zone</span>
                                <span>Next run</span>
                                <span>Status</span>
                            </div>
                            <!-- No key: two events can have the same name. -->
                            {#each schedule.shown as event}
                                <div class="{row} {scheduleGrid}">
                                    <span class={strong} title={event.name}>{event.name.split('\\').pop()}</span>
                                    <span class="font-mono text-xs">{event.cron}</span>
                                    <span class="min-w-0 truncate" title={event.timezone}>{event.timezone}</span>
                                    <span class="tabular-nums">{event.next_run_at === null ? '-' : `${formatTime(event.next_run_at)} UTC`}</span>
                                    <span class="tabular-nums">{event.next_run_at === null ? 'Never' : `Starts in ${formatDuration(event.next_run_at - loadedAt)}`}</span>
                                </div>
                            {/each}
                        </div>
                    </div>
                    <ClientPagination total={schedule.total} summary={schedule.summary} bind:page={schedule.page} totalPages={schedule.totalPages}
                        storageKey="coolify.page-size.schedule" onpagesize={schedule.resize} />
                {/if}
            {:else}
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
            {/if}
        </SettingsSection>
    </div>
</SettingsLayout>
