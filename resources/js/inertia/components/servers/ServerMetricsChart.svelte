<script lang="ts" module>
    /** [timestamp in ms, percent] points of App\Traits\HasMetrics. */
    export type MetricPoint = [number, number];
    export type DashboardMetrics = { cpu: MetricPoint[] | null; memory: MetricPoint[] | null };
</script>

<script lang="ts">
    // livewire/dashboard/server-metrics-chart.blade.php: the CPU and memory area chart behind a server card.
    // Loads at once, every 60 s while the tab is visible, and when the tab was hidden for 60 s or more.
    // Each chart sends its own request (Livewire: #[Isolate]), so a slow server does not delay the others.
    import { onMount } from 'svelte';

    type ApexChart = { render(): Promise<void>; updateSeries(series: { name: string; data: MetricPoint[] }[]): void; destroy(): void };
    type TooltipContext = { series: number[][]; seriesIndex: number; dataPointIndex: number; w: { globals: { seriesX: number[][] } } };
    type ChartWindow = Window & {
        ApexCharts: new (element: HTMLElement, options: Record<string, unknown>) => ApexChart;
        chartTooltipTime: (timestamp: number) => string;
    };

    let {
        uuid,
        url,
        onData,
    }: {
        uuid: string;
        /** Web\ServerController::dashboardMetrics(). */
        url: string;
        /** Called with each new answer (Blade: Livewire.on('dashboard-server-metrics-{uuid}')). */
        onData?: (metrics: DashboardMetrics) => void;
    } = $props();

    let element: HTMLDivElement;

    onMount(() => {
        const chartWindow = window as unknown as ChartWindow;
        const chart = new chartWindow.ApexCharts(element, {
            chart: {
                height: '100%',
                type: 'area',
                toolbar: { show: false },
                zoom: { enabled: false },
                animations: { enabled: true },
                sparkline: { enabled: true },
                background: 'transparent',
            },
            series: [
                { name: 'CPU', data: [] },
                { name: 'Memory', data: [] },
            ],
            colors: ['rgba(30, 144, 255, 0.52)', 'rgba(168, 85, 247, 0.42)'],
            stroke: {
                curve: 'smooth',
                width: 1.5,
            },
            fill: {
                type: 'gradient',
                gradient: {
                    opacityFrom: 0.18,
                    opacityTo: 0.02,
                    stops: [0, 100],
                },
            },
            dataLabels: { enabled: false },
            grid: { show: false },
            legend: { show: false },
            markers: { size: 0 },
            xaxis: {
                type: 'datetime',
                labels: { show: false },
                axisBorder: { show: false },
                axisTicks: { show: false },
            },
            yaxis: {
                min: 0,
                max: 100,
                labels: { show: false },
            },
            tooltip: {
                shared: true,
                intersect: false,
                marker: { show: false },
                custom: ({ series, seriesIndex, dataPointIndex, w }: TooltipContext) => {
                    const cpu = series[0][dataPointIndex];
                    const memory = series[1][dataPointIndex];
                    const timestamp = w.globals.seriesX[seriesIndex][dataPointIndex];
                    const formatPercent = (value: number) => (Number.isFinite(value) ? `${Number(value.toFixed(1))}%` : '—');

                    const dot = (color: string) => `<span style="display:inline-block;width:8px;height:8px;border-radius:9999px;margin-right:6px;flex:none;background:${color}"></span>`;

                    return `<div class="apexcharts-tooltip-custom">
                                    <div class="apexcharts-tooltip-custom-value" style="display:flex;align-items:center">${dot('rgb(30, 144, 255)')}CPU: <span class="apexcharts-tooltip-value-bold" style="margin-left:4px">${formatPercent(cpu)}</span></div>
                                    <div class="apexcharts-tooltip-custom-value" style="display:flex;align-items:center">${dot('rgb(168, 85, 247)')}Memory: <span class="apexcharts-tooltip-value-bold" style="margin-left:4px">${formatPercent(memory)}</span></div>
                                    ${chartWindow.chartTooltipTime(timestamp)}
                                </div>`;
                },
            },
        });
        chart.render();

        let destroyed = false;
        const loadData = async (): Promise<void> => {
            try {
                const response = await fetch(url, { headers: { Accept: 'application/json', 'X-Requested-With': 'XMLHttpRequest' } });
                // 204: the server is not functional or Sentinel did not answer; keep the data.
                if (destroyed || response.status !== 200) {
                    return;
                }
                const metrics = (await response.json()) as DashboardMetrics;
                chart.updateSeries([
                    { name: 'CPU', data: metrics.cpu ?? [] },
                    { name: 'Memory', data: metrics.memory ?? [] },
                ]);
                onData?.(metrics);
            } catch {
                // Like a failed Livewire request: the chart keeps its data until the next refresh.
            }
        };

        let hiddenAt: number | null = null;
        const visibilityHandler = () => {
            if (document.hidden) {
                hiddenAt = Date.now();
                return;
            }
            if (hiddenAt && Date.now() - hiddenAt >= 60000) {
                loadData();
            }
            hiddenAt = null;
        };
        document.addEventListener('visibilitychange', visibilityHandler);
        const refreshInterval = window.setInterval(() => {
            if (!document.hidden) {
                loadData();
            }
        }, 60000);

        loadData();

        return () => {
            destroyed = true;
            window.clearInterval(refreshInterval);
            document.removeEventListener('visibilitychange', visibilityHandler);
            chart.destroy();
        };
    });
</script>

<div
    class="absolute right-0 bottom-0 h-2/3 w-full rounded-b-xl [&_.apexcharts-svg]:overflow-hidden [&_.apexcharts-svg]:rounded-b-xl [&_.apexcharts-tooltip]:z-30!">
    <div bind:this={element} id="dashboard-server-metrics-{uuid}" class="h-full w-full"></div>
</div>
