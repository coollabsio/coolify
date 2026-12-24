<script lang="ts">
    // livewire/node/metrics.blade.php (Livewire\Node\Metrics). The charts load their series from `urls.data` at once, on
    // a new time range, and every 5 s (ranges up to one hour) or 60 s while live refresh is on.
    import { router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import LiveToggle from '@/components/analytics/LiveToggle.svelte';
    import NodeLayout from '@/components/cluster/NodeLayout.svelte';
    import type { NodeLayoutData } from '@/components/cluster/types';
    import { nodeAction } from '@/components/node/action';
    import HostMetricCharts, { type HostMetrics } from '@/components/node/HostMetricCharts.svelte';
    import { requestJson } from '@/components/server/api';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';

    let { nodeLayout, canUpdate, metricsEnabled, urls }: {
        nodeLayout: NodeLayoutData;
        canUpdate: boolean;
        metricsEnabled: boolean;
        urls: { toggle: string; data: string };
    } = $props();

    let toggling = $state(false);
    let interval = $state(5);
    let live = $state(true);
    let data = $state.raw<HostMetrics | null>(null);
    /** pollSeconds(). */
    const pollSeconds = $derived(metricsEnabled && live ? (interval <= 60 ? 5 : 60) : null);

    async function toggleMetrics(): Promise<void> {
        toggling = true;
        const { succeeded } = await nodeAction(urls.toggle);
        toggling = false;
        if (succeeded) {
            // Livewire opens the page again, with the first time range and live refresh on.
            interval = 5;
            live = true;
            data = null;
            router.reload();
        }
    }

    /**
     * The server reads once per refresh period: a throttled poll keeps the shown data, and a throttled first read or
     * range change tries once more when the period ends.
     */
    async function loadData(retryWhenThrottled = true): Promise<void> {
        const requested = interval;
        const next = await requestJson<HostMetrics | { throttled: true; retryAfter: number }>(`${urls.data}?interval=${requested}`);
        if (!next || requested !== interval) {
            return;
        }
        if (!('throttled' in next)) {
            data = next;
        } else if (retryWhenThrottled) {
            setTimeout(() => requested === interval && loadData(false), next.retryAfter * 1000);
        }
    }

    $effect(() => {
        if (metricsEnabled) {
            untrack(() => loadData());
        }
    });

    $effect(() => {
        if (pollSeconds === null) {
            return;
        }
        const timer = setInterval(() => {
            if (document.visibilityState === 'visible') {
                void loadData(false);
            }
        }, pollSeconds * 1000);
        return () => clearInterval(timer);
    });

    /** updatedInterval() and setInterval(). */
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

<NodeLayout {nodeLayout} activeMenu="metrics" bodyClass="application-settings-form flex w-full min-w-0 flex-col gap-6">
    {#if metricsEnabled}
        <SettingsSection title="Metrics" helper="Historical host usage reported by Sentinel.">
            {#snippet actions()}
                <div class="flex items-center gap-2">
                    <!-- updatedLive(): turning live on refreshes at once. -->
                    <LiveToggle bind:live storageKey="node-metrics-live" onchange={(value) => value && loadData(false)} />
                    <Button authDisabled={!canUpdate} disabled={!canUpdate} loading={toggling} onclick={toggleMetrics}>Disable metrics</Button>
                </div>
            {/snippet}
            <div class="mt-4 max-w-xs">
                <Listbox id="interval" label="Time range" value={interval} options={intervalOptions} onchange={changeInterval} />
            </div>
            <p class="mt-3 text-xs leading-5 text-neutral-500 dark:text-fg-dim">
                Ranges up to one hour refresh live every five seconds. Longer ranges load once; turn on live refresh to update them every minute.
            </p>
        </SettingsSection>
        <HostMetricCharts chartId="node" {data} />
    {:else}
        <SettingsSection title="Metrics" helper="Inspect recent CPU and memory usage reported by Sentinel.">
            <Empty size="sm" title="Metrics are disabled" description="Enable metrics to begin collecting CPU and memory history for this server." iconName="dashboard">
                <Button authDisabled={!canUpdate} disabled={!canUpdate} isHighlighted loading={toggling} onclick={toggleMetrics}>Enable metrics</Button>
            </Empty>
        </SettingsSection>
    {/if}
</NodeLayout>
