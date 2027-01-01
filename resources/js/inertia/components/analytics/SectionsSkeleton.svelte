<script lang="ts">
    // The skeleton of TrafficSections.svelte while the analytics load, without its device and breakdown sections.
    import type { Snippet } from 'svelte';
    import Skeleton from '@/components/ui/Skeleton.svelte';
    import SkeletonTable from '@/components/ui/skeleton/Table.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';

    let { children }: { children?: Snippet } = $props();
</script>

<SettingsSection id="analytics-requests-section" title="Requests">
    <Skeleton class="h-[220px] w-full rounded-lg" />
</SettingsSection>
<SettingsSection id="analytics-status-codes-section" title="Status codes">
    <Skeleton class="h-9 w-full rounded-lg" />
    <div class="mt-3 flex flex-wrap gap-2">
        <Skeleton class="h-4 w-20 rounded-full" />
        <Skeleton class="h-4 w-16 rounded-full" />
        <Skeleton class="h-4 w-16 rounded-full" />
        <Skeleton class="h-4 w-14 rounded-full" />
    </div>
</SettingsSection>
{@render children?.()}
<SettingsSection id="analytics-paths-section" title="Top paths" flush>
    <SkeletonTable rows={6} flush />
</SettingsSection>
<SettingsSection id="analytics-country-section" title="Locations" flush>
    {#snippet actions()}
        <Skeleton class="h-9 w-36 rounded-lg" />
    {/snippet}
    <div class="grid grid-cols-1 items-start gap-4 p-4 lg:grid-cols-[2fr_3fr]">
        <div class="flex items-center justify-center">
            <Skeleton class="aspect-square w-full max-w-[320px] rounded-full" />
        </div>
        <SkeletonTable rows={7} flush />
    </div>
</SettingsSection>
