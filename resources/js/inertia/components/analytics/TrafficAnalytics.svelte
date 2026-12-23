<script lang="ts">
    // livewire/analytics.blade.php (Livewire\Analytics): the filters, the nudge, and the traffic cards. Reusable:
    // the Analytics page shows every traffic-enabled server of the team; a server page passes scopedServerUuid.
    // Props:
    //   state             Web\Fleet\AnalyticsController::state() (the deferred `analytics` prop of the page).
    //   dataUrl           route('analytics.data'): answers state() as JSON for the range, server, app (and scoped)
    //                     query; a filter change and the live refresh (every 60 s) load it.
    //   scopedServerUuid  the server of a server Analytics page: no title, server filter, or nudge; the data
    //                     endpoint also checks `view` on that server.
    //   updateUrl         keeps ?range=&server=&app= of the address bar in sync (Livewire #[Url]); default true.
    import { router } from '@inertiajs/svelte';
    import { onDestroy } from 'svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { toast } from '@/lib/toast';
    import AppsList from './AppsList.svelte';
    import BreakdownSection from './BreakdownSection.svelte';
    import DeviceChart from './DeviceChart.svelte';
    import Geo from './Geo.svelte';
    import HostsList from './HostsList.svelte';
    import LiveToggle from './LiveToggle.svelte';
    import PathsList from './PathsList.svelte';
    import RequestsChart from './RequestsChart.svelte';
    import Sparkline from './Sparkline.svelte';
    import StatusCodes from './StatusCodes.svelte';
    import type { AnalyticsState } from './types';

    let { state: initial, dataUrl, scopedServerUuid = null, updateUrl = true }: {
        state: AnalyticsState;
        dataUrl: string;
        scopedServerUuid?: string | null;
        updateUrl?: boolean;
    } = $props();

    // svelte-ignore state_referenced_locally (the deferred prop loads once; later data comes from dataUrl)
    let current = $state(initial);
    let loading = $state<'serverUuid' | 'appUuid' | 'range' | null>(null);
    let live = $state(false);
    // svelte-ignore state_referenced_locally
    let serverValue = $state<ListboxValue>(initial.serverUuid);
    // svelte-ignore state_referenced_locally
    let appValue = $state<ListboxValue>(initial.appUuid);
    // svelte-ignore state_referenced_locally
    let rangeValue = $state<ListboxValue>(initial.range);
    // The nudge stays hidden after a dismiss, per set of servers.
    let dismissed = $state(false);
    $effect(() => {
        dismissed = current.nudge !== null && localStorage.getItem(`traffic-nudge-${current.nudge.key}`) === '1';
    });

    const data = $derived(current.data);
    const chartId = $derived(current.chartId);

    async function load(filters: { range: string; server: string; app: string }, field: typeof loading = null): Promise<void> {
        loading = field;
        const query = new URLSearchParams({ range: filters.range, server: filters.server, app: filters.app });
        if (scopedServerUuid !== null) {
            query.set('scoped', scopedServerUuid);
        }
        try {
            const response = await fetch(`${dataUrl}?${query}`, { headers: { Accept: 'application/json', 'X-Requested-With': 'XMLHttpRequest' }, credentials: 'same-origin' });
            if (!response.ok) {
                throw new Error(String(response.status));
            }
            const next = (await response.json()) as AnalyticsState;
            current = next;
            serverValue = next.serverUuid;
            appValue = next.appUuid;
            rangeValue = next.range;
            if (updateUrl) {
                const url = new URL(window.location.href);
                for (const [key, value] of [['range', next.range], ['server', next.serverUuid], ['app', next.appUuid]]) {
                    if (value === '' || (key === 'range' && value === '24h')) {
                        url.searchParams.delete(key);
                    } else {
                        url.searchParams.set(key, value);
                    }
                }
                router.replace({ url: url.pathname + url.search, preserveScroll: true, preserveState: true });
            }
        } catch {
            toast('error', 'Error', 'Could not load the analytics. Reload the page and try again.');
        } finally {
            loading = null;
        }
    }

    const filters = () => ({ range: current.range, server: current.serverUuid, app: current.appUuid });

    // wire:poll.60s="loadData" while live is on.
    let timer: ReturnType<typeof setInterval> | null = null;
    function setLive(on: boolean): void {
        live = on;
        if (timer) {
            clearInterval(timer);
            timer = null;
        }
        if (on) {
            load(filters());
            timer = setInterval(() => load(filters()), 60_000);
        }
    }
    onDestroy(() => timer && clearInterval(timer));

    const rangeOptions = [
        { value: '24h', label: 'Last 24 hours' },
        { value: '7d', label: 'Last 7 days' },
        { value: '30d', label: 'Last 30 days' },
    ];
    const serverOptions = $derived([{ value: '', label: 'All servers' }, ...current.serverOptions]);
    const appOptions = $derived([{ value: '', label: 'All resources' }, ...current.appOptions]);
    const approxBadge = 'ml-1.5 inline-flex items-center rounded-full bg-amber-100 px-1.5 py-0.5 text-[9px] font-medium tracking-wide text-amber-700 uppercase dark:bg-amber-500/10 dark:text-amber-400';
    const tile = 'flex flex-col bg-[var(--coollabs-base)] px-4 py-3';
    const tileLabel = 'text-[11px] font-medium tracking-wide text-neutral-500 uppercase dark:text-fg-dim';
    const tileValue = 'mt-1 text-xl font-semibold text-black tabular-nums dark:text-fg';
