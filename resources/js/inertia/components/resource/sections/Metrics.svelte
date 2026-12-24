<script lang="ts">
    // livewire/project/shared/metrics.blade.php (Sections\MetricsSection): the CPU and memory charts of an application
    // or a database. The series load from `urls.data` at once, on a new time range, and every 5 s (ranges up to one
    // hour) or 60 s while live refresh is on (Livewire Metrics::pollSeconds()).
    import { untrack, type Snippet } from 'svelte';
    import LiveToggle from '@/components/analytics/LiveToggle.svelte';
    import MetricChartCard from '@/components/charts/MetricChartCard.svelte';
    import { formatPercent, type ValueFormatter } from '@/components/charts/format';
    import type { ChartSeries, MetricPoint } from '@/components/charts/types';
    import { requestJson } from '@/components/server/api';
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
    // layouts/base.blade.php cpuColor and ramColor.
    const cpuColor = '#1e90ff';
    const ramColor = '#00ced1';
    const formatMemory: ValueFormatter = (value) => (value >= 1024 ? `${Number((value / 1024).toFixed(1))} GB` : `${Math.round(value)} MB`);

    let interval = $state(5);
    let live = $state(true);
    let data = $state<{ cpu: MetricPoint[] | null; memory: MetricPoint[] | null } | null>(null);
    // Docker Compose applications (Livewire $containers, $containersLoaded, $container): the running containers.
    let containerOptions = $state<{ value: string; label: string }[]>([]);
    let containersLoaded = $state(false);
    let container = $state<string | null>(null);

    const running = $derived(sectionProps.state === 'running');
    const pollSeconds = $derived(live ? (interval <= 60 ? 5 : 60) : null);

    const series = $derived.by(() => {
        if (!data) {
            return null;
        }
        return {
            cpu: [{ name: 'CPU', color: cpuColor, data: data.cpu }],
            memory: [{ name: 'Memory', color: ramColor, data: data.memory }],
        } satisfies Record<string, ChartSeries[]>;
    });

    /**
     * Livewire Metrics::loadData(). The server reads once per refresh period (Livewire pollData()): a throttled poll
     * keeps the shown data, and a throttled first read or range change tries once more when the period ends.
     */
    async function loadData(retryWhenThrottled = true): Promise<void> {
        const requested = interval;
        const requestedContainer = container;
        const search = new URLSearchParams({ ...query, interval: String(requested) });
        if (requestedContainer !== null) {
            search.set('container', requestedContainer);
        }
        type Series = { cpu?: MetricPoint[] | null; memory?: MetricPoint[] | null; containers?: { value: string; label: string }[]; container?: string | null };
        const next = await requestJson<Series | { throttled: true; retryAfter: number }>(`${sectionProps.urls.data}?${search}`);
        if (next && 'throttled' in next) {
            if (retryWhenThrottled) {
                setTimeout(() => requested === interval && requestedContainer === container && loadData(false), next.retryAfter * 1000);
            }
            return;
        }
        if (!next) {
            return;
        }
        if (next.containers !== undefined) {
            containerOptions = next.containers;
            containersLoaded = true;
            container = next.container ?? container;
        }
        if (next.cpu !== undefined || next.memory !== undefined) {
            data = { cpu: next.cpu ?? null, memory: next.memory ?? null };
        }
    }

    function changeContainer(value: unknown): Promise<void> {
        container = String(value);
        return loadData();
    }

    // x-init="$wire.loadData()".
    $effect(() => {
        if (running) {
            untrack(() => loadData());
        }
    });

    // wire:poll.{pollSeconds}s="pollData".
    $effect(() => {
        const seconds = pollSeconds;
        if (!running || seconds === null) {
            return;
        }
        const timer = setInterval(() => {
            if (document.visibilityState === 'visible') {
                loadData(false);
            }
        }, seconds * 1000);
        return () => clearInterval(timer);
    });

    /** Livewire updatedInterval() and setInterval(). */
    function changeInterval(value: unknown): Promise<void> {
        interval = Number(value);
        live = interval <= 60;
        return loadData();
    }

    const intervalOptions = [
        { value: 5, label: 'Last 5 minutes' },
        { value: 10, label: 'Last 10 minutes' },
        { value: 30, label: 'Last 30 minutes' },
        { value: 60, label: 'Last hour' },
        { value: 720, label: 'Last 12 hours' },
        { value: 10080, label: 'Last week' },
        { value: 43200, label: 'Last 30 days' },
    ];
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
                <!-- Livewire updatedLive(): turning live on refreshes at once. -->
                <LiveToggle bind:live storageKey="resource-metrics-live" onchange={(value) => value && loadData()} />
            {/snippet}
            {#if target}
                <div class="grid max-w-2xl gap-4 sm:grid-cols-2">
                    {@render target()}
                    <Listbox id="interval" label="Time range" value={interval} options={intervalOptions} onchange={changeInterval} />
                </div>
            {:else}
            <div class="flex flex-wrap gap-4">
                {#if containerOptions.length > 1}
                    <div class="w-full max-w-xs">
                        <Listbox id="container" label="Service" value={container} options={containerOptions} onchange={changeContainer} />
                    </div>
                {/if}
                <div class="w-full max-w-xs">
                    <Listbox id="interval" label="Time range" value={interval} options={intervalOptions} onchange={changeInterval} />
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
