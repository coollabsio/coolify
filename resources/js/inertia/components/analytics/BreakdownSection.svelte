<script lang="ts">
    // livewire/traffic/_breakdown-section.blade.php: one breakdown dimension as a sortable, paginated card. Referrers
    // get a favicon and an external link; container tooling user agents hide behind a toggle; "Other" stays last.
    import Empty from '@/components/ui/Empty.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import Pager from './Pager.svelte';
    import SortHeader from './SortHeader.svelte';
    import { createTrafficTable, type TrafficRow, type TrafficTable } from './trafficTable.svelte';
    import type { Breakdown } from './types';

    let { breakdown }: { breakdown: Breakdown } = $props();

    const table = createTrafficTable(() => breakdown.rows);
    const anyTable = table as unknown as TrafficTable<TrafficRow>;
</script>

<SettingsSection id="analytics-{breakdown.dimension}-section" title={breakdown.label} helper={breakdown.helper} flush>
    {#if breakdown.rows.length === 0}
        <Empty size="sm" title="No data" description="No {breakdown.label.toLowerCase()} data for the selected range." iconName="network" />
    {:else}
        <div>
            <div class="flex items-center gap-3 px-4 py-2 text-[11px] font-medium text-neutral-500 dark:text-fg-dim">
                <SortHeader table={anyTable} column="name" label="Name" text class="min-w-0 flex-1" />
                <span class="hidden w-16 shrink-0 sm:inline" aria-hidden="true"></span>
                <SortHeader table={anyTable} column="requests" label="Requests" class="w-16 shrink-0" />
                <SortHeader table={anyTable} column="bytesOut" label="Bandwidth" class="hidden w-16 shrink-0 sm:inline-flex" title="Total response data sent" />
            </div>
            <div class="flex flex-col">
                {#each table.shown as row (row.key)}
                    <div class="flex min-h-11 items-center gap-3 border-t border-neutral-200 px-4 py-2 transition-colors hover:bg-neutral-50 dark:border-white/[0.07] dark:hover:bg-white/[0.03]">
                        {#if breakdown.dimension === 'referer' && row.host}
                            <img src={row.favicon} alt="" loading="lazy" width="16" height="16" class="size-4 shrink-0 rounded-sm"
                                onerror={(event) => ((event.currentTarget as HTMLImageElement).style.visibility = 'hidden')}>
                            <a href="https://{row.host}" target="_blank" rel="noopener noreferrer nofollow"
                                class="min-w-0 flex-1 truncate text-[12px] text-black hover:underline dark:text-fg">{row.display}</a>
                        {:else}
                            <span class="min-w-0 flex-1 truncate text-[12px] text-black dark:text-fg" title={row.display}>{row.display}</span>
                        {/if}
                        <div class="hidden h-1 w-16 shrink-0 overflow-hidden rounded-full bg-neutral-100 sm:block dark:bg-white/[0.06]">
                            <div class="h-full rounded-full bg-[var(--chart-status-3xx)]" style="width: {row.width}%;"></div>
                        </div>
                        <span class="w-16 shrink-0 text-right text-[12px] font-medium tabular-nums text-black dark:text-fg" title={row.requestsTitle}>{row.requestsText}</span>
                        <span class="hidden w-16 shrink-0 text-right text-[11px] tabular-nums text-neutral-400 sm:inline dark:text-fg-faint">{row.bytesText}</span>
                    </div>
                {/each}
            </div>
            {#if table.hiddenCount > 0}
                <div class="flex items-center border-t border-neutral-200 px-4 py-2 dark:border-white/[0.07]">
                    <button type="button" onclick={() => table.toggleHidden()}
                        class="text-[11px] font-medium text-neutral-500 transition-colors hover:text-black dark:text-fg-faint dark:hover:text-fg">
                        {table.showHidden ? 'Hide container tooling' : `Show ${table.hiddenCount} container tooling ${table.hiddenCount === 1 ? 'agent' : 'agents'} (Docker, BuildKit, …)`}
                    </button>
                </div>
            {/if}
            <Pager table={anyTable} />
        </div>
    {/if}
</SettingsSection>
