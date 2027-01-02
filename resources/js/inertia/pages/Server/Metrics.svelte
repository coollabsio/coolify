<script lang="ts" module>
    /** The fields of UpdateServerMetricsSettings::RULES (the Livewire properties of Livewire\Server\Charts). */
    export type ServerMetricsForm = {
        sentinelMetricsRefreshRateSeconds: number | string | null;
        sentinelMetricsHistoryDays: number | string | null;
        sentinelPushIntervalSeconds: number | string | null;
    };
</script>

<script lang="ts">
    // livewire/server/charts.blade.php (Livewire\Server\Charts). The settings form and the metrics toggle post to the
    // server, which answers with the page. The charts load their series from `urls.data` at once, on a new time range,
    // and every 5 s (ranges up to one hour) or 60 s while live refresh is on.
    import { router } from '@inertiajs/svelte';
    import LiveToggle from '@/components/analytics/LiveToggle.svelte';
    import MetricChartCard from '@/components/charts/MetricChartCard.svelte';
    import { formatNumber, formatPercent, formatRate } from '@/components/charts/format';
    import { cpuColor, intervalOptions, metricsLoader, ramColor } from '@/components/charts/metricsLoader.svelte';
    import type { ChartSeries, MetricPoint } from '@/components/charts/types';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ExternalLink from '@/components/ui/ExternalLink.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { formState } from '@/lib/formState.svelte';
    import { onPropReload } from '@/lib/propReload';

    type MetricsData = {
        cpuSeries: MetricPoint[] | null;
        memorySeries: MetricPoint[] | null;
        diskSeries: MetricPoint[] | null;
        loadSeries: MetricPoint[] | null;
        networkRxSeries: MetricPoint[] | null;
        networkTxSeries: MetricPoint[] | null;
    };

    let { serverLayout, metricsEnabled, sentinelUnavailableReason, canUpdate, form: serverForm, urls }: {
        serverLayout: ServerLayoutData;
        metricsEnabled: boolean;
        sentinelUnavailableReason: string | null;
        canUpdate: boolean;
        form: ServerMetricsForm;
        urls: { save: string; toggle: string; data: string; sentinel: string };
    } = $props();

    const chartId = 'server';

    const { form, isDirty, isFormDirty, load, markSaved } = formState(() => serverForm);
    let saving = $state(false);
    let toggling = $state(false);
    let data = $state<MetricsData | null>(null);

    onPropReload('form', () => load());

    function post(url: string, payload: Record<string, string | number | null>, done: () => void): Promise<void> {
        return new Promise((resolve) => {
            router.post(url, payload, {
                preserveScroll: true,
                preserveState: true,
                onFinish: () => {
                    done();
                    resolve();
                },
            });
        });
    }

    function save(): Promise<void> {
        const sent = { ...form };
        markSaved();
        saving = true;
        return post(urls.save, sent, () => (saving = false));
    }

    function toggleMetrics(): Promise<void> {
        toggling = true;
        return post(urls.toggle, {}, () => (toggling = false));
    }

    const metrics = metricsLoader<MetricsData>(() => metricsEnabled, (interval) => `${urls.data}?interval=${interval}`, (next) => (data = next));

    const series = $derived.by(() => {
        if (!data) {
            return null;
        }
        return {
            cpu: [{ name: 'CPU', color: cpuColor, data: data.cpuSeries }],
            memory: [{ name: 'Memory', color: ramColor, data: data.memorySeries }],
            network: [
                { name: 'RX', color: '#10b981', data: data.networkRxSeries ?? [] },
                { name: 'TX', color: '#f59e0b', data: data.networkTxSeries ?? [] },
            ],
            load: [{ name: 'Load', color: '#14b8a6', data: data.loadSeries ?? [] }],
            disk: [{ name: 'Disk', color: '#ef4444', data: data.diskSeries ?? [] }],
        } satisfies Record<string, ChartSeries[]>;
    });
</script>