</script>

{#snippet loadingOverlay(field: string)}
    {#if loading === field}
        <div class="absolute inset-0 flex items-center justify-center rounded-lg bg-white/70 dark:bg-base/70">
            <Loading compact />
        </div>
    {/if}
{/snippet}

<div class="flex w-full min-w-0 flex-col gap-6">
    <div class="flex flex-col gap-4">
        {#if scopedServerUuid === null}
            <div class="min-w-0">
                <h1 class="min-w-0 text-[24px]! leading-7! font-semibold! tracking-tight!">Analytics</h1>
                <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                    Request traffic across every application and server, reported by Sentinel.
                </p>
            </div>
        {/if}

        {#if current.hasServers && data}
            <div class="flex flex-wrap items-center gap-2">
                {#if scopedServerUuid === null}
                    <div class={['relative w-full transition-opacity sm:w-52', loading === 'serverUuid' && 'pointer-events-none opacity-60']}>
                        <Listbox id="serverUuid" options={serverOptions} placeholder="All servers" bind:value={serverValue}
                            onchange={(value) => load({ ...filters(), server: String(value ?? '') }, 'serverUuid')} />
                        {@render loadingOverlay('serverUuid')}
                    </div>
                {/if}
                {#key current.serverUuid}
                    <div class={['relative w-full transition-opacity sm:w-52', loading === 'appUuid' && 'pointer-events-none opacity-60']}>
                        <Listbox id="appUuid" options={appOptions} placeholder="All resources" bind:value={appValue}
                            onchange={(value) => load({ ...filters(), app: String(value ?? '') }, 'appUuid')} />
                        {@render loadingOverlay('appUuid')}
                    </div>
                {/key}

                <div class="flex w-full items-center gap-2 sm:ml-auto sm:w-auto">
                    <div class={['relative w-full transition-opacity sm:w-44', loading === 'range' && 'pointer-events-none opacity-60']}>
                        <Listbox id="range" options={rangeOptions} bind:value={rangeValue}
                            onchange={(value) => load({ ...filters(), range: String(value ?? '24h') }, 'range')} />
                        {@render loadingOverlay('range')}
                    </div>
                    <LiveToggle bind:live storageKey="traffic-live" title="Turn live refresh on or off (updates every 60 seconds)" onchange={setLive} />
                </div>
            </div>
        {/if}
    </div>

    {#if scopedServerUuid === null && current.nudge && !dismissed}
        <div class="flex items-start gap-3 rounded-xl border border-neutral-200 bg-white px-4 py-3 shadow-sm dark:border-white/[0.08] dark:bg-white/[0.025]">
            <div class="min-w-0 flex-1">
                <p class="text-[12px] font-semibold text-black dark:text-fg">
                    {current.nudge.count === 1 ? '1 server can start collecting traffic analytics' : `${current.nudge.count} servers can start collecting traffic analytics`}
                </p>
                <p class="mt-0.5 text-[11px] text-neutral-500 dark:text-fg-dim">
                    Enabling regenerates the proxy config and restarts the proxy + Sentinel (a brief blip).
                    Works with Traefik &amp; Caddy.
                </p>
            </div>
            <div class="flex shrink-0 items-center gap-2">
                <AppLink class="button" href={current.nudge.url}>
                    {current.nudge.count === 1 ? `Set up on ${current.nudge.name}` : 'View servers'}
                </AppLink>
                <button type="button" title="Dismiss"
                    onclick={() => { dismissed = true; localStorage.setItem(`traffic-nudge-${current.nudge?.key}`, '1'); }}
                    class="flex h-6 w-6 items-center justify-center rounded-md text-neutral-400 transition-colors hover:text-black dark:text-fg-faint dark:hover:text-fg">
                    <svg class="h-3.5 w-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
                        <path stroke-linecap="round" stroke-linejoin="round" d="M6 6l12 12M6 18L18 6" />
                    </svg>
                </button>
            </div>
        </div>
    {/if}

    {#if !current.hasServers}
        {#if scopedServerUuid === null}
            <Empty size="sm" title="Traffic analytics is not enabled" description="Enable traffic analytics on a server to see request analytics here." iconName="analytics">
                <AppLink class="button" href={current.serverIndexUrl}>View servers</AppLink>
            </Empty>
        {/if}
    {:else if !data}
        <Empty size="sm" title="No analytics data yet"
            description="We could not load traffic analytics for the selected filters and range. Try a different range or check back shortly."
            iconName="analytics" />
    {:else}
        <SettingsSection id="analytics-overview-section" title="Overview" helper="Aggregate request volume for the selected filters and range.">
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
                            <span title="Summed across servers or services; visitors seen on more than one may be double-counted." class={approxBadge}>~ approximate</span>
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
                            <span title="Highest p95 latency across servers or services; not a true merged percentile." class={approxBadge}>~ approximate</span>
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

        <div class={['grid grid-cols-1 gap-6', current.appUuid === '' && 'lg:grid-cols-2']}>
            {#if current.appUuid === ''}
                <SettingsSection id="analytics-hosts-section" title="Top hosts" helper="Served hostnames ranked by request volume." flush>
                    <HostsList hosts={data.topHosts} />
                </SettingsSection>
                <SettingsSection id="analytics-apps-section" title="Top applications" helper="Applications and services ranked by request volume. Open one for its analytics." flush>
                    <AppsList apps={data.topApps} />
                </SettingsSection>
            {/if}
        </div>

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
