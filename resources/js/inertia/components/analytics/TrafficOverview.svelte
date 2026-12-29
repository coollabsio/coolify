<script lang="ts">
    // The five number tiles of the traffic analytics (livewire/analytics.blade.php and
    // livewire/project/application/analytics.blade.php).
    import Sparkline from './Sparkline.svelte';
    import type { AnalyticsData } from './types';

    let { data, chartId, uniquesNote, latencyNote }: {
        data: AnalyticsData;
        chartId: string;
        /** The tooltips of "~ approximate": what the numbers are merged from. */
        uniquesNote: string;
        latencyNote: string;
    } = $props();

    const approxBadge = 'ml-1.5 inline-flex items-center rounded-full bg-amber-100 px-1.5 py-0.5 text-[9px] font-medium tracking-wide text-amber-700 uppercase dark:bg-amber-500/10 dark:text-amber-400';
    const tile = 'flex flex-col bg-[var(--coollabs-base)] px-4 py-3';
    const tileLabel = 'text-[11px] font-medium tracking-wide text-neutral-500 uppercase dark:text-fg-dim';
    const tileValue = 'mt-1 text-xl font-semibold text-black tabular-nums dark:text-fg';
</script>

<div class="grid grid-cols-2 gap-px overflow-hidden rounded-lg bg-neutral-200 sm:grid-cols-3 lg:grid-cols-5 dark:bg-white/[0.07]">
    <div class={tile}>
        <span class={tileLabel}>Requests</span>
        <span class={tileValue} title={data.overview.requestsTitle}>{data.overview.requests}</span>
        <div class="mt-auto pt-3">
            <Sparkline id="{chartId}-spark-requests" values={data.chart.requestsSpark} categories={data.chart.sparkCategories} colorVar="--chart-status-3xx" label="Requests" />
        </div>
    </div>
    <div class={tile}>
        <span class="flex items-center {tileLabel}">
            Unique visitors
            {#if data.uniquesApproximate}
                <span title={uniquesNote} class={approxBadge}>~ approximate</span>
            {/if}
        </span>
        <span class={tileValue} title={data.overview.uniquesTitle}>{data.overview.uniques}</span>
        <div class="mt-auto pt-3">
            <Sparkline id="{chartId}-spark-visitors" values={data.chart.uniquesSpark} categories={data.chart.sparkCategories} colorVar="--chart-status-2xx" label="Visitors" />
        </div>
    </div>
    <div class={tile}>
        <span class={tileLabel}>Bandwidth</span>
        <span class={tileValue}>{data.overview.bandwidth}</span>
        <div class="mt-auto pt-3">
            <Sparkline id="{chartId}-spark-bandwidth" values={data.chart.bandwidthSpark} categories={data.chart.sparkCategories} colorVar="--chart-spark-bandwidth" label="Bandwidth" format="bytes" />
        </div>
    </div>
    <div class={tile}>
        <span class={tileLabel}>Error rate</span>
        <span class={tileValue}>{data.overview.errorRate}</span>
        <div class="mt-auto pt-3">
            <Sparkline id="{chartId}-spark-errors" values={data.chart.errorsSpark} categories={data.chart.sparkCategories} colorVar="--chart-status-5xx" label="Errors" />
        </div>
    </div>
    <div class="col-span-2 sm:col-span-1 {tile}">
        <span class="flex items-center {tileLabel}">
            p95 latency
            {#if data.latencyApproximate}
                <span title={latencyNote} class={approxBadge}>~ approximate</span>
            {/if}
        </span>
        <span class={tileValue}>{data.overview.latency}</span>
        <div class="mt-auto pt-3">
            <Sparkline id="{chartId}-spark-latency" values={data.chart.latencySpark} categories={data.chart.sparkCategories} colorVar="--chart-status-4xx" label="p95 latency" format="ms" />
        </div>
    </div>
</div>
