<script lang="ts">
    // livewire/analytics-placeholder.blade.php: the page chrome and skeleton cards while the analytics load.
    // Props: scoped (a server page: no title or server filter), hideSkeleton (a server without traffic analytics).
    import Skeleton from '@/components/ui/Skeleton.svelte';
    import SkeletonTable from '@/components/ui/skeleton/Table.svelte';
    import SkeletonTiles from '@/components/ui/skeleton/Tiles.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';

    let { scoped = false, hideSkeleton = false }: { scoped?: boolean; hideSkeleton?: boolean } = $props();
</script>

<div class="flex w-full min-w-0 flex-col gap-6">
    {#if !hideSkeleton}
        <div class="flex flex-col gap-4">
            {#if !scoped}
                <div class="min-w-0">
                    <h1 class="min-w-0 text-[24px]! leading-7! font-semibold! tracking-tight!">Analytics</h1>
                    <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                        Request traffic across every application and server, reported by Sentinel.
                    </p>
                </div>
            {/if}
            <div class="flex flex-wrap items-center gap-2">
                {#if !scoped}
                    <Skeleton class="h-9 w-full rounded-lg sm:w-52" />
                {/if}
                <Skeleton class="h-9 w-full rounded-lg sm:w-52" />
                <Skeleton class="h-9 w-44 rounded-lg sm:ml-auto" />
            </div>
        </div>

        <SettingsSection id="analytics-overview-section" title="Overview">
            <SkeletonTiles count={5} />
        </SettingsSection>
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
        <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
            <SettingsSection id="analytics-hosts-section" title="Top hosts" flush>
                <SkeletonTable rows={6} flush />
            </SettingsSection>
            <SettingsSection id="analytics-apps-section" title="Top applications" flush>
                <SkeletonTable rows={6} flush />
            </SettingsSection>
        </div>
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
    {/if}
</div>
