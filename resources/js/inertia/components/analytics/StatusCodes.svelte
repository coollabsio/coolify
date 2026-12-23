<script lang="ts">
    // livewire/traffic/_status-codes.blade.php: a stacked bar of responses by status class with a legend, and a
    // cursor-following tooltip.
    import Empty from '@/components/ui/Empty.svelte';
    import type { AnalyticsData } from './types';

    let { statusCodes }: { statusCodes: AnalyticsData['statusCodes'] } = $props();

    let tip = $state({ show: false, x: 0, y: 0, label: '', count: '', pct: '', color: '' });
    let hovered = $state<string | null>(null);

    function show(event: MouseEvent, code: AnalyticsData['statusCodes']['codes'][number]): void {
        tip = { show: true, x: event.clientX, y: event.clientY, label: code.label, count: code.number, pct: code.pct, color: code.color };
        hovered = code.label;
    }
</script>

<div class="flex flex-col gap-3">
    <div class="flex flex-wrap items-center gap-x-5 gap-y-2">
        {#each statusCodes.codes as code (code.label)}
            <div class="flex items-center gap-1.5">
                <span class="h-2 w-2 shrink-0 rounded-full" style="background-color: {code.color};" aria-hidden="true"></span>
                <span class="text-[12px] text-neutral-500 dark:text-fg-dim">{code.label}</span>
                <span class="text-[12px] font-semibold tabular-nums text-black dark:text-fg" title="{code.number} responses">{code.text}</span>
            </div>
        {/each}
    </div>

    {#if statusCodes.total > 0}
        <div class="flex h-7 w-full overflow-hidden rounded-md bg-neutral-100 dark:bg-white/[0.06]">
            {#each statusCodes.codes as code (code.label)}
                {#if code.count > 0}
                    <!-- svelte-ignore a11y_no_static_element_interactions -->
                    <div class="h-full cursor-default"
                        style="width: {code.width}%; background-color: {code.color}; transition: filter 0.12s ease;{hovered === code.label ? ' filter: brightness(1.12);' : ''}"
                        onmouseenter={(event) => show(event, code)}
                        onmousemove={(event) => { tip.x = event.clientX; tip.y = event.clientY; }}
                        onmouseleave={() => { tip.show = false; hovered = null; }}></div>
                {/if}
            {/each}
        </div>

        {#if tip.show}
            <div style="left: {tip.x + 14}px; top: {tip.y + 14}px;"
                class="pointer-events-none fixed z-[100] rounded-lg border border-neutral-700 bg-neutral-900 px-2.5 py-1.5 text-white shadow-lg">
                <div class="flex items-center gap-1.5 text-[12px] font-medium">
                    <span class="h-2 w-2 shrink-0 rounded-full" style="background-color: {tip.color};" aria-hidden="true"></span>
                    <span>{tip.label}</span>
                </div>
                <div class="mt-0.5 text-[11px] text-neutral-300">
                    <span>{tip.count}</span> responses · <span>{tip.pct}</span>
                </div>
            </div>
        {/if}
    {:else}
        <Empty size="sm" title="No status data" description="No responses were recorded for the selected range." iconName="network" />
    {/if}
</div>
