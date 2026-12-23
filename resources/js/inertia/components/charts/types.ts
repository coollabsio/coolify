/** A [timestamp in ms, value] point of App\Traits\HasMetrics. A null value is a gap. */
export type MetricPoint = [number, number | null];

/**
 * One line of a time series chart.
 * - `name`: the series name (tooltip and legend).
 * - `color`: a CSS color.
 * - `data`: the points; null or [] shows the chart's "no data" text.
 */
export type ChartSeries = { name: string; color: string; data: MetricPoint[] | null };
