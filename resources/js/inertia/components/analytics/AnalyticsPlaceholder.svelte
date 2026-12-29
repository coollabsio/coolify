<script lang="ts">
    // livewire/analytics-placeholder.blade.php: the page chrome and skeleton cards while the analytics load.
    // Props: scoped (a server page: no title or server filter), hideSkeleton (a server without traffic analytics).
    import Skeleton from '@/components/ui/Skeleton.svelte';
    import SkeletonTable from '@/components/ui/skeleton/Table.svelte';
    import SkeletonTiles from '@/components/ui/skeleton/Tiles.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SectionsSkeleton from './SectionsSkeleton.svelte';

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
        <SectionsSkeleton>
            <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
                <SettingsSection id="analytics-hosts-section" title="Top hosts" flush>
                    <SkeletonTable rows={6} flush />
                </SettingsSection>
                <SettingsSection id="analytics-apps-section" title="Top applications" flush>
                    <SkeletonTable rows={6} flush />
                </SettingsSection>
            </div>
        </SectionsSkeleton>
    {/if}
</div>
