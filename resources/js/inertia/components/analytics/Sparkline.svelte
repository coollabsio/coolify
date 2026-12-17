<script lang="ts">
    // livewire/traffic/_sparkline.blade.php: a tiny axis-less area spark for a KPI tile. A no-data / all-zero series
    // draws a flat muted baseline. The hover tooltip renders in a fixed element on <body>, below the spark, because
    // the tile grids clip overflow. Updates in place when `values` changes.
    // Props: id, values (numbers), categories (timestamps), colorVar (CSS custom property) or color, label, format.
    import { onDestroy, onMount } from 'svelte';
    import { chartTooltipTime } from '../../../charts.js';
    import { createChart, cssVar, escapeHtml, formatBytes, type ApexChart, type ApexTooltipContext } from './apex';

    let {
        id,
        values = [],
        categories = [],
        colorVar = '--chart-status-3xx',
        color = '',
        label = 'Value',
        format = 'number',
    }: {
        id: string;
        values?: (number | null)[];
        categories?: number[];
        colorVar?: string;
        color?: string;
        label?: string;
        format?: 'number' | 'bytes' | 'ms' | 'percent';
    } = $props();

    let element: HTMLDivElement;
    let chart: ApexChart | null = null;
    let destroyed = false;
    let tip: HTMLDivElement | null = null;

    const accent = (): string => color || cssVar(colorVar) || '#3b82f6';
    const muted = (): string => cssVar('--chart-geo-empty') || 'rgba(128,128,128,0.45)';
    const isFlat = (a: (number | null)[]): boolean => !Array.isArray(a) || a.length === 0 || a.every((v) => !Number(v));
    const points = (data: (number | null)[], cats: number[]) => data.map((value, index) => (cats[index] === undefined ? value : { x: cats[index], y: value }));

    function opts(data: (number | null)[], cats: number[]) {
        const flat = isFlat(data);
        const length = Array.isArray(data) && data.length ? data.length : 12;
        const series = flat ? Array(length).fill(0) : data;

        return {
            series: [{ name: label, data: points(series, cats) }],
            colors: [flat ? muted() : accent()],
            stroke: { width: flat ? 1 : 1.5, curve: 'smooth' },
            fill: { type: 'gradient', gradient: { opacityFrom: flat ? 0 : 0.35, opacityTo: 0 } },
            tooltip: { enabled: !flat },
            yaxis: { show: false, labels: { show: false }, ...(flat ? { min: -1, max: 1 } : {}) },
        };
    }

    function formatValue(value: number | null | undefined): string {
        if (value === null || value === undefined) {
            return '—';
        }
        if (format === 'bytes') {
            return formatBytes(value);
        }
        if (format === 'ms') {
            return `${Number(value).toLocaleString()} ms`;
        }
        if (format === 'percent') {
            return `${Number(Number(value).toFixed(1)).toLocaleString()}%`;
        }

        return Number(value).toLocaleString();
    }

    function showTip(html: string, pointX: number): void {
        if (!tip) {
            tip = document.createElement('div');
            tip.className = 'pointer-events-none fixed z-50';
            document.body.appendChild(tip);
        }
        tip.innerHTML = html;
        tip.hidden = false;
        const rect = element.getBoundingClientRect();
        const width = tip.offsetWidth;
        const left = Math.min(Math.max(rect.left + pointX - width / 2, 8), window.innerWidth - width - 8);
        tip.style.left = `${left}px`;
        tip.style.top = `${rect.bottom + 8}px`;
    }

    const hideTip = (): void => {
        if (tip) {
            tip.hidden = true;
        }
    };

    onMount(async () => {
        element.addEventListener('mouseleave', hideTip);
        window.addEventListener('scroll', hideTip, { capture: true, passive: true });
        chart = await createChart(element, () => {
            const o = opts(values, categories);

            return {
                chart: { type: 'area', height: 36, sparkline: { enabled: true }, animations: { enabled: false }, background: 'transparent' },
                series: o.series,
                colors: o.colors,
                stroke: o.stroke,
                fill: o.fill,
                markers: { size: 0, hover: { size: 5, sizeOffset: 2 } },
                yaxis: o.yaxis,
                xaxis: { type: 'datetime', labels: { show: false }, axisBorder: { show: false }, axisTicks: { show: false } },
                grid: { padding: { left: 4, right: 4, top: 0, bottom: 0 } },
                tooltip: {
                    enabled: o.tooltip.enabled,
                    shared: true,
                    intersect: false,
                    fixed: { enabled: false },
                    x: { show: false },
                    marker: { show: false },
                    custom: ({ series, dataPointIndex, w }: ApexTooltipContext) => {
                        const value = series[0][dataPointIndex];
                        const timestamp = w.globals.seriesX[0][dataPointIndex];
                        showTip(`<div class='apexcharts-tooltip-custom'>
                            <div class='apexcharts-tooltip-custom-value'>${escapeHtml(label)}: <span class='apexcharts-tooltip-value-bold'>${formatValue(value)}</span></div>
                            ${chartTooltipTime(timestamp, { seconds: false })}
                        </div>`, w.globals.translateX + w.globals.seriesXvalues[0][dataPointIndex]);

                        return '';
                    },
                },
            };
        }, () => !destroyed);
        chart?.render();
    });

    // Livewire.on(event): a new payload updates the spark without a re-render.
    let first = true;
    $effect(() => {
        const o = opts(values, categories);
        if (first) {
            first = false;
            return;
        }
        chart?.updateOptions({ colors: o.colors, stroke: o.stroke, fill: o.fill, tooltip: { enabled: o.tooltip.enabled }, yaxis: o.yaxis }, false, false);
        chart?.updateSeries(o.series);
    });

    onDestroy(() => {
        destroyed = true;
        chart?.destroy();
        tip?.remove();
        window.removeEventListener('scroll', hideTip, { capture: true });
    });
</script>

<div bind:this={element} {id} class="h-9 w-full [&_.apexcharts-svg]:overflow-visible!"></div>
