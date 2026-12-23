<script lang="ts">
    // livewire/traffic/_paths-list.blade.php: the sortable, paginated "Top paths" list. "Other paths" stays last.
    import Empty from '@/components/ui/Empty.svelte';
    import Pager from './Pager.svelte';
    import SortHeader from './SortHeader.svelte';
    import { createTrafficTable, type TrafficRow, type TrafficTable } from './trafficTable.svelte';
    import type { PathRow } from './types';

    let { paths }: { paths: PathRow[] } = $props();

    const table = createTrafficTable(() => paths);
    const anyTable = table as unknown as TrafficTable<TrafficRow>;
    const muted = 'text-neutral-300 dark:text-fg-faint';
</script>

{#if paths.length === 0}
    <Empty size="sm" title="No path data" description="No requests were recorded for the selected range." iconName="unordered-list" />
{:else}
    <div>
        <div class="flex items-center gap-3 px-4 py-2 text-[11px] font-medium text-neutral-500 dark:text-fg-dim">
            <SortHeader table={anyTable} column="name" label="Path" text class="min-w-0 flex-1" />
            <span class="hidden w-16 shrink-0 sm:inline" aria-hidden="true"></span>
            <SortHeader table={anyTable} column="requests" label="Requests" class="w-16 shrink-0" />
            <SortHeader table={anyTable} column="s4xx" label="4xx" class="hidden w-12 shrink-0 sm:inline-flex" title="HTTP 4xx client-error responses" />
            <SortHeader table={anyTable} column="s5xx" label="5xx" class="w-12 shrink-0" title="HTTP 5xx server-error responses" />
            <SortHeader table={anyTable} column="errorRate" label="Error %" class="hidden w-14 shrink-0 lg:inline-flex" title="Percentage of requests with a 4xx or 5xx response" />
            <SortHeader table={anyTable} column="bytesOut" label="Bandwidth" class="hidden w-16 shrink-0 sm:inline-flex" title="Total response data sent" />
            <SortHeader table={anyTable} column="p95" label="p95" class="hidden w-16 shrink-0 md:inline-flex" title="95% of requests completed within this response time" />
        </div>
        <div class="flex flex-col">
            {#each table.shown as row (row.key)}
                <div class="flex min-h-11 items-center gap-3 border-t border-neutral-200 px-4 py-2 transition-colors hover:bg-neutral-50 dark:border-white/[0.07] dark:hover:bg-white/[0.03]">
                    {#if row.isOther}
                        <span class="min-w-0 flex-1 truncate text-[12px] text-neutral-500 dark:text-fg-dim" title="All paths outside the top paths that Sentinel tracks">Other paths</span>
                    {:else}
                        <span class="flex min-w-0 flex-1 items-baseline gap-1.5">
                            {#if row.href}
                                <a href={row.href} target="_blank" rel="noopener noreferrer nofollow" class="truncate font-mono text-[12px] text-black hover:underline dark:text-fg">{row.path}</a>
                            {:else}
                                <span class="truncate font-mono text-[12px] text-black dark:text-fg">{row.path}</span>
                            {/if}
                            {#if row.domain}
                                <span class="max-w-48 shrink-0 truncate text-[11px] text-neutral-400 dark:text-fg-faint" title={row.domain}>{row.domain}</span>
                            {/if}
                        </span>
                    {/if}
                    <div class="hidden h-1 w-16 shrink-0 overflow-hidden rounded-full bg-neutral-100 sm:block dark:bg-white/[0.06]" title="Request volume relative to the busiest row in this list">
                        <div class="h-full rounded-full bg-[var(--chart-status-3xx)]" style="width: {row.width}%;"></div>
                    </div>
                    <span class="w-16 shrink-0 text-right text-[12px] font-medium tabular-nums text-black dark:text-fg" title={row.requestsTitle}>{row.requestsText}</span>
                    <span class={['hidden w-12 shrink-0 text-right text-[12px] tabular-nums sm:inline', row.s4xx > 0 ? 'font-medium text-pink-600 dark:text-pink-400' : muted]} title={row.s4xxTitle}>{row.s4xxText}</span>
                    <span class={['w-12 shrink-0 text-right text-[12px] tabular-nums', row.s5xx > 0 ? 'font-medium text-purple-600 dark:text-purple-400' : muted]} title={row.s5xxTitle}>{row.s5xxText}</span>
                    <span class={['hidden w-14 shrink-0 text-right text-[11px] tabular-nums lg:inline', row.errorRate > 0 ? 'text-neutral-500 dark:text-fg-dim' : muted]} title="Combined 4xx and 5xx response rate">{row.errorRateText}</span>
                    <span class="hidden w-16 shrink-0 text-right text-[11px] tabular-nums text-neutral-400 sm:inline dark:text-fg-faint">{row.bytesText}</span>
                    <span class="hidden w-16 shrink-0 text-right text-[11px] tabular-nums text-neutral-400 md:inline dark:text-fg-faint" title={row.p95Title}>{row.p95Text}</span>
                </div>
            {/each}
        </div>
        <Pager table={anyTable} />
    </div>
{/if}
