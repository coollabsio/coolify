<script lang="ts">
    // The three numbers of the "Database backups" and "Storage backups" cards.
    let { schedules, enabled, executions }: { schedules: number; enabled: number; executions: number } = $props();
</script>

<div class="grid gap-4 sm:grid-cols-3">
    {#each [['Schedules', schedules], ['Enabled', enabled], ['Total executions', executions]] as [label, value] (label)}
        <div>
            <p class="text-xs font-medium text-neutral-500 dark:text-fg-dim">{label}</p>
            <p class="mt-1 text-xl font-semibold tabular-nums text-neutral-950 dark:text-fg">{value}</p>
        </div>
    {/each}
</div>
