<script lang="ts">
    // livewire/traffic/_hosts-list.blade.php: the sortable, paginated "Top hosts" list; each host links to its origin.
    import Empty from '@/components/ui/Empty.svelte';
    import Pager from './Pager.svelte';
    import SortHeader from './SortHeader.svelte';
    import { createTrafficTable, type TrafficRow, type TrafficTable } from './trafficTable.svelte';
    import type { HostRow } from './types';

    let { hosts }: { hosts: HostRow[] } = $props();

    const table = createTrafficTable(() => hosts);
    const anyTable = table as unknown as TrafficTable<TrafficRow>;
</script>

{#if hosts.length === 0}
    <Empty size="sm" title="No host data" description="No hostnames were recorded for the selected range." iconName="unordered-list" />
{:else}
    <div>
        <div class="flex items-center gap-3 px-4 py-2 text-[11px] font-medium text-neutral-500 dark:text-fg-dim">
            <SortHeader table={anyTable} column="name" label="Host" text class="min-w-0 flex-1" />
            <span class="hidden w-16 shrink-0 sm:inline" aria-hidden="true"></span>
            <SortHeader table={anyTable} column="requests" label="Requests" class="w-16 shrink-0" />
            <SortHeader table={anyTable} column="bytesOut" label="Bandwidth" class="hidden w-16 shrink-0 sm:inline-flex" title="Total response data sent" />
        </div>
        <div class="flex flex-col">
            {#each table.shown as row (row.key)}
                <div class="flex min-h-11 items-center gap-3 border-t border-neutral-200 px-4 py-2 transition-colors hover:bg-neutral-50 dark:border-white/[0.07] dark:hover:bg-white/[0.03]">
                    {#if row.host !== ''}
                        <a href="https://{row.host}" target="_blank" rel="noopener noreferrer nofollow"
                            class="min-w-0 flex-1 truncate font-mono text-[12px] text-black hover:underline dark:text-fg">{row.host}</a>
                    {:else}
                        <span class="min-w-0 flex-1 truncate text-[12px] text-neutral-500 dark:text-fg-dim">Unknown host</span>
                    {/if}
                    <div class="hidden h-1 w-16 shrink-0 overflow-hidden rounded-full bg-neutral-100 sm:block dark:bg-white/[0.06]"
                        title="Request volume relative to the busiest row in this list">
                        <div class="h-full rounded-full bg-[var(--chart-status-3xx)]" style="width: {row.width}%;"></div>
                    </div>
                    <span class="w-16 shrink-0 text-right text-[12px] font-medium tabular-nums text-black dark:text-fg" title={row.requestsTitle}>{row.requestsText}</span>
                    <span class="hidden w-16 shrink-0 text-right text-[11px] tabular-nums text-neutral-400 sm:inline dark:text-fg-faint">{row.bytesText}</span>
                </div>
            {/each}
        </div>
        <Pager table={anyTable} />
    </div>
{/if}
