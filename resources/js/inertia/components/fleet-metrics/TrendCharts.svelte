<script lang="ts" module>
    import type { MetricPoint } from '@/components/charts/types';

    export type FleetChartData = {
        cpu?: MetricPoint[]; memory?: MetricPoint[]; disk?: MetricPoint[]; load?: MetricPoint[];
        networkRx?: MetricPoint[]; networkTx?: MetricPoint[];
        sparkCategories?: number[]; cpuSpark?: (number | null)[]; memSpark?: (number | null)[]; diskSpark?: (number | null)[]; netSpark?: (number | null)[];
    };
</script>

<script lang="ts">
    // The trend cards of livewire/fleet/metrics.blade.php: CPU (full width), memory, network, load, and disk area
    // charts with a legend of the last values in the card header and synced tooltips. Updates in place when `data`
    // changes. Props: chartId (the tooltip sync group), data, cpuHelper.
    import MetricChartCard from '@/components/charts/MetricChartCard.svelte';
    import { formatBytes, formatNumber, formatRate, type ValueFormatter } from '@/components/charts/format';
    import type { ChartSeries } from '@/components/charts/types';

    let { chartId, data, cpuHelper }: { chartId: string; data: FleetChartData; cpuHelper: string } = $props();

    /** One decimal, like the Blade page (charts/format.ts formatPercent shows two below 1%). */
    const formatPercent: ValueFormatter = (value) => `${Number(Number(value).toFixed(1))}%`;

    const cards = $derived<{ key: string; title: string; series: ChartSeries[]; formatter: ValueFormatter }[]>([
        { key: 'cpu', title: 'CPU', series: [{ name: 'CPU %', color: '#3b82f6', data: data.cpu ?? [] }], formatter: formatPercent },
        { key: 'memory', title: 'Memory used', series: [{ name: 'Memory', color: '#8b5cf6', data: data.memory ?? [] }], formatter: formatBytes },
        { key: 'network', title: 'Network throughput', series: [{ name: 'RX', color: '#10b981', data: data.networkRx ?? [] }, { name: 'TX', color: '#f59e0b', data: data.networkTx ?? [] }], formatter: formatRate },
        { key: 'load', title: 'Load average', series: [{ name: 'Load', color: '#14b8a6', data: data.load ?? [] }], formatter: formatNumber },
        { key: 'disk', title: 'Disk usage', series: [{ name: 'Disk %', color: '#ef4444', data: data.disk ?? [] }], formatter: formatPercent },
    ]);
</script>

<div class="grid gap-6 lg:grid-cols-2">
    {#each cards as card (card.key)}
        <MetricChartCard title={card.title} helper={card.key === 'cpu' ? cpuHelper : null} class={card.key === 'cpu' ? 'lg:col-span-2' : ''}
            chartId="fleet-chart-{card.key}" series={card.series} formatter={card.formatter} group={chartId}
            loadingText="No data for this range" noDataText="No data for this range" />
    {/each}
</div>
