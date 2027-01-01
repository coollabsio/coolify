<script lang="ts" module>
    import type { MetricPoint } from '@/components/charts/types';

    /** App\Actions\Server\LoadServerMetrics. */
    export type HostMetrics = {
        cpuSeries: MetricPoint[] | null;
        memorySeries: MetricPoint[] | null;
        diskSeries: MetricPoint[] | null;
        loadSeries: MetricPoint[] | null;
        networkRxSeries: MetricPoint[] | null;
        networkTxSeries: MetricPoint[] | null;
    };
</script>

<script lang="ts">
    // livewire/server/partials/metrics-charts.blade.php: the charts of the host usage. CPU is the primary signal, so it
    // spans the full width; the other four charts fall into a 2x2 below.
    import MetricChartCard from '@/components/charts/MetricChartCard.svelte';
    import { formatNumber, formatRate } from '@/components/charts/format';

    let { chartId, data }: { chartId: string; data: HostMetrics | null } = $props();

    // layouts/base.blade.php cpuColor and ramColor.
    const cpu = { name: 'CPU', color: '#1e90ff' };
    const memory = { name: 'Memory', color: '#00ced1' };
</script>

<div class="grid gap-6 lg:grid-cols-2">
    <MetricChartCard id="server-cpu-metrics-section" title="CPU usage" class="lg:col-span-2"
        helper="Average usage of all CPU cores on this server. 100% means that all cores are fully busy. For example, on a server with 8 cores, one fully busy core shows as 12.5%."
        chartId="{chartId}-cpu" series={data && [{ ...cpu, data: data.cpuSeries }]} legend={[{ ...cpu, data: null }]}
        loadingText="Loading CPU metrics…" noDataText="No CPU metrics available" group="{chartId}-metrics" />
    <MetricChartCard id="server-memory-metrics-section" title="Memory usage" helper="Percentage of physical memory currently used by this server."
        chartId="{chartId}-memory" series={data && [{ ...memory, data: data.memorySeries }]} legend={[{ ...memory, data: null }]}
        loadingText="Loading memory metrics…" noDataText="No memory metrics available" group="{chartId}-metrics" />
    <MetricChartCard id="server-network-metrics-section" title="Network throughput" helper="Receive and transmit rate across the server's network interfaces."
        chartId="{chartId}-network" series={data && [
            { name: 'RX', color: '#10b981', data: data.networkRxSeries ?? [] },
            { name: 'TX', color: '#f59e0b', data: data.networkTxSeries ?? [] },
        ]}
        formatter={formatRate} loadingText="Loading network metrics…" noDataText="No network metrics available" group="{chartId}-metrics" />
    <MetricChartCard id="server-load-metrics-section" title="Load average" helper="One minute load average reported by the server."
        chartId="{chartId}-load" series={data && [{ name: 'Load', color: '#14b8a6', data: data.loadSeries ?? [] }]}
        formatter={formatNumber} loadingText="Loading load metrics…" noDataText="No load metrics available" group="{chartId}-metrics" />
    <MetricChartCard id="server-disk-metrics-section" title="Disk usage" helper="Percentage of the root filesystem used by this server."
        chartId="{chartId}-disk" series={data && [{ name: 'Disk', color: '#ef4444', data: data.diskSeries ?? [] }]}
        loadingText="Loading disk metrics…" noDataText="No disk metrics available" group="{chartId}-metrics" />
</div>
