<script lang="ts">
    // livewire/project/application/analytics.blade.php (Livewire Project\{Application,Service}\Analytics,
    // Sections\AnalyticsSection): the traffic of one application or service. Like the lazy Livewire component, the
    // skeleton (analytics-placeholder.blade.php) shows until the traffic loads from `urls.data`; a new range and the
    // live refresh (every 60 s) load it again.
    import { onMount } from 'svelte';
    import LiveToggle from '@/components/analytics/LiveToggle.svelte';
    import { liveRefresh } from '@/components/analytics/live.svelte';
    import SectionsSkeleton from '@/components/analytics/SectionsSkeleton.svelte';
    import TrafficOverview from '@/components/analytics/TrafficOverview.svelte';
    import TrafficSections from '@/components/analytics/TrafficSections.svelte';
    import { rangeOptions, type AnalyticsData } from '@/components/analytics/types';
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
    import { sendJson } from '@/lib/http';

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
    let requestId = 0;

    const chartId = $derived(sectionProps.chartId);

    /** ResourceTrafficAnalytics::loadData(). */
    async function load(): Promise<void> {
        const id = ++requestId;
        const { ok, body } = await sendJson<Answer>(`${sectionProps.urls.data}?range=${encodeURIComponent(String(range ?? '24h'))}`);
        if (id !== requestId) {
            return;
        }
        loaded = true;
        if (!ok || !body) {
            toast('error', 'Error', 'Could not load the analytics. Reload the page and try again.');
            return;
        }
        if (body.error) {
            toast('error', 'Error', body.error);
        }
        data = body.data;
        range = body.range;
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

    const live = liveRefresh(load);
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
        <SectionsSkeleton />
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
                    <LiveToggle bind:live={live.on} storageKey="traffic-live" title="Turn live refresh on or off (updates every 60 seconds)" onchange={live.set} />
                </div>
            {/snippet}

            <TrafficOverview {data} {chartId}
                uniquesNote="Summed across services; visitors of more than one service may be double-counted."
                latencyNote="Highest p95 latency across services; not a true merged percentile." />
        </SettingsSection>

        <TrafficSections {data} {chartId} />
    {/if}
</div>
