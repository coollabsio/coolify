<script lang="ts">
    // livewire/project/cluster-application/metrics.blade.php (Sections\ClusterMetricsSection): the CPU and memory charts
    // of one replica. A server change opens the page with `?node=`, so the charts start fresh.
    import { router } from '@inertiajs/svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ExternalLink from '@/components/ui/ExternalLink.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import type { SectionResource } from '../section';
    import Metrics from './Metrics.svelte';

    let { resource, sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            state: 'unplaced' | 'disabled' | 'running';
            placement: string;
            placementOptions: { value: string; label: string }[];
            urls: { page: string; serverMetrics: string | null; data: string };
        };
    } = $props();

    const helper = 'Inspect CPU and memory usage of this resource on each of its servers.';

    function changePlacement(value: unknown): void {
        router.visit(sectionProps.urls.page, { data: { node: String(value) } });
    }
</script>

{#snippet server()}
    {#if sectionProps.placementOptions.length > 1}
        <Listbox id="placement" label="Server" value={sectionProps.placement} options={sectionProps.placementOptions} onchange={changePlacement} />
    {/if}
{/snippet}

{#if sectionProps.state === 'running'}
    {#key sectionProps.placement}
        <Metrics {resource} sectionProps={{ state: 'running', urls: { serverMetrics: sectionProps.urls.serverMetrics ?? '', data: sectionProps.urls.data } }}
            helper="Inspect recent CPU and memory usage reported by Sentinel. During a deploy, the old and the new container both report usage."
            query={{ placement: sectionProps.placement }} target={server} />
    {/key}
{:else}
    <div class="flex flex-col gap-6">
        {#if sectionProps.state === 'unplaced'}
            <SettingsSection id="metrics-overview-section" title="Metrics" {helper}>
                <Empty size="sm" title="Not on a server yet" description="Deploy this resource to a server to begin collecting CPU and memory metrics." iconName="dashboard" />
            </SettingsSection>
        {:else}
            <SettingsSection id="metrics-overview-section" title="Metrics" {helper}>
                {#snippet actions()}
                    <AppLink class="button" href={sectionProps.urls.serverMetrics ?? ''}>
                        Server metrics
                        <ExternalLink />
                    </AppLink>
                {/snippet}
                {#if sectionProps.placementOptions.length > 1}
                    <div class="mb-4 max-w-xs">{@render server()}</div>
                {/if}
                <Empty size="sm" title="Metrics are not enabled" description="Enable metrics for this server before collecting usage data of this resource." iconName="dashboard" />
            </SettingsSection>
        {/if}
    </div>
{/if}
