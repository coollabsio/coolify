<script lang="ts" module>
    import type { Snippet } from 'svelte';

    /** The `layout` prop of DestinationShowController and StorageShowController. */
    export type SettingsLayoutData = {
        name: string;
        subtitle: string;
        menu: { label: string; href: string; icon: string; active: boolean }[];
        /** settingsSearchItems(): the "This page" items of the command palette. */
        searchItems: unknown[];
    };

    export type SettingsLayoutProps = {
        layout: SettingsLayoutData;
        /** The title of the page heading (below lg only); defaults to the layout name. */
        title?: string;
        /** The aria-label of the settings menu. */
        menuLabel: string;
        children: Snippet;
    };
</script>

<script lang="ts">
    // The frame of the destination and storage pages: <x-dashboard.navbar :mobileTitleOnly="true"> (a heading
    // without tabs, shown below lg), and the settings menu of <x-main-nav-menu> (livewire/destination/sidebar.blade.php,
    // livewire/storage/show.blade.php) next to the page body. The menu renders twice like the Blade one: in the page
    // (CSS hides it; it keeps the command palette items), and teleported into the main sidebar.
    import { teleport } from '@/components/server/api';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { visit } from '@/lib/shell.svelte';

    let { layout, title, menuLabel, children }: SettingsLayoutProps = $props();
</script>

{#snippet menu()}
    <nav aria-label={menuLabel} class="grid grid-cols-1 gap-0.5">
        {#each layout.menu as item (item.href)}
            {#if item.label === 'Danger Zone'}
                <div class="col-span-full my-2 border-t border-neutral-200 dark:border-white/[0.06]" aria-hidden="true"></div>
            {/if}
            <a class={['menu-item', item.active && 'menu-item-active']} href={item.href} use:visit>
                <Reicon name={item.icon} class="menu-item-icon" />
                <span class="menu-item-label">{item.label}</span>
            </a>
        {/each}
    </nav>
{/snippet}

<div>
    <div class="flex flex-col">
        <header class="order-1 mb-4 flex min-w-0 items-start justify-between gap-4 lg:order-2 lg:mb-8 lg:hidden">
            <div class="min-w-0 flex-1">
                <div class="flex min-w-0 flex-wrap items-center gap-2">
                    <h1 class="min-w-0 truncate text-[24px]! leading-7! font-semibold! tracking-tight!">{title ?? layout.name}</h1>
                </div>
                {#if layout.subtitle}
                    <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">{layout.subtitle}</p>
                {/if}
            </div>
        </header>
    </div>

    <section class="application-settings-workspace mt-4 w-full max-w-none lg:mt-0">
        <div class="grid min-w-0 gap-8 xl:grid-cols-[210px_minmax(0,1fr)] xl:gap-8">
            <aside class="application-settings-navigation in-main-nav min-w-0" data-settings-search-items={JSON.stringify(layout.searchItems)}>
                {@render menu()}
            </aside>
            <div use:teleport={'main-nav-context-0'} class="nav-context-menu">
                {@render menu()}
            </div>

            <div class="min-w-0">
                {@render children()}
            </div>
        </div>
    </section>
</div>
