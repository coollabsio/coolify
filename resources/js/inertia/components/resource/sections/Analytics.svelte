<script lang="ts">
    // livewire/project/application/analytics.blade.php (Livewire Project\{Application,Service}\Analytics,
    // Sections\AnalyticsSection): the traffic of one application or service. Like the lazy Livewire component, the
    // skeleton (analytics-placeholder.blade.php) shows until the traffic loads from `urls.data`; a new range and the
    // live refresh (every 60 s) load it again.
    import { onDestroy, onMount } from 'svelte';
    import BreakdownSection from '@/components/analytics/BreakdownSection.svelte';
    import DeviceChart from '@/components/analytics/DeviceChart.svelte';
    import Geo from '@/components/analytics/Geo.svelte';
    import LiveToggle from '@/components/analytics/LiveToggle.svelte';
    import PathsList from '@/components/analytics/PathsList.svelte';
    import RequestsChart from '@/components/analytics/RequestsChart.svelte';
    import Sparkline from '@/components/analytics/Sparkline.svelte';
    import StatusCodes from '@/components/analytics/StatusCodes.svelte';
    import type { AnalyticsData } from '@/components/analytics/types';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ExternalLink from '@/components/ui/ExternalLink.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import Skeleton from '@/components/ui/Skeleton.svelte';
    import SkeletonTable from '@/components/ui/skeleton/Table.svelte';
    import SkeletonTiles from '@/components/ui/skeleton/Tiles.svelte';
    import { toast } from '@/lib/toast';
    import type { SectionResource } from '../section';

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            enabled: boolean;
            chartId: string;
            urls: { server: string | null; data: string };
        };
    } = $props();

    type Answer = { range: string; data: AnalyticsData | null; error: string | null };

    let loaded = $state(false);
    let data = $state<AnalyticsData | null>(null);
    let range = $state<ListboxValue>('24h');
    let rangeLoading = $state(false);
    let live = $state(false);
    let requestId = 0;

    const chartId = $derived(sectionProps.chartId);

    /** ResourceTrafficAnalytics::loadData(). */
    async function load(): Promise<void> {
        const id = ++requestId;
        try {
            const response = await fetch(`${sectionProps.urls.data}?range=${encodeURIComponent(String(range ?? '24h'))}`, {
                headers: { Accept: 'application/json', 'X-Requested-With': 'XMLHttpRequest' },
                credentials: 'same-origin',
            });
            if (!response.ok) {
                throw new Error(String(response.status));
            }
            const body = (await response.json()) as Answer;
            if (id !== requestId) {
                return;
            }
            if (body.error) {
                toast('error', 'Error', body.error);
            }
            data = body.data;
            range = body.range;
        } catch {
            if (id === requestId) {
                toast('error', 'Error', 'Could not load the analytics. Reload the page and try again.');
            }
        } finally {
            if (id === requestId) {
                loaded = true;
            }
        }
    }

    onMount(() => {
        if (sectionProps.enabled) {
            load();
        }
    });

    /** setRange(). */
    async function setRange(value: ListboxValue): Promise<void> {
        range = value;
        rangeLoading = true;
        await load();
        rangeLoading = false;
    }

    // wire:poll.60s="loadData" while live is on; updatedLive() loads at once.
    let timer: ReturnType<typeof setInterval> | null = null;
    function setLive(on: boolean): void {
        live = on;
        if (timer) {
            clearInterval(timer);
            timer = null;
        }
        if (on) {
            load();
            timer = setInterval(load, 60_000);
        }
    }
    onDestroy(() => timer && clearInterval(timer));

    const rangeOptions = [
        { value: '24h', label: 'Last 24 hours' },
        { value: '7d', label: 'Last 7 days' },
        { value: '30d', label: 'Last 30 days' },
    ];
    const approxBadge = 'ml-1.5 inline-flex items-center rounded-full bg-amber-100 px-1.5 py-0.5 text-[9px] font-medium tracking-wide text-amber-700 uppercase dark:bg-amber-500/10 dark:text-amber-400';
    const tile = 'flex flex-col bg-[var(--coollabs-base)] px-4 py-3';
    const tileLabel = 'text-[11px] font-medium tracking-wide text-neutral-500 uppercase dark:text-fg-dim';
    const tileValue = 'mt-1 text-xl font-semibold text-black tabular-nums dark:text-fg';
</script>

