type LegendItem = { name: string; color: string; data: Array<[number, number | null]> | null; formatter: (value: number) => string };

export function chartTooltipTime(timestamp: number, options?: { seconds?: boolean }): string;
/** `charts` are ApexCharts instances (the function also reads their `w.globals`). */
export function syncChartTooltips(group: string, charts: Array<{ el: HTMLElement }>): void;
export function renderChartLegend(element: HTMLElement | null, items: LegendItem[]): void;
