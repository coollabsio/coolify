<script lang="ts">
    // livewire/project/shared/scheduled-task/executions.blade.php: the last 20 executions of a task (refreshed every
    // 5 seconds, every second while the selected execution runs) and the output of the selected one.
    import { page } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import { livePoll } from '@/lib/livePoll';
    import { listenTeamEvent } from '@/components/server/api';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { taskStatus, taskUrl, type Execution, type ScheduledTasksProps, type SelectedExecution, type Task } from './types';

    let { sectionProps, task }: { sectionProps: ScheduledTasksProps; task: Task } = $props();

    let executions = $state<Execution[]>([]);
    let selected = $state<SelectedExecution | null>(null);
    let selectedKey = $state<number | null>(null);
    let currentPage = $state(1);
    let canReadOutput = $state(false);
    let loaded = $state(false);

    const perPage = $derived(sectionProps.logLinesPerPage);
    const logLines = $derived(selected ? (canReadOutput && selected.hasOutput ? selected.lines.slice(0, currentPage * perPage) : selected.lines) : []);
    const hasMoreLogs = $derived(!!selected && canReadOutput && selected.hasOutput && selected.lines.length > currentPage * perPage);

    async function refresh(): Promise<void> {
        try {
            const response = await fetch(taskUrl(sectionProps, task.uuid, 'executions'), {
                method: 'POST',
                credentials: 'same-origin',
                headers: {
                    Accept: 'application/json',
                    'Content-Type': 'application/json',
                    'X-Requested-With': 'XMLHttpRequest',
                    'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '',
                },
                body: JSON.stringify({ selected: selectedKey }),
            });
            if (!response.ok) {
                return;
            }
            const body = (await response.json()) as { canReadOutput: boolean; executions: Execution[]; selected: SelectedExecution | null };
            canReadOutput = body.canReadOutput;
            executions = body.executions;
            if (selectedKey !== null) {
                selected = body.selected;
            }
        } finally {
            loaded = true;
        }
    }

    // wire:poll.5000ms="refreshExecutions" and Executions::getListeners() (ScheduledTaskDone refreshes the
    // executions), and the 1-second polling() while the selected execution runs.
    const teamId = $derived((page.props.auth as { team?: { id: number } | null } | undefined)?.team?.id);
    $effect(() => {
        const id = teamId;
        return untrack(() => {
            refresh();
            return livePoll({
                refresh,
                interval: 5000,
                listen: (onEvent) => [listenTeamEvent(id, 'ScheduledTaskDone', onEvent)],
            });
        });
    });
    $effect(() => {
        if (selected?.status !== 'running') {
            return;
        }
        const interval = setInterval(refresh, 1000);
        return () => clearInterval(interval);
    });

    function select(id: number): void {
        currentPage = 1;
        if (selectedKey === id) {
            selectedKey = null;
            selected = null;
            return;
        }
        selectedKey = id;
        selected = null;
        refresh();
    }

    function loadAll(): void {
        if (selected) {
            currentPage = Math.ceil(selected.lines.length / perPage);
        }
    }
</script>

{#if loaded}
    {#each executions as execution (execution.id)}
        {@const status = taskStatus(execution.status, execution.status ? execution.status.charAt(0).toUpperCase() + execution.status.slice(1) : '')}
        <div class="border-b border-neutral-200 last:border-b-0 dark:border-white/[0.07]">
            <button type="button" onclick={() => select(execution.id)}
                class="flex w-full items-center gap-3 px-4 py-3.5 text-left transition-colors hover:bg-neutral-50 dark:hover:bg-white/[0.025]">
                <div class="flex size-8 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 ring-1 ring-neutral-200 dark:bg-white/[0.05] dark:text-fg-dim dark:ring-white/[0.07]">
                    {#if execution.status === 'running'}
                        <Loading class="size-4" />
                    {:else}
                        <Reicon name="browser-terminal" />
                    {/if}
                </div>
                <div class="min-w-0 flex-1">
                    <p class="text-[13px] font-medium text-black dark:text-fg">
                        {execution.createdAt}
                    </p>
                    <p class="mt-0.5 text-xs text-neutral-500 dark:text-fg-dim">
                        {#if execution.status === 'running'}
                            In progress
                        {:else}
                            {execution.duration}
                            · finished {execution.finishedAgo}
                        {/if}
                    </p>
                </div>
                <StatusBadge status={status.label} type={status.type} />
            </button>

            {#if execution.id === selectedKey && selected}
                <div class="border-t border-neutral-200 bg-neutral-50 p-4 dark:border-white/[0.07] dark:bg-black/10">
                    {#if logLines.length > 0}
                        <pre
                            class="max-h-[600px] overflow-y-auto whitespace-pre-wrap rounded-lg bg-neutral-950 p-4 font-mono text-xs leading-5 text-neutral-200 ring-1 ring-black/20 scrollbar">{logLines.map((line) => `${line}\n`).join('')}</pre>
                        <div class="mt-3 flex flex-wrap gap-2">
                            {#if hasMoreLogs}
                                <Button onclick={() => currentPage++}>
                                    Load more
                                </Button>
                                <Button onclick={loadAll}>
                                    Load all
                                </Button>
                            {/if}
                            {#if execution.hasOutput && canReadOutput}
                                <a class="button" download href={`${taskUrl(sectionProps, task.uuid, 'executions')}/${execution.id}/download`}>
                                    Download logs
                                </a>
                            {/if}
                        </div>
                    {:else}
                        <p class="text-[13px] text-neutral-500 dark:text-fg-dim">
                            {execution.status === 'running' ? 'Waiting for output…' : 'No output was recorded for this execution.'}
                        </p>
                    {/if}
                </div>
            {/if}
        </div>
    {:else}
        <Empty size="sm" title="No executions yet"
            description="Run this task now or wait for its next scheduled execution."
            iconName="browser-terminal" />
    {/each}
{/if}
