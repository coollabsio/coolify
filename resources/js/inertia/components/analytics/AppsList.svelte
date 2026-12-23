<script lang="ts">
    // The "Top applications" list of livewire/analytics.blade.php: applications and services by requests, each
    // linking to its analytics page.
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Pager from './Pager.svelte';
    import SortHeader from './SortHeader.svelte';
    import { createTrafficTable, type TrafficRow, type TrafficTable } from './trafficTable.svelte';
    import type { AppRow } from './types';

    let { apps }: { apps: AppRow[] } = $props();

    const table = createTrafficTable(() => apps);
    const anyTable = table as unknown as TrafficTable<TrafficRow>;
    const rowClass = 'flex min-h-11 items-center gap-3 border-t border-neutral-200 px-4 py-2 transition-colors hover:bg-neutral-50 dark:border-white/[0.07] dark:hover:bg-white/[0.03]';
</script>

{#snippet cells(row: AppRow)}
    <span class="flex min-w-0 flex-1 items-baseline gap-1.5">
        <span class="truncate text-[12px] text-black dark:text-fg">{row.name}</span>
        {#if row.isService}
            <span class="shrink-0 text-[10px] font-medium tracking-wide text-neutral-400 uppercase dark:text-fg-faint">Service</span>
        {/if}
        {#if row.domain}
            <span class="hidden truncate text-[11px] text-neutral-400 sm:inline dark:text-fg-faint">{row.domain}</span>
        {/if}
    </span>
    <div class="hidden h-1 w-16 shrink-0 overflow-hidden rounded-full bg-neutral-100 sm:block dark:bg-white/[0.06]">
        <div class="h-full rounded-full bg-[var(--chart-status-3xx)]" style="width: {row.width}%;"></div>
    </div>
    <span class="w-16 shrink-0 text-right text-[12px] font-medium tabular-nums text-black dark:text-fg" title={row.requestsTitle}>{row.requestsText}</span>
    <span class="hidden w-16 shrink-0 text-right text-[11px] tabular-nums text-neutral-400 sm:inline dark:text-fg-faint">{row.bytesText}</span>
{/snippet}

{#if apps.length === 0}
    <Empty size="sm" title="No application data" description="No per-application requests were recorded for the selected range." iconName="unordered-list" />
{:else}
    <div>
        <div class="flex items-center gap-3 px-4 py-2 text-[11px] font-medium text-neutral-500 dark:text-fg-dim">
            <SortHeader table={anyTable} column="name" label="Application / service" text class="min-w-0 flex-1" />
            <span class="hidden w-16 shrink-0 sm:inline" aria-hidden="true"></span>
            <SortHeader table={anyTable} column="requests" label="Requests" class="w-16 shrink-0" />
            <SortHeader table={anyTable} column="bytesOut" label="Bandwidth" class="hidden w-16 shrink-0 sm:inline-flex" title="Total response data sent" />
            <span class="size-3.5 shrink-0" aria-hidden="true"></span>
        </div>
        <div class="flex flex-col">
            {#each table.shown as row (row.key)}
                {#if row.link}
                    <AppLink href={row.link} class={rowClass}>
                        {@render cells(row)}
                        <svg class="size-3.5 shrink-0 text-neutral-300 dark:text-fg-faint" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
                            <path stroke-linecap="round" stroke-linejoin="round" d="M9 5l7 7-7 7" />
                        </svg>
                    </AppLink>
                {:else}
                    <div class={rowClass}>
                        {@render cells(row)}
                        <span class="size-3.5 shrink-0" aria-hidden="true"></span>
                    </div>
                {/if}
            {/each}
        </div>
        <Pager table={anyTable} />
    </div>
{/if}
