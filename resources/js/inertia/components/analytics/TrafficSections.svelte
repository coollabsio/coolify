<script lang="ts">
    // The sections under the overview of the traffic analytics; `children` shows between the status codes and the paths.
    import type { Snippet } from 'svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import BreakdownSection from './BreakdownSection.svelte';
    import DeviceChart from './DeviceChart.svelte';
    import Geo from './Geo.svelte';
    import PathsList from './PathsList.svelte';
    import RequestsChart from './RequestsChart.svelte';
    import StatusCodes from './StatusCodes.svelte';
    import type { AnalyticsData } from './types';

    let { data, chartId, children }: { data: AnalyticsData; chartId: string; children?: Snippet } = $props();
</script>

<SettingsSection id="analytics-requests-section" title="Requests" flush helper="Total request volume over time for the selected range.">
    <RequestsChart {chartId} payload={data.chart} hasData={data.hasRequestSeries} />
</SettingsSection>

<SettingsSection id="analytics-status-codes-section" title="Status codes" helper="Share of responses by HTTP status class for the selected range.">
    <StatusCodes statusCodes={data.statusCodes} />
</SettingsSection>

{@render children?.()}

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
