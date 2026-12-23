<script lang="ts">
    // livewire/fleet/metrics-placeholder.blade.php: the page chrome and skeleton cards while the metrics load.
    import Skeleton from '@/components/ui/Skeleton.svelte';
    import SkeletonTable from '@/components/ui/skeleton/Table.svelte';
    import SkeletonTiles from '@/components/ui/skeleton/Tiles.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
</script>

<div class="flex w-full min-w-0 flex-col gap-6">
    <div class="flex flex-col gap-4">
        <div class="min-w-0">
            <h1 class="min-w-0 text-[24px]! leading-7! font-semibold! tracking-tight!">Metrics</h1>
            <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">Resource usage across every server, reported by Sentinel.</p>
        </div>
        <div class="flex flex-wrap items-center gap-2">
            <Skeleton class="h-9 w-full rounded-lg sm:w-52" />
            <Skeleton class="h-9 w-52 rounded-lg sm:ml-auto" />
        </div>
    </div>

    <SettingsSection id="metrics-overview-section" title="Overview">
        <SkeletonTiles count={6} grid="grid-cols-2 sm:grid-cols-3 lg:grid-cols-6"
            labels={['Servers online', 'Fleet CPU', 'Fleet memory', 'Fleet disk', 'Fleet network', 'Containers']} />
    </SettingsSection>

    <div class="grid gap-6 lg:grid-cols-2">
        {#each ['CPU', 'Memory used', 'Network throughput', 'Load average', 'Disk usage'] as label (label)}
            <SettingsSection title={label} class={label === 'CPU' ? 'lg:col-span-2' : ''}>
                <Skeleton class="h-[240px] w-full rounded-lg" />
            </SettingsSection>
        {/each}
    </div>

    <SettingsSection title="Servers" flush>
        <SkeletonTable rows={4} flush />
    </SettingsSection>
    <SettingsSection title="Hottest containers" flush>
        <SkeletonTable rows={6} flush />
    </SettingsSection>
</div>
