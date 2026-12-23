<script lang="ts">
    // livewire/analytics.blade.php as a full page (Web\Fleet\AnalyticsController). The state is a deferred prop,
    // like the lazy Livewire component and its placeholder.
    import { Deferred } from '@inertiajs/svelte';
    import AnalyticsPlaceholder from '@/components/analytics/AnalyticsPlaceholder.svelte';
    import TrafficAnalytics from '@/components/analytics/TrafficAnalytics.svelte';
    import type { AnalyticsState } from '@/components/analytics/types';

    let { analytics, dataUrl }: { analytics?: AnalyticsState; dataUrl: string } = $props();
</script>

<Deferred data="analytics">
    {#snippet fallback()}
        <AnalyticsPlaceholder />
    {/snippet}
    {#if analytics}
        <TrafficAnalytics state={analytics} {dataUrl} />
    {/if}
</Deferred>
