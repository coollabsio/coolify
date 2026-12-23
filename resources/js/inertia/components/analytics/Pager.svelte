<script lang="ts">
    // livewire/traffic/_pager.blade.php: the "top 10" pager footer of a traffic list; hidden when all rows fit.
    import type { TrafficTable, TrafficRow } from './trafficTable.svelte';

    let { table }: { table: TrafficTable<TrafficRow> } = $props();
</script>

{#if table.total > table.per}
    <div class="flex items-center justify-between gap-3 border-t border-neutral-200 px-4 py-2 dark:border-white/[0.07]">
        <span class="text-[11px] text-neutral-500 dark:text-fg-faint">{table.currentPage * table.per + 1}–{Math.min((table.currentPage + 1) * table.per, table.total)} of {table.total.toLocaleString()}</span>
        <div class="flex items-center gap-1">
            <button type="button" onclick={() => table.previous()} disabled={table.currentPage === 0}
                class="flex h-6 items-center rounded-md px-2 text-[11px] font-medium text-neutral-500 transition-colors hover:text-black disabled:cursor-not-allowed disabled:opacity-30 dark:text-fg-faint dark:hover:text-fg">
                Prev
            </button>
            <button type="button" onclick={() => table.next()} disabled={(table.currentPage + 1) * table.per >= table.total}
                class="flex h-6 items-center rounded-md px-2 text-[11px] font-medium text-neutral-500 transition-colors hover:text-black disabled:cursor-not-allowed disabled:opacity-30 dark:text-fg-faint dark:hover:text-fg">
                Next
            </button>
        </div>
    </div>
{/if}
