/**
 * Value formatters of the time series charts (livewire/server/charts.blade.php, livewire/fleet/metrics.blade.php,
 * livewire/project/shared/metrics.blade.php). Pass one as the `formatter` of TimeSeriesChart, ChartLegend, or
 * MetricChartCard.
 */
import { formatBytes } from '@/components/analytics/apex';

export type ValueFormatter = (value: number) => string;

/** 12.5% (two decimals below 1%). */
export const formatPercent: ValueFormatter = (value) => {
    const number = Number(value);
    const precision = Math.abs(number) < 1 ? 2 : 1;

    return `${Number(number.toFixed(precision))}%`;
};

/** A plain number with up to two decimals, in the browser locale. */
export const formatNumber: ValueFormatter = (value) => Number(Number(value).toFixed(2)).toLocaleString();

/** Bytes per second: 1.5 MB/s. */
export const formatRate: ValueFormatter = (value) => `${formatBytes(value)}/s`;

export { formatBytes };
