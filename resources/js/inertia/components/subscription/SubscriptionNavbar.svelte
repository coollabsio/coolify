<script lang="ts" module>
    /** A tab of <x-dashboard.navbar section="subscription"> (SubscriptionController::navbar()). */
    export type SubscriptionTab = { label: string; href: string; icon: string; active: boolean };
</script>

<script lang="ts">
    // <x-dashboard.navbar section="subscription" :title :subtitle>: the heading, and the Plan / Pricing tabs when both
    // apply (a single self-link tab is not navigation).
    import Reicon from '@/components/ui/Reicon.svelte';
    import { shell, visit } from '@/lib/shell.svelte';

    let { title, subtitle, tabs }: { title: string; subtitle: string; tabs: SubscriptionTab[] } = $props();
    const showNav = $derived(tabs.length >= 2);
</script>

{#snippet nav()}
    <nav class="mb-6 w-full lg:mb-0">
        <div class={['app-tabbar w-full lg:fixed lg:top-12 lg:right-0 lg:z-30 lg:h-12 lg:w-auto lg:border-b lg:border-neutral-200 lg:bg-white/95 lg:pr-4 lg:pl-2 lg:backdrop-blur lg:transition-[left] lg:duration-200 lg:dark:border-white/[0.06] lg:dark:bg-panel/95',
            shell.collapsed ? 'lg:left-16' : 'lg:left-56']}>
            <div class="flex w-full flex-col gap-2 sm:flex-row sm:items-center sm:justify-between sm:gap-3 lg:h-full lg:gap-4">
                <div class="flex min-w-0 w-full items-center gap-0.5 overflow-x-auto rounded-[10px] border border-neutral-200 bg-neutral-100 p-1 sm:flex-1 dark:border-white/[0.07] dark:bg-white/[0.035]">
                    {#each tabs as tab (tab.href)}
                        <a class={['app-tab shrink-0', tab.active && 'bg-coollabs/10 text-coollabs shadow-sm ring-1 ring-coollabs/25 hover:bg-coollabs/15 dark:bg-brand/15 dark:text-brand-light dark:ring-brand-light/25 dark:hover:bg-brand/20']}
                            href={tab.href} use:visit>
                            <Reicon name={tab.icon} class="size-3.5" />
                            {tab.label}
                        </a>
                    {/each}
                </div>
            </div>
        </div>
        <div class="hidden lg:block lg:h-12" aria-hidden="true"></div>
    </nav>
{/snippet}

<div class="flex flex-col">
    <header class={['order-1 mb-4 flex min-w-0 items-start justify-between gap-4 lg:order-2', showNav ? 'lg:hidden' : 'lg:mb-8']}>
        <div class="min-w-0 flex-1">
            <div class="flex min-w-0 flex-wrap items-center gap-2">
                <h1 class="min-w-0 truncate text-[24px]! leading-7! font-semibold! tracking-tight!">{title}</h1>
            </div>
            <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">{subtitle}</p>
        </div>
    </header>
    {#if showNav}
        <div class="order-2 lg:order-1">
            {@render nav()}
        </div>
    {/if}
</div>
