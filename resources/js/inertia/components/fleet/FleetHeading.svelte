<script lang="ts">
    // The tabs, the title, and the description of a dashboard tab (livewire/fleet/*.blade.php).
    import type { Snippet } from 'svelte';
    import DashboardTabs, { type DashboardTab } from '@/components/dashboard/DashboardTabs.svelte';

    let { tabs, active, title, description, help }: { tabs: DashboardTab[]; active: string; title: string; description: string; help?: Snippet } = $props();
</script>

{#snippet heading()}
    <h1 class="min-w-0 text-[24px]! leading-7! font-semibold! tracking-tight!">{title}</h1>
{/snippet}

<DashboardTabs {tabs} {active} />

<div class="min-w-0">
    {#if help}
        <div class="flex items-center gap-2">
            {@render heading()}
            {@render help()}
        </div>
    {:else}
        {@render heading()}
    {/if}
    <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">{description}</p>
</div>