<div class="flex flex-col gap-6">
    {#if !sectionProps.enabled}
        <SettingsSection id="analytics-section" title="Analytics" helper="Inspect traffic statistics reported by Sentinel.">
            {#snippet actions()}
                {#if sectionProps.urls.server}
                    <AppLink class="button" href={sectionProps.urls.server}>
                        Server analytics
                        <ExternalLink />
                    </AppLink>
                {/if}
            {/snippet}
            <Empty size="sm" title="Traffic analytics is not enabled"
                description="Enable Sentinel traffic analytics for this server to start collecting request analytics." iconName="network" />
        </SettingsSection>
    {:else if !loaded}
        <!-- analytics-placeholder.blade.php -->
        <SettingsSection id="analytics-range-section" title="Analytics">
            {#snippet actions()}
                <Skeleton class="h-8 w-48 rounded-lg" />
            {/snippet}
            <SkeletonTiles count={5} />
        </SettingsSection>
        <SettingsSection id="analytics-requests-section" title="Requests">
            <Skeleton class="h-[220px] w-full rounded-lg" />
        </SettingsSection>
        <SettingsSection id="analytics-status-codes-section" title="Status codes">
            <Skeleton class="h-9 w-full rounded-lg" />
            <div class="mt-3 flex flex-wrap gap-2">
                <Skeleton class="h-4 w-20 rounded-full" />
                <Skeleton class="h-4 w-16 rounded-full" />
                <Skeleton class="h-4 w-16 rounded-full" />
                <Skeleton class="h-4 w-14 rounded-full" />
            </div>
        </SettingsSection>
        <SettingsSection id="analytics-paths-section" title="Top paths" flush>
            <SkeletonTable rows={6} flush />
        </SettingsSection>
        <SettingsSection id="analytics-country-section" title="Locations" flush>
            {#snippet actions()}
                <Skeleton class="h-9 w-36 rounded-lg" />
            {/snippet}
            <div class="grid grid-cols-1 items-start gap-4 p-4 lg:grid-cols-[2fr_3fr]">
                <div class="flex items-center justify-center">
                    <Skeleton class="aspect-square w-full max-w-[320px] rounded-full" />
                </div>
                <SkeletonTable rows={7} flush />
            </div>
        </SettingsSection>
        <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
            <SettingsSection id="analytics-device-section" title="Requests by device type">
                <div class="flex items-center justify-center py-4">
                    <Skeleton class="size-40 rounded-full" />
                </div>
            </SettingsSection>
            <SettingsSection id="analytics-protocol-section" title="Top HTTP versions">
                <SkeletonTable rows={5} />
            </SettingsSection>
        </div>
    {:else if !data}
        <SettingsSection id="analytics-section" title="Analytics" helper="Inspect traffic statistics reported by Sentinel.">
            <Empty size="sm" title="No analytics data yet"
                description="We could not load traffic analytics for the selected range. Try a different range or check back shortly." iconName="network" />
        </SettingsSection>
    {:else}
        <SettingsSection id="analytics-range-section" title="Analytics" helper="Inspect traffic statistics reported by Sentinel.">
            {#snippet actions()}
                <div class="flex items-center gap-2">
                    <div class={['relative w-full transition-opacity sm:w-44', rangeLoading && 'pointer-events-none opacity-60']}>
                        <Listbox id="range" options={rangeOptions} value={range} onchange={setRange} />
                        {#if rangeLoading}
                            <div class="absolute inset-0 flex items-center justify-center rounded-lg bg-white/70 dark:bg-base/70">
                                <Loading compact />
                            </div>
                        {/if}
                    </div>
                    <LiveToggle bind:live storageKey="traffic-live" title="Turn live refresh on or off (updates every 60 seconds)" onchange={setLive} />
                </div>
            {/snippet}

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
                            <span title="Summed across services; visitors of more than one service may be double-counted." class={approxBadge}>~ approximate</span>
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
                            <span title="Highest p95 latency across services; not a true merged percentile." class={approxBadge}>~ approximate</span>
                        {/if}
                    </span>
                    <span class={tileValue}>{data.overview.latency}</span>
                    <div class="mt-auto pt-3">
                        <Sparkline id="{chartId}-spark-latency" values={data.chart.latencySpark} categories={data.chart.sparkCategories} colorVar="--chart-status-4xx" label="p95 latency" format="ms" />
                    </div>
                </div>
            </div>
        </SettingsSection>

        <SettingsSection id="analytics-requests-section" title="Requests" flush helper="Total request volume over time for the selected range.">
            <RequestsChart {chartId} payload={data.chart} hasData={data.hasRequestSeries} />
        </SettingsSection>

        <SettingsSection id="analytics-status-codes-section" title="Status codes" helper="Share of responses by HTTP status class for the selected range.">
            <StatusCodes statusCodes={data.statusCodes} />
        </SettingsSection>

        <SettingsSection id="analytics-paths-section" title="Top paths" helper="Most requested paths for the selected range." flush>
            <PathsList paths={data.topPaths} />
        </SettingsSection>

        <Geo {chartId} geo={data.geo} />

        <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
            <SettingsSection id="analytics-device-section" title="Requests by device type" helper="Share of requests by client device class for the selected range.">
                {#if data.hasDeviceData}
                    <DeviceChart {chartId} labels={data.chart.deviceLabels} series={data.chart.deviceSeries} />
                {:else}
                    <Empty size="sm" title="No device data" description="No device data for the selected range." iconName="network" />
                {/if}
            </SettingsSection>
            {#each data.breakdowns.slice(0, 1) as breakdown (breakdown.dimension)}
                <BreakdownSection {breakdown} />
            {/each}
        </div>

        <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
            {#each data.breakdowns.slice(1, 3) as breakdown (breakdown.dimension)}
                <BreakdownSection {breakdown} />
            {/each}
        </div>

        <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
            {#each data.breakdowns.slice(3).filter((breakdown) => breakdown.dimension !== 'useragent') as breakdown (breakdown.dimension)}
                <BreakdownSection {breakdown} />
            {/each}
        </div>

        {#each data.breakdowns.filter((breakdown) => breakdown.dimension === 'useragent') as breakdown (breakdown.dimension)}
            <BreakdownSection {breakdown} />
        {/each}
    {/if}
</div>
