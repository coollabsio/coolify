<script lang="ts">
    // The dialog of one backup execution (execution-history.blade.php, service/backup-executions.blade.php).
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';

    let { execution, label, name, started, open = $bindable(), onclose }: {
        execution: {
            status: string;
            statusLabel: string;
            startedAgo: string;
            runningFor: string | null;
            finishedAt: string;
            duration: string | null;
            size: string;
            filename: string | null;
            message: string | null;
        };
        /** The first field: what the execution belongs to. */
        label: string;
        name: string;
        started: string;
        open: boolean;
        onclose: () => void;
    } = $props();
</script>

{#snippet detail(label: string, value: string, title?: string)}
    <div><p class="text-xs text-neutral-500 dark:text-fg-dim">{label}</p><p class="mt-1 text-sm font-medium" {title}>{value}</p></div>
{/snippet}

<ModalInput title="Backup execution" bind:open isLarge {onclose}>
    {#snippet content()}<span></span>{/snippet}
    <div class="flex flex-col gap-5">
        <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-5">
            {@render detail(label, name)}
            {@render detail('Status', execution.statusLabel)}
            {@render detail('Started', started, execution.startedAgo)}
            <div>
                <p class="text-xs text-neutral-500 dark:text-fg-dim">{execution.status === 'running' ? 'Running for' : 'Ended'}</p>
                <p class="mt-1 text-sm font-medium">
                    {#if execution.status === 'running'}{execution.runningFor}{:else}{execution.finishedAt}<span class="block text-xs font-normal text-neutral-500 dark:text-fg-dim">Took {execution.duration}</span>{/if}
                </p>
            </div>
            {@render detail('Size', execution.size)}
        </div>
        {#if execution.filename}
            <div>
                <p class="text-xs text-neutral-500 dark:text-fg-dim">Backup path</p>
                <div class="mt-1 flex items-center gap-2 rounded-md bg-neutral-100 p-3 dark:bg-black/20">
                    <code class="min-w-0 flex-1 overflow-x-auto text-xs">{execution.filename}</code>
                    <CopyButton value={execution.filename} label="Copy backup path" />
                </div>
            </div>
        {/if}
        {#if execution.message}
            <div><p class="text-xs text-neutral-500 dark:text-fg-dim">Output</p><pre class="mt-1 max-h-80 overflow-auto rounded-md bg-neutral-100 p-3 font-mono text-xs whitespace-pre-wrap dark:bg-black/20">{execution.message}</pre></div>
        {/if}
    </div>
</ModalInput>