<ServerLayout {serverLayout} activeMenu="metrics">
    <div class="application-settings-form flex w-full flex-col gap-6">
        {#if metricsEnabled}
            <form onsubmit={(event) => { event.preventDefault(); save(); }} class="contents">
                <UnsavedBar dirty={isFormDirty()} {saving} onsave={save} />

                <SettingsSection id="server-metrics-overview-section" title="Metrics" helper="Inspect recent CPU and memory usage reported by Sentinel.">
                    {#snippet actions()}
                        <div class="flex items-center gap-2">
                            <LiveToggle bind:live={metrics.live} storageKey="server-metrics-live" onchange={metrics.onLiveChange} />
                            <Button authDisabled={!canUpdate} disabled={!canUpdate} loading={toggling} onclick={toggleMetrics}>
                                Disable metrics
                            </Button>
                        </div>
                    {/snippet}

                    <div class="grid gap-4 lg:grid-cols-3">
                        <Input type="number" min="1" id="sentinelMetricsRefreshRateSeconds" label="Collection rate" required disabled={!canUpdate}
                            helper="Seconds between metric samples."
                            bind:value={form.sentinelMetricsRefreshRateSeconds} dirty={isDirty('sentinelMetricsRefreshRateSeconds')} />
                        <Input type="number" min="1" id="sentinelMetricsHistoryDays" label="History retention" required disabled={!canUpdate}
                            helper="Days of CPU and memory history to retain."
                            bind:value={form.sentinelMetricsHistoryDays} dirty={isDirty('sentinelMetricsHistoryDays')} />
                        <Input type="number" min="10" id="sentinelPushIntervalSeconds" label="Push interval" required disabled={!canUpdate}
                            helper="Seconds between health reports sent to Coolify."
                            bind:value={form.sentinelPushIntervalSeconds} dirty={isDirty('sentinelPushIntervalSeconds')} />
                    </div>

                    <div class="mt-4 max-w-xs">
                        <Listbox id="interval" label="Time range" value={metrics.interval} options={intervalOptions} onchange={metrics.changeInterval} />
                    </div>
                    <p class="mt-3 text-xs leading-5 text-neutral-500 dark:text-fg-dim">
                        Ranges up to one hour refresh live every five seconds. Longer ranges load once; turn on live refresh to update them every minute.
                    </p>
                </SettingsSection>
            </form>

            <!-- CPU is the primary signal, so it spans full width; the other four charts fall into a 2x2 below. -->
            <div class="grid gap-6 lg:grid-cols-2">
                <MetricChartCard id="server-cpu-metrics-section" title="CPU usage" class="lg:col-span-2"
                    helper="Average usage of all CPU cores on this server. 100% means that all cores are fully busy. For example, on a server with 8 cores, one fully busy core shows as 12.5%."
                    chartId="{chartId}-cpu" series={series?.cpu ?? null} legend={[{ name: 'CPU', color: cpuColor, data: null }]}
                    formatter={formatPercent} loadingText="Loading CPU metrics…" noDataText="No CPU metrics available" group="{chartId}-metrics" />
                <MetricChartCard id="server-memory-metrics-section" title="Memory usage"
                    helper="Percentage of physical memory currently used by this server."
                    chartId="{chartId}-memory" series={series?.memory ?? null} legend={[{ name: 'Memory', color: ramColor, data: null }]}
                    formatter={formatPercent} loadingText="Loading memory metrics…" noDataText="No memory metrics available" group="{chartId}-metrics" />
                <MetricChartCard id="server-network-metrics-section" title="Network throughput"
                    helper="Receive and transmit rate across the server's network interfaces."
                    chartId="{chartId}-network" series={series?.network ?? null} legend={[]}
                    formatter={formatRate} loadingText="Loading network metrics…" noDataText="No network metrics available" group="{chartId}-metrics" />
                <MetricChartCard id="server-load-metrics-section" title="Load average"
                    helper="One minute load average reported by the server."
                    chartId="{chartId}-load" series={series?.load ?? null} legend={[]}
                    formatter={formatNumber} loadingText="Loading load metrics…" noDataText="No load metrics available" group="{chartId}-metrics" />
                <MetricChartCard id="server-disk-metrics-section" title="Disk usage"
                    helper="Percentage of the root filesystem used by this server."
                    chartId="{chartId}-disk" series={series?.disk ?? null} legend={[]}
                    formatter={formatPercent} loadingText="Loading disk metrics…" noDataText="No disk metrics available" group="{chartId}-metrics" />
            </div>
        {:else if !sentinelUnavailableReason}
            <SettingsSection id="server-metrics-overview-section" title="Metrics" helper="Inspect recent CPU and memory usage reported by Sentinel.">
                <Empty size="sm" title="Metrics are disabled" description="Enable metrics to begin collecting CPU and memory history for this server." iconName="dashboard">
                    <Button authDisabled={!canUpdate} disabled={!canUpdate} isHighlighted loading={toggling} onclick={toggleMetrics}>
                        Enable metrics
                    </Button>
                </Empty>
            </SettingsSection>
        {:else}
            <SettingsSection id="server-metrics-overview-section" title="Metrics" helper="Inspect recent CPU and memory usage reported by Sentinel.">
                <Empty size="sm" title="Metrics unavailable" description={sentinelUnavailableReason} iconName="dashboard">
                    <AppLink class="button" href={urls.sentinel}>
                        View Sentinel
                        <ExternalLink />
                    </AppLink>
                </Empty>
            </SettingsSection>
        {/if}
    </div>
</ServerLayout>
