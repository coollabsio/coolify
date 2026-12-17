/**
 * The ApexCharts globals that layouts/base.blade.php loads for every page (js/apexcharts.js, window.chartTooltipTime,
 * window.syncChartTooltips, renderChartLegend). Svelte pages use them like the Blade chart scripts.
 */
export type ApexChart = {
    el: HTMLElement;
    render(): Promise<void>;
    updateSeries(series: unknown, animate?: boolean): void;
    updateOptions(options: Record<string, unknown>, redraw?: boolean, animate?: boolean): void;
    destroy(): void;
};

export type ApexTooltipContext = {
    series: number[][];
    seriesIndex: number;
    dataPointIndex: number;
    w: { globals: { seriesX: number[][]; seriesNames: string[]; labels: string[]; translateX: number; seriesXvalues: number[][] } };
};

type ChartWindow = Window & {
    ApexCharts?: new (element: HTMLElement, options: Record<string, unknown>) => ApexChart;
    chartTooltipTime: (timestamp: number, options?: { seconds?: boolean }) => string;
    syncChartTooltips?: (group: string, charts: ApexChart[]) => void;
    renderChartLegend?: (element: HTMLElement | null, items: { name: string; color: string; data: [number, number | null][]; formatter: (value: number) => string }[]) => void;
};

export const chartWindow = (): ChartWindow => window as unknown as ChartWindow;

/** Chart text follows the CSS text color (textColor of layouts/base.blade.php). */
export const textColor = 'currentColor';

export function createChart(element: HTMLElement, options: Record<string, unknown>): ApexChart | null {
    const Apex = chartWindow().ApexCharts;

    return Apex ? new Apex(element, options) : null;
}

export const cssVar = (name: string): string => getComputedStyle(document.documentElement).getPropertyValue(name).trim();

export function formatBytes(value: number): string {
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    let amount = Number(value) || 0;
    let unit = 0;
    while (amount >= 1024 && unit < units.length - 1) {
        amount /= 1024;
        unit++;
    }

    return `${Number(amount.toFixed(unit === 0 ? 0 : 2))} ${units[unit]}`;
}

export const escapeHtml = (value: unknown): string => String(value).replace(/[&<>'"]/g, (character) => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', "'": '&#039;', '"': '&quot;',
})[character] as string);
