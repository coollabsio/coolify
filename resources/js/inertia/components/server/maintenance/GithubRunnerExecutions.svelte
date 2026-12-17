<script lang="ts" module>
    /** ServerGithubRunnersController::executionRows(). */
    export type GithubRunnerExecutionRow = {
        id: number;
        uuid: string;
        statusLabel: string;
        statusType: 'success' | 'neutral' | 'error' | 'warning';
        repository: string;
        job: string;
        details: string;
        url: string | null;
        active: boolean;
    };
</script>

<script lang="ts">
    // livewire/server/github-runner-executions.blade.php (Livewire\Server\GithubRunnerExecutions): wire:poll.10s.
    import { untrack } from 'svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ExternalLink from '@/components/ui/ExternalLink.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { toast, type ToastType } from '@/lib/toast';
    import { requestJson } from '../api';

    let { executions: initialExecutions, canUpdate, urls }: {
        executions: GithubRunnerExecutionRow[];
        canUpdate: boolean;
        urls: { executions: string; cancel: string };
    } = $props();

    let executions = $state<GithubRunnerExecutionRow[]>(untrack(() => initialExecutions));

    $effect.pre(() => {
        const next = initialExecutions;
        untrack(() => (executions = next));
    });

    async function refresh(): Promise<void> {
        const body = await requestJson<{ executions: GithubRunnerExecutionRow[] }>(urls.executions, { method: 'POST' });
        if (body) {
            executions = body.executions;
        }
    }

    $effect(() => {
        const timer = setInterval(refresh, 10_000);
        return () => clearInterval(timer);
    });

    async function cancel(id: number): Promise<true> {
        const body = await requestJson<{ toast: { type: ToastType; title: string; description: string } | null; executions: GithubRunnerExecutionRow[] }>(urls.cancel, {
            method: 'POST',
            data: { execution: id },
        });
        if (body) {
            if (body.toast) {
                toast(body.toast.type, body.toast.title, body.toast.description);
            }
            executions = body.executions;
        }
        return true;
    }
</script>

<div>
    {#each executions as execution (execution.uuid)}
        <div class="flex items-center gap-4 border-b border-neutral-200 px-4 py-3 last:border-b-0 dark:border-white/[0.08]">
            <StatusBadge status={execution.statusLabel} type={execution.statusType} />
            <div class="min-w-0 flex-1">
                <p class="truncate text-sm font-medium text-neutral-950 dark:text-fg">
                    {execution.repository}
                    {#if execution.job}
                        <span class="font-normal text-neutral-500 dark:text-fg-dim">
                            · {execution.job}
                        </span>
                    {/if}
                </p>
                <p class="mt-0.5 truncate text-xs text-neutral-500 dark:text-fg-dim">
                    {execution.details}
                </p>
            </div>
            <div class="flex shrink-0 items-center gap-2">
                {#if execution.url}
                    <a href={execution.url} target="_blank" rel="noopener noreferrer" class="button">
                        Open
                        <ExternalLink />
                    </a>
                {/if}
                {#if execution.active && canUpdate}
                    <ModalConfirmation title="Cancel this runner?" buttonTitle="Cancel"
                        actions={['The runner will be stopped and removed.', 'A running workflow job fails.']}
                        confirmWithText={false} confirmWithPassword={false} step2ButtonText="Cancel Runner" isErrorButton
                        onsubmit={() => cancel(execution.id)} />
                {/if}
            </div>
        </div>
    {:else}
        <Empty size="sm" title="No runners yet" description="Workflow jobs that ask for this server's labels appear here." iconName="servers" />
    {/each}
</div>
