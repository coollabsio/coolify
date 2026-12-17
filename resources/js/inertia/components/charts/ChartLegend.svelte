<script lang="ts">
    /**
     * renderChartLegend() of layouts/base.blade.php: one entry per series (a colored dot, the name, and the last
     * known value) in the header of a chart card.
     *
     * Props:
     * - `id`: the DOM id of the legend element (Blade: `{chartId}-{key}-legend`).
     * - `series`: the series of the chart; an entry shows a value only when its data has a non-null point.
     * - `formatter`: formats the last value (components/charts/format.ts).
     * - `loaded`: false renders the empty element (before the first data, like the Blade legend).
     */
    import type { ValueFormatter } from './format';
    import type { ChartSeries } from './types';

    let { id, series, formatter, loaded = true }: { id?: string; series: ChartSeries[]; formatter: ValueFormatter; loaded?: boolean } = $props();

    const lastValue = (data: ChartSeries['data']): number | null => {
        const points = data ?? [];
        for (let index = points.length - 1; index >= 0; index--) {
            const value = points[index]?.[1];
            if (value !== null && value !== undefined) {
                return value;
            }
        }
        return null;
    };
</script>

<div {id} class="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs">
    {#if loaded}
        {#each series as item (item.name)}
            {@const value = lastValue(item.data)}
            <span class="inline-flex items-center gap-1.5"><span class="size-2 shrink-0 rounded-full" style:background-color={item.color}></span><span class="text-neutral-500 dark:text-fg-dim">{item.name}</span>{#if value !== null}<span class="font-medium tabular-nums text-black dark:text-fg">{formatter(value)}</span>{/if}</span>
        {/each}
    {/if}
</div>
