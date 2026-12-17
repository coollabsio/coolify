/**
 * ApexCharts from npm, loaded on the first chart of a page (its own chunk), and the chart globals of
 * layouts/base.blade.php that Svelte pages use like the Blade chart scripts (window.chartTooltipTime,
 * window.syncChartTooltips).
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
    chartTooltipTime: (timestamp: number, options?: { seconds?: boolean }) => string;
    syncChartTooltips?: (group: string, charts: ApexChart[]) => void;
};

export const chartWindow = (): ChartWindow => window as unknown as ChartWindow;

/** Chart text follows the CSS text color (textColor of layouts/base.blade.php). */
export const textColor = 'currentColor';

type ApexChartsConstructor = new (element: HTMLElement, options: Record<string, unknown>) => ApexChart;

let apexCharts: Promise<ApexChartsConstructor> | null = null;

/**
 * Creates a chart once ApexCharts has loaded, or null when `alive()` says that the component was destroyed in the
 * meantime. `options` is read after the load, so it sees the current props.
 */
export async function createChart(element: HTMLElement, options: () => Record<string, unknown>, alive: () => boolean): Promise<ApexChart | null> {
    apexCharts ??= import('apexcharts').then((module) => module.default as unknown as ApexChartsConstructor);
    const Apex = await apexCharts;

    return alive() ? new Apex(element, options()) : null;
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
