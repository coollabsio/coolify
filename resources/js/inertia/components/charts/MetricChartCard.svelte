<script lang="ts">
    /**
     * A settings card with a time series chart and its legend in the header (the chart cards of
     * livewire/server/charts.blade.php and livewire/fleet/metrics.blade.php).
     *
     * Props:
     * - `id`, `title`, `helper`, `class`: of the card (components/ui/SettingsSection.svelte).
     * - `chartId`: the DOM id of the chart; the legend gets `{chartId}-legend`.
     * - `series`: the lines (components/charts/types.ts); null = not loaded yet (the legend stays empty).
     * - `formatter`, `loadingText`, `noDataText`, `group`, `height`: see TimeSeriesChart.svelte.
     */
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import type { Snippet } from 'svelte';
    import ChartLegend from './ChartLegend.svelte';
    import { formatPercent, type ValueFormatter } from './format';
    import TimeSeriesChart from './TimeSeriesChart.svelte';
    import type { ChartSeries } from './types';

    let {
        id,
        title,
        helper = null,
        class: className = '',
        chartId,
        series,
        legend = [],
        formatter = formatPercent,
        loadingText,
        noDataText,
        group = null,
        height = 240,
    }: {
        id?: string;
        title: string;
        helper?: string | Snippet | null;
        class?: string;
        chartId: string;
        series: ChartSeries[] | null;
        /** The legend entries while `series` is null (the legend is empty before the first data, like Blade). */
        legend?: ChartSeries[];
        formatter?: ValueFormatter;
        loadingText?: string;
        noDataText?: string;
        group?: string | null;
        height?: number;
    } = $props();
</script>

<SettingsSection {id} {title} {helper} class={className}>
    {#snippet actions()}
        <ChartLegend id="{chartId}-legend" series={series ?? legend} {formatter} loaded={series !== null} />
    {/snippet}
    <TimeSeriesChart id={chartId} {series} {formatter} {loadingText} {noDataText} {group} {height} />
</SettingsSection>
