<script lang="ts">
    // livewire/traffic/_device-chart.blade.php: the requests-by-device donut.
    import { onDestroy, onMount } from 'svelte';
    import { createChart, escapeHtml, textColor, type ApexChart, type ApexTooltipContext } from './apex';

    let { chartId, labels, series }: { chartId: string; labels: string[]; series: number[] } = $props();

    let element: HTMLDivElement;
    let chart: ApexChart | null = null;
    let destroyed = false;
    const palette = ['#3b82f6', '#f59e0b', '#ec4899', '#8b5cf6', '#10b981', '#14b8a6', '#6b7280'];
    // ApexCharts writes legend text with innerHTML; device labels come from request data.
    const legend = () => ({ position: 'bottom', labels: { colors: textColor }, formatter: (seriesName: string) => escapeHtml(seriesName) });

    onMount(async () => {
        chart = await createChart(element, () => ({
            chart: { type: 'donut', height: 240, background: 'transparent', animations: { enabled: false } },
            series: series.map((value) => Math.trunc(value)),
            labels: [...labels],
            colors: palette,
            stroke: { width: 2 },
            dataLabels: { enabled: false },
            legend: legend(),
            plotOptions: { pie: { donut: { size: '68%' } } },
            tooltip: {
                fillSeriesColor: false,
                custom: ({ series: values, seriesIndex, w }: { series: number[] } & Omit<ApexTooltipContext, 'series'>) => {
                    const label = escapeHtml(w.globals.labels[seriesIndex] ?? '');
                    const requests = Number(values[seriesIndex] ?? 0).toLocaleString();

                    return `<div class="apexcharts-tooltip-custom">
                        <div class="apexcharts-tooltip-custom-value">${label}: <span class="apexcharts-tooltip-value-bold">${requests} requests</span></div>
                    </div>`;
                },
            },
            noData: { text: 'Loading devices…', style: { color: textColor } },
        }), () => !destroyed);
        chart?.render();
    });

    let first = true;
    $effect(() => {
        const nextLabels = [...labels];
        const nextSeries = [...series];
        if (first) {
            first = false;
            return;
        }
        chart?.updateOptions({ labels: nextLabels, legend: legend() });
        chart?.updateSeries(nextSeries);
    });

    onDestroy(() => {
        destroyed = true;
        chart?.destroy();
    });
</script>

<div bind:this={element} id="{chartId}-device" class="min-h-[240px] w-full"></div>
