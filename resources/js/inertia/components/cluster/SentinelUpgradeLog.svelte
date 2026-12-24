<script lang="ts" module>
    import type { StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

    export type SentinelUpgradeLogEntry = {
        id: string;
        server: string;
        error: string | null;
        previousVersion: string;
        version: string | null;
        status: string;
        statusType: StatusBadgeType;
        startedAt: string;
        startedAgo: string;
        requestedBy: string;
    };
</script>

<script lang="ts">
    // The "Sentinel upgrades" table of livewire/node-cluster/sections/nodes.blade.php.
    import StatusBadge from '@/components/ui/StatusBadge.svelte';

    let { entries }: { entries: SentinelUpgradeLogEntry[] } = $props();
</script>

<div data-testid="cluster-sentinel-upgrade-log" class="overflow-x-auto border-t border-neutral-200 dark:border-white/[0.08]">
    <div class="px-4 pt-3 pb-2 text-[12px] font-medium text-black dark:text-fg">Sentinel upgrades</div>
    <div class="grid min-w-[720px] grid-cols-[minmax(0,1fr)_10rem_11rem_9rem] items-center gap-3 border-y border-neutral-200 bg-neutral-50 px-4 py-2 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
        <div>Server</div>
        <div>Version</div>
        <div>Status</div>
        <div>Started</div>
    </div>
    {#each entries as entry (entry.id)}
        <div class="grid min-w-[720px] grid-cols-[minmax(0,1fr)_10rem_11rem_9rem] items-center gap-3 border-b border-neutral-200 px-4 py-2.5 text-[12px] last:border-b-0 dark:border-white/[0.06]">
            <div class="min-w-0">
                <div class="truncate font-medium text-black dark:text-fg">{entry.server}</div>
                {#if entry.error}
                    <p class="mt-0.5 text-red-600 dark:text-red-400">{entry.error}</p>
                {/if}
            </div>
            <div class="font-mono text-[11px] text-neutral-500 dark:text-fg-faint">{entry.previousVersion} &rarr; {entry.version}</div>
            <div><StatusBadge status={entry.status} type={entry.statusType} /></div>
            <div class="text-neutral-500 dark:text-fg-faint" title={entry.startedAt}>
                {entry.startedAgo}
                <div class="text-[11px]">{entry.requestedBy}</div>
            </div>
        </div>
    {/each}
</div>
