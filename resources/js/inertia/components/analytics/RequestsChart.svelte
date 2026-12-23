<script lang="ts">
    // livewire/traffic/_requests-chart.blade.php: total requests per bucket as one area series, with a no-data
    // overlay when no bucket carries requests.
    import { onDestroy, onMount } from 'svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import { chartTooltipTime } from '../../../charts.js';
    import { createChart, cssVar, textColor, type ApexChart, type ApexTooltipContext } from './apex';
    import type { ChartPayload } from './types';

    let { chartId, payload, hasData }: { chartId: string; payload: ChartPayload; hasData: boolean } = $props();

    let element: HTMLDivElement;
    let chart: ApexChart | null = null;
    let destroyed = false;
    const accent = (): string => cssVar('--chart-status-3xx') || '#3b82f6';
    const gridColor = (): string => cssVar('--chart-geo-empty') || 'rgba(128,128,128,0.15)';
    const compactNumber = new Intl.NumberFormat(undefined, { notation: 'compact', maximumFractionDigits: 1 });
    // `24h` buckets are hourly, `7d`/`30d` daily.
    const timeFormat = (range: string): string => (range === '24h' ? 'HH:mm' : 'dd MMM');
    const points = (data: ChartPayload) => (data.timeSeries.categories || []).map((c, i) => ({ x: c, y: (data.timeSeries.requests && data.timeSeries.requests[i]) || 0 }));

    onMount(async () => {
        chart = await createChart(element, () => ({
            chart: { height: 220, type: 'area', toolbar: { show: false }, zoom: { enabled: false }, animations: { enabled: false }, background: 'transparent' },
            series: [{ name: 'Requests', data: points(payload) }],
            colors: [accent()],
            dataLabels: { enabled: false },
            stroke: { width: 2, curve: 'smooth' },
            fill: { type: 'gradient', gradient: { opacityFrom: 0.35, opacityTo: 0.05 } },
            xaxis: { type: 'datetime', labels: { style: { colors: textColor }, datetimeUTC: false }, axisBorder: { show: false }, axisTicks: { show: false } },
            yaxis: { labels: { minWidth: 28, maxWidth: 28, style: { colors: textColor }, formatter: (value: number) => compactNumber.format(Math.round(value)) } },
            grid: { borderColor: gridColor(), padding: { left: 6, right: 12, top: 12, bottom: 0 } },
            legend: { show: false },
            noData: { text: 'Loading requests…', style: { color: textColor } },
            tooltip: {
                shared: true,
                intersect: false,
                marker: { show: false },
                custom: ({ series, seriesIndex, dataPointIndex, w }: ApexTooltipContext) => {
                    const requests = series[seriesIndex][dataPointIndex];
                    const timestamp = w.globals.seriesX[seriesIndex][dataPointIndex];

                    return `<div class="apexcharts-tooltip-custom">
                        <div class="apexcharts-tooltip-custom-value">Requests: <span class="apexcharts-tooltip-value-bold">${requests.toLocaleString()}</span></div>
                        ${chartTooltipTime(timestamp, { seconds: false })}
                    </div>`;
                },
            },
        }), () => !destroyed);
        chart?.render();
    });

    let first = true;
    $effect(() => {
        const next = payload;
        if (first) {
            first = false;
            return;
        }
        chart?.updateOptions({
            colors: [accent()],
            grid: { borderColor: gridColor(), padding: { left: 6, right: 12, top: 12, bottom: 0 } },
            xaxis: { type: 'datetime', labels: { style: { colors: textColor }, datetimeUTC: false, format: timeFormat(next.range) } },
            tooltip: { x: { format: timeFormat(next.range) } },
        });
        chart?.updateSeries([{ name: 'Requests', data: points(next) }]);
    });

    onDestroy(() => {
        destroyed = true;
        chart?.destroy();
    });
</script>

<div class="relative w-full">
    <div bind:this={element} id="{chartId}-requests" class="min-h-[220px] w-full"></div>
    <div id="{chartId}-requests-empty" style="display: {hasData ? 'none' : 'flex'}"
        class="absolute inset-0 items-center justify-center bg-white dark:bg-base">
        <Empty size="sm" title="No requests in this range"
            description="No request traffic was recorded for the selected filters and range. Try a wider range or check back later."
            iconName="analytics" />
    </div>
</div>
