<script lang="ts">
    // livewire/project/shared/metrics.blade.php (Sections\MetricsSection): the CPU and memory charts of an application
    // or a database. The series load from `urls.data` at once, on a new time range, and every 5 s (ranges up to one
    // hour) or 60 s while live refresh is on (Livewire Metrics::pollSeconds()).
    import type { Snippet } from 'svelte';
    import LiveToggle from '@/components/analytics/LiveToggle.svelte';
    import MetricChartCard from '@/components/charts/MetricChartCard.svelte';
    import { formatPercent, type ValueFormatter } from '@/components/charts/format';
    import { cpuColor, intervalOptions, metricsLoader, ramColor } from '@/components/charts/metricsLoader.svelte';
    import type { ChartSeries, MetricPoint } from '@/components/charts/types';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ExternalLink from '@/components/ui/ExternalLink.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import type { SectionResource } from '../section';

    let { sectionProps, helper = 'Inspect recent CPU and memory usage reported by Sentinel.', query = {}, target }: {
        resource: SectionResource;
        sectionProps: {
            state: 'disabled' | 'stopped' | 'running';
            urls: { serverMetrics: string; data: string };
        };
        helper?: string;
        /** Sent with every read: the replica of a cluster application (sections/ClusterMetrics.svelte). */
        query?: Record<string, string>;
        /** A listbox before the time range (sections/ClusterMetrics.svelte). */
        target?: Snippet;
    } = $props();

    const chartId = 'metrics';
    const formatMemory: ValueFormatter = (value) => (value >= 1024 ? `${Number((value / 1024).toFixed(1))} GB` : `${Math.round(value)} MB`);

    let data = $state<{ cpu: MetricPoint[] | null; memory: MetricPoint[] | null } | null>(null);
    // Docker Compose applications (Livewire $containers, $containersLoaded, $container): the running containers.
    let containerOptions = $state<{ value: string; label: string }[]>([]);
    let containersLoaded = $state(false);
    let container = $state<string | null>(null);

    const running = $derived(sectionProps.state === 'running');

    const series = $derived.by(() => {
        if (!data) {
            return null;
        }
        return {
            cpu: [{ name: 'CPU', color: cpuColor, data: data.cpu }],
            memory: [{ name: 'Memory', color: ramColor, data: data.memory }],
        } satisfies Record<string, ChartSeries[]>;
    });

    type Series = { cpu?: MetricPoint[] | null; memory?: MetricPoint[] | null; containers?: { value: string; label: string }[]; container?: string | null };

    const metrics = metricsLoader<Series>(
        () => running,
        (interval) => {
            const search = new URLSearchParams({ ...query, interval: String(interval) });
            if (container !== null) {
                search.set('container', container);
            }

            return `${sectionProps.urls.data}?${search}`;
        },
        (next) => {
            if (next.containers !== undefined) {
                containerOptions = next.containers;
                containersLoaded = true;
                container = next.container ?? container;
            }
            if (next.cpu !== undefined || next.memory !== undefined) {
                data = { cpu: next.cpu ?? null, memory: next.memory ?? null };
            }
        },
    );

    function changeContainer(value: unknown): Promise<void> {
        container = String(value);
        return metrics.load();
    }
</script>

<div class="flex flex-col gap-6">
    {#if sectionProps.state === 'disabled'}
        <SettingsSection id="metrics-overview-section" title="Metrics" helper="Inspect CPU and memory usage for this application.">
            {#snippet actions()}
                <AppLink class="button" href={sectionProps.urls.serverMetrics}>
                    Server metrics
                    <ExternalLink />
                </AppLink>
            {/snippet}
            <Empty size="sm" title="Metrics are not enabled" description="Enable metrics for this server before collecting application usage data." iconName="dashboard" />
        </SettingsSection>
    {:else if sectionProps.state === 'stopped'}
        <SettingsSection id="metrics-overview-section" title="Metrics" helper="Inspect CPU and memory usage for this application.">
            {#snippet actions()}
                <StatusBadge status="Not running" type="neutral" />
            {/snippet}
            <Empty size="sm" title="Container is not running" description="Start the application to begin collecting CPU and memory metrics." iconName="dashboard" />
        </SettingsSection>
    {:else}
        <SettingsSection id="metrics-overview-section" title="Metrics" {helper}>
            {#snippet actions()}
                <LiveToggle bind:live={metrics.live} storageKey="resource-metrics-live" onchange={metrics.onLiveChange} />
            {/snippet}
            {#if target}
                <div class="grid max-w-2xl gap-4 sm:grid-cols-2">
                    {@render target()}
                    <Listbox id="interval" label="Time range" value={metrics.interval} options={intervalOptions} onchange={metrics.changeInterval} />
                </div>
            {:else}
            <div class="flex flex-wrap gap-4">
                {#if containerOptions.length > 1}
                    <div class="w-full max-w-xs">
                        <Listbox id="container" label="Service" value={container} options={containerOptions} onchange={changeContainer} />
                    </div>
                {/if}
                <div class="w-full max-w-xs">
                    <Listbox id="interval" label="Time range" value={metrics.interval} options={intervalOptions} onchange={metrics.changeInterval} />
                </div>
            </div>
            {/if}
            {#if containersLoaded && containerOptions.length === 0}
                <p class="mt-3 text-xs leading-5 text-amber-700 dark:text-warning">
                    No containers of this application are running right now. Live refresh picks them up again once they start.
                </p>
            {/if}
            <p class="mt-3 text-xs leading-5 text-neutral-500 dark:text-fg-dim">
                Ranges up to one hour refresh live every five seconds. Longer ranges load once; turn on live refresh to update them every minute.
            </p>
        </SettingsSection>

        <MetricChartCard id="cpu-metrics-section" title="CPU usage"
            helper="CPU usage of the container, as in docker stats. 100% means one CPU core is fully busy, so a container that uses more than one core can go above 100%. The maximum is the number of cores × 100%."
            chartId="{chartId}-cpu" series={series?.cpu ?? null}
            formatter={formatPercent} loadingText="Loading CPU metrics…" noDataText="No CPU metrics available" group={chartId} />
        <MetricChartCard id="memory-metrics-section" title="Memory usage"
            helper="Memory consumed by the application container, measured in megabytes."
            chartId="{chartId}-memory" series={series?.memory ?? null}
            formatter={formatMemory} loadingText="Loading memory metrics…" noDataText="No memory metrics available" group={chartId} />
    {/if}
</div>
