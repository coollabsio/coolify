<script lang="ts" module>
    export type DashboardTab = { key: string; label: string; href: string; count: number };
</script>

<script lang="ts">
    // livewire/dashboard/tabs.blade.php (Livewire\Dashboard\Tabs, App\Services\Dashboard\DashboardTabs): Overview and
    // one tab per check provider the user can see, with its number of urgent items.
    import AppLink from '@/components/ui/AppLink.svelte';

    let { tabs, active }: { tabs: DashboardTab[]; active: string } = $props();
</script>

<nav aria-label="Dashboard" class="flex min-w-0 shrink-0">
    <div class="flex max-w-full min-w-0 items-center gap-0.5 overflow-x-auto rounded-[10px] border border-neutral-200 bg-neutral-100 p-1 dark:border-white/[0.07] dark:bg-white/[0.035]">
        {#each tabs as tab (tab.key)}
            <AppLink href={tab.href} aria-current={tab.key === active ? 'page' : undefined} class={['app-tab shrink-0', tab.key === active && 'app-tab-active']}>
                {tab.label}
                {#if tab.count > 0}
                    <span class="text-[11px] font-semibold tabular-nums opacity-60">{tab.count}</span>
                {/if}
            </AppLink>
        {/each}
    </div>
</nav>
