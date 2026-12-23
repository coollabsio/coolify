<script lang="ts">
    /**
     * A smooth area chart over time (ApexCharts, loaded with the first chart by analytics/apex.ts): the chart of the Blade
     * metric pages (chartOptions() of livewire/server/charts.blade.php). It renders on the next frame, so a grid cell
     * has its width, and joins the tooltip sync group `group` (syncChartTooltips of resources/js/charts.js).
     *
     * Props:
     * - `id`: the DOM id of the chart element (Blade: `{chartId}-cpu`, ...).
     * - `series`: the lines; `null` = not loaded yet (shows `loadingText`). A new array updates the chart.
     * - `formatter`: y axis, tooltip value (components/charts/format.ts). Default: percent.
     * - `loadingText`: the "no data" text before the first data. `noDataText`: after it.
     * - `group`: the tooltip sync group (Blade: `{chartId}-metrics`); null = no sync.
     * - `height`: px. `class`: classes of the chart element (default `min-h-[240px] w-full`).
     */
    import { onMount } from 'svelte';
    import { chartTooltipTime, syncChartTooltips } from '../../../charts.js';
    import { createChart, escapeHtml, textColor, type ApexChart, type ApexTooltipContext } from '@/components/analytics/apex';
    import { formatPercent, type ValueFormatter } from './format';
    import type { ChartSeries } from './types';

    let {
        id,
        series,
        formatter = formatPercent,
        loadingText = 'Loading…',
        noDataText = 'No data available',
        group = null,
        height = 240,
        class: className = 'min-h-[240px] w-full',
    }: {
        id?: string;
        series: ChartSeries[] | null;
        formatter?: ValueFormatter;
        loadingText?: string;
        noDataText?: string;
        group?: string | null;
        height?: number;
        class?: string;
    } = $props();

    let element: HTMLDivElement;
    let chart: ApexChart | null = null;
    let rendered = $state(false);

    const yaxis = () => ({
        min: 0,
        max: (max: number) => (max > 0 ? max * 1.2 : 1),
        forceNiceScale: true,
        tickAmount: 4,
        labels: { style: { colors: textColor }, formatter },
    });

    onMount(() => {
        let destroyed = false;
        let frame = 0;
        void createChart(element, () => {
            const initial = series;

            return {
                chart: {
                    height,
                    type: 'area',
                    toolbar: { show: false },
                    zoom: { enabled: false },
                    animations: { enabled: true },
                    background: 'transparent',
                },
                // The names of the initial series; the data comes with the first update.
                series: (initial ?? [{ name: '', color: '', data: [] }]).map((item) => ({ name: item.name, data: [] })),
                colors: (initial ?? []).map((item) => item.color),
                stroke: { curve: 'smooth', width: 2 },
                fill: { type: 'gradient', gradient: { opacityFrom: 0.28, opacityTo: 0.02, stops: [0, 90, 100] } },
                dataLabels: { enabled: false },
                grid: { borderColor: 'rgba(128, 128, 128, 0.14)', strokeDashArray: 4 },
                legend: { show: false },
                xaxis: { type: 'datetime', labels: { datetimeUTC: false, style: { colors: textColor } } },
                yaxis: yaxis(),
                noData: { text: loadingText, style: { color: textColor } },
                tooltip: {
                    shared: false,
                    intersect: false,
                    followCursor: false,
                    fixed: { enabled: false },
                    marker: { show: false },
                    custom: ({ series: values, seriesIndex, dataPointIndex, w }: ApexTooltipContext) => {
                        const timestamp = w.globals.seriesX[seriesIndex][dataPointIndex];
                        const lines = values.map((points, index) => (points[dataPointIndex] === undefined
                            ? ''
                            : `<div class="apexcharts-tooltip-custom-value">${escapeHtml(w.globals.seriesNames?.[index] ?? '')}: <span class="apexcharts-tooltip-value-bold">${formatter(points[dataPointIndex])}</span></div>`));

                        return `<div class="apexcharts-tooltip-custom">${lines.join('')}${chartTooltipTime(timestamp)}</div>`;
                    },
                },
            };
        }, () => !destroyed).then((created) => {
            chart = created;
            // Defer to the next frame so a grid cell is laid out before ApexCharts measures it.
            frame = requestAnimationFrame(() => {
                if (!chart) {
                    return;
                }
                chart.render();
                if (group) {
                    syncChartTooltips(group, [chart]);
                }
                rendered = true;
            });
        });

        return () => {
            destroyed = true;
            cancelAnimationFrame(frame);
            chart?.destroy();
            chart = null;
        };
    });

    $effect(() => {
        const next = series;
        if (!rendered || !chart || next === null) {
            return;
        }
        chart.updateOptions({
            colors: next.map((item) => item.color),
            series: next.map((item) => ({ name: item.name, data: item.data ?? [] })),
            xaxis: { type: 'datetime', labels: { datetimeUTC: false, style: { colors: textColor } } },
            yaxis: yaxis(),
            noData: { text: noDataText, style: { color: textColor } },
        });
    });
</script>

<div bind:this={element} {id} class={className}></div>
