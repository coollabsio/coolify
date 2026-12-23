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
    import { untrack } from 'svelte';
    import LiveToggle from '@/components/analytics/LiveToggle.svelte';
    import MetricChartCard from '@/components/charts/MetricChartCard.svelte';
    import { formatNumber, formatPercent, formatRate } from '@/components/charts/format';
    import type { ChartSeries, MetricPoint } from '@/components/charts/types';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import { requestJson } from '@/components/server/api';
    import type { ServerLayoutData } from '@/components/server/types';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ExternalLink from '@/components/ui/ExternalLink.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';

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
    // layouts/base.blade.php cpuColor and ramColor.
    const cpuColor = '#1e90ff';
    const ramColor = '#00ced1';

    // svelte-ignore state_referenced_locally
    let form = $state<ServerMetricsForm>({ ...serverForm });
    // svelte-ignore state_referenced_locally
    let snapshot = $state<ServerMetricsForm>({ ...serverForm });
    let saving = $state(false);
    let toggling = $state(false);
    let interval = $state(5);
    let live = $state(true);
    let data = $state<MetricsData | null>(null);

    $effect.pre(() => {
        const next = serverForm;
        untrack(() => {
            form = { ...next };
            snapshot = { ...next };
        });
    });

    const isDirty = (field: keyof ServerMetricsForm): boolean => String(form[field] ?? '') !== String(snapshot[field] ?? '');
    const formDirty = $derived((Object.keys(form) as (keyof ServerMetricsForm)[]).some(isDirty));
    /** Livewire Charts::pollSeconds(). */
    const pollSeconds = $derived(live ? (interval <= 60 ? 5 : 60) : null);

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
        snapshot = sent;
        saving = true;
        return post(urls.save, sent, () => (saving = false));
    }

    function toggleMetrics(): Promise<void> {
        toggling = true;
        return post(urls.toggle, {}, () => (toggling = false));
    }

    /**
     * Livewire Charts::loadData(). The server reads once per refresh period (Livewire pollData()): a throttled poll
     * keeps the shown data, and a throttled first read or range change tries once more when the period ends.
     */
    async function loadData(retryWhenThrottled = true): Promise<void> {
        const requested = interval;
        const next = await requestJson<MetricsData | { throttled: true; retryAfter: number }>(`${urls.data}?interval=${requested}`);
        if (next && 'throttled' in next) {
            if (retryWhenThrottled) {
                setTimeout(() => requested === interval && loadData(false), next.retryAfter * 1000);
            }
            return;
        }
        if (next) {
            data = next;
        }
    }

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

    // x-init="$wire.loadData()".
    $effect(() => {
        if (metricsEnabled) {
            untrack(() => loadData());
        }
    });

    // wire:poll.{pollSeconds}s="pollData".
    $effect(() => {
        const seconds = pollSeconds;
        if (!metricsEnabled || seconds === null) {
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

<ServerLayout {serverLayout} activeMenu="metrics">
    <div class="application-settings-form flex w-full flex-col gap-6">
        {#if metricsEnabled}
            <form onsubmit={(event) => { event.preventDefault(); save(); }} class="contents">
                <UnsavedBar dirty={formDirty} {saving} onsave={save} />

                <SettingsSection id="server-metrics-overview-section" title="Metrics" helper="Inspect recent CPU and memory usage reported by Sentinel.">
                    {#snippet actions()}
                        <div class="flex items-center gap-2">
                            <!-- Livewire updatedLive(): turning live on refreshes at once. -->
                            <LiveToggle bind:live storageKey="server-metrics-live" onchange={(value) => value && loadData()} />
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
                        <Listbox id="interval" label="Time range" value={interval} options={intervalOptions} onchange={changeInterval} />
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
