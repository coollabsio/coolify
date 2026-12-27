<script lang="ts" module>
    /** ServerDockerCleanupController::executionRows(). */
    export type DockerCleanupExecutionRow = {
        id: number;
        uuid: string;
        status: string;
        statusLabel: string;
        startedAt: string;
        summary: string;
        hasMessage: boolean;
    };
</script>

<script lang="ts">
    // livewire/server/docker-cleanup-executions.blade.php (Livewire\Server\DockerCleanupExecutions): the list reloads
    // every 5 seconds and on DockerCleanupDone; an opened execution that runs reloads every second.
    import { keepSvelteUi } from '@/lib/shell.svelte';
    import { page } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { livePoll } from '@/lib/livePoll';
    import { onPropReload } from '@/lib/propReload';
    import { listenTeamEvent, requestJson } from '../api';

    type SelectedExecution = { id: number; status: string; message: string; cleanupLog: { command: string; output: string }[] };

    let { executions: initialExecutions, urls }: {
        executions: DockerCleanupExecutionRow[];
        urls: { executions: string; download: string };
    } = $props();

    /** Livewire DockerCleanupExecutions::$logsPerPage. */
    const LOGS_PER_PAGE = 100;

    let executions = $state<DockerCleanupExecutionRow[]>(untrack(() => initialExecutions));
    let selectedKey = $state<number | null>(null);
    let selected = $state<SelectedExecution | null>(null);
    let loadingKey = $state<number | null>(null);
    let currentPage = $state(1);

    onPropReload('executions', () => (executions = initialExecutions));

    const teamId = $derived((page.props.auth as { team?: { id: number } | null } | undefined)?.team?.id);
    const pollingActive = $derived(selected !== null && selected.status === 'running');
    const lines = $derived(selected === null ? [] : selected.message === '' ? ['Waiting for execution output...'] : selected.message.split('\n'));
    const shownLines = $derived(lines.slice(0, currentPage * LOGS_PER_PAGE));
    const hasMoreLogs = $derived(selected !== null && selected.message !== '' && lines.length > currentPage * LOGS_PER_PAGE);

    async function refresh(key: number | null = selectedKey): Promise<void> {
        const body = await requestJson<{ executions: DockerCleanupExecutionRow[]; selected: SelectedExecution | null }>(urls.executions, {
            method: 'POST',
            data: key === null ? {} : { selected: key },
        });
        if (!body) {
            return;
        }
        executions = body.executions;
        if (key !== null && key === selectedKey) {
            selected = body.selected;
        }
    }

    async function selectExecution(key: number): Promise<void> {
        if (key === selectedKey) {
            selectedKey = null;
            selected = null;
            currentPage = 1;
            return;
        }
        loadingKey = key;
        const body = await requestJson<{ executions: DockerCleanupExecutionRow[]; selected: SelectedExecution | null }>(urls.executions, {
            method: 'POST',
            data: { selected: key },
        });
        loadingKey = null;
        if (!body) {
            return;
        }
        executions = body.executions;
        selectedKey = key;
        selected = body.selected;
        currentPage = 1;
    }

    // wire:poll.5000ms="refreshExecutions" and DockerCleanupDone (refreshExecutions).
    $effect(() => {
        const id = teamId;
        return untrack(() => livePoll({
            refresh: () => refresh(),
            interval: 5000,
            listen: (onEvent) => [listenTeamEvent(id, 'DockerCleanupDone', onEvent)],
        }));
    });

    // isPollingActive: the opened execution runs.
    $effect(() => {
        if (!pollingActive) {
            return;
        }
        const timer = setInterval(() => refresh(), 1000);
        return () => clearInterval(timer);
    });
</script>

<div>
    {#each executions as execution (execution.id)}
        <div class="border-b border-neutral-200 last:border-b-0 dark:border-white/[0.08]">
            <button type="button" onclick={() => selectExecution(execution.id)} disabled={loadingKey === execution.id}
                class="flex w-full items-center gap-4 px-4 py-3 text-left transition-colors hover:bg-neutral-50 dark:hover:bg-white/[0.03]">
                <StatusBadge status={execution.statusLabel}
                    type={execution.status === 'success' ? 'success' : execution.status === 'running' ? 'warning' : execution.status === 'failed' ? 'error' : 'neutral'} />
                <div class="min-w-0 flex-1">
                    <p class="text-sm font-medium text-neutral-950 dark:text-fg">
                        {execution.startedAt}
                    </p>
                    <p class="mt-0.5 text-xs text-neutral-500 dark:text-fg-dim">
                        {execution.summary}
                    </p>
                </div>
                {#if loadingKey === execution.id}
                    <Loading class="size-4 shrink-0" />
                {:else}
                    <!-- x-chevron-down does not merge attributes: its own w-4 h-4 class only. -->
                    <svg xmlns="http://www.w3.org/2000/svg" class="w-4 h-4" viewBox="0 0 24 24" stroke-width="1.5" stroke="currentColor"
                        fill="none" stroke-linecap="round" stroke-linejoin="round">
                        <path stroke="none" d="M0 0h24v24H0z" fill="none" />
                        <path d="M6 9l6 6l6 -6" />
                    </svg>
                {/if}
            </button>

            {#if execution.id === selectedKey}
                <div class="border-t border-neutral-200 bg-neutral-50/60 p-4 dark:border-white/[0.08] dark:bg-black/20">
                    <div class="mb-3 flex items-center justify-between gap-3">
                        <p class="text-xs font-medium uppercase tracking-wide text-neutral-500 dark:text-fg-dim">
                            Execution output
                        </p>
                        {#if execution.hasMessage}
                            <Button onclick={() => (window.location.href = keepSvelteUi(`${urls.download}/${execution.uuid}`))}>
                                Download logs
                            </Button>
                        {/if}
                    </div>

                    {#if shownLines.length > 0}
                        <pre class="max-h-80 overflow-auto rounded-lg bg-white text-neutral-700 p-4 font-mono text-xs leading-5 ring-1 ring-neutral-200 dark:bg-neutral-950 dark:text-neutral-300 dark:ring-white/[0.08]">{shownLines.map((line) => `${line}\n`).join('')}</pre>
                        {#if hasMoreLogs}
                            <div class="mt-3">
                                <Button onclick={() => currentPage++}>Load more</Button>
                            </div>
                        {/if}
                    {:else}
                        <p class="text-sm text-neutral-500 dark:text-fg-dim">
                            {execution.status === 'running' ? 'Waiting for cleanup output…' : 'No output was recorded for this execution.'}
                        </p>
                    {/if}

                    {#if selected && selected.cleanupLog.length > 0}
                        <div class="mt-4 space-y-3">
                            {#each selected.cleanupLog as result, index (index)}
                                <div class="overflow-hidden rounded-lg ring-1 ring-neutral-200 dark:ring-white/[0.08]">
                                    <div
                                        class="border-b border-neutral-200 bg-neutral-100 px-3 py-2 dark:border-white/[0.08] dark:bg-white/[0.04]">
                                        <code class="break-all text-xs text-neutral-700 dark:text-neutral-300">{result.command}</code>
                                    </div>
                                    <pre class="overflow-auto p-3 font-mono text-xs leading-5 text-neutral-600 dark:text-neutral-300">{result.output}</pre>
                                </div>
                            {/each}
                        </div>
                    {/if}
                </div>
            {/if}
        </div>
    {:else}
        <Empty size="sm" title="No cleanup executions"
            description="Run a manual cleanup or wait for the next scheduled execution." iconName="storages" />
    {/each}
</div>
