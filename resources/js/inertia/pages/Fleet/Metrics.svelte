<script lang="ts">
    // livewire/fleet/metrics.blade.php as a full page (Web\Fleet\MetricsController). The state is a deferred prop,
    // like the lazy Livewire component and its placeholder.
    import { Deferred } from '@inertiajs/svelte';
    import FleetMetrics from '@/components/fleet-metrics/FleetMetrics.svelte';
    import MetricsPlaceholder from '@/components/fleet-metrics/MetricsPlaceholder.svelte';
    import type { MetricsState } from '@/components/fleet-metrics/types';

    let { metrics, urls }: { metrics?: MetricsState; urls: { data: string; enable: string; servers: string } } = $props();
</script>

<Deferred data="metrics">
    {#snippet fallback()}
        <MetricsPlaceholder />
    {/snippet}
    {#if metrics}
        <FleetMetrics state={metrics} {urls} />
    {/if}
</Deferred>
