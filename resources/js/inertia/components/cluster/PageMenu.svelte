<script lang="ts">
    // The page menu of the cluster and the Node pages: components/node-cluster/sidebar.blade.php and
    // components/node/sidebar.blade.php. A menu with `starredMenu` has the star buttons and the "Starred" group.
    import { teleport } from '@/components/server/api';
    import StarredMenuGroup from '@/components/starred-menu/StarredMenuGroup.svelte';
    import StarredMenuToggle from '@/components/starred-menu/StarredMenuToggle.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { visit } from '@/lib/shell.svelte';
    import type { PageMenuData, PageMenuItem } from './types';

    let { layout, activeMenu, label, starredMenu = null }: {
        layout: PageMenuData;
        activeMenu: string;
        /** The accessible name of the menu. */
        label: string;
        starredMenu?: string | null;
    } = $props();

    // Only the pages of this menu can be starred, not its links to other pages.
    const starrable = $derived(layout.menu.flatMap((group) => group.items)
        .filter((item): item is PageMenuItem & { route: string; href: string } => item.route !== null && item.href !== null)
        .map((item) => ({ key: item.route, label: item.label, icon: item.icon, href: item.href, active: activeMenu === item.key, navigate: item.navigate })));
</script>

{#snippet link(item: PageMenuItem)}
    <a href={item.href} use:visit={item.navigate} class={['menu-item', activeMenu === item.key && 'menu-item-active']}>
        <Reicon name={item.icon} class="menu-item-icon" />
        <span class="menu-item-label">{item.label}</span>
        {#if item.warning}
            <Reicon name="alert-triangle" class="ml-auto size-3.5 shrink-0 text-orange-500 dark:text-warning" />
        {:else if item.upgrade}
            <span role="img" aria-label="Upgrade available" data-tooltip="Upgrade available" class="ml-auto size-1.5 shrink-0 rounded-full bg-warning"></span>
        {/if}
    </a>
{/snippet}

{#snippet menu()}
    <nav aria-label={label} class="grid grid-cols-1 gap-0.5">
        {#if starredMenu}
            <StarredMenuGroup menu={starredMenu} items={starrable} />
        {/if}
        {#each layout.menu as group, groupIndex (group.group)}
            {#if groupIndex > 0}
                <div class="my-2 border-t border-neutral-200 dark:border-white/[0.06]" aria-hidden="true"></div>
            {/if}
            {#each group.items as item (item.key)}
                {#if item.disabled}
                    <span class="menu-item cursor-not-allowed opacity-50" aria-disabled="true" title="Not available on clusters yet">
                        <Reicon name={item.icon} class="menu-item-icon" />
                        <span class="menu-item-label">{item.label}</span>
                    </span>
                {:else if starredMenu}
                    <div class="starred-menu-row">
                        {@render link(item)}
                        {#if item.route}
                            <StarredMenuToggle menu={starredMenu} page={item.route} label={item.label} />
                        {/if}
                    </div>
                {:else}
                    {@render link(item)}
                {/if}
            {/each}
        {/each}
    </nav>
{/snippet}

<!-- Rendered twice like the Blade sidebar: in the page (CSS hides it; it keeps the command palette items), and
     teleported into the main sidebar. -->
<aside class="application-settings-navigation in-main-nav min-w-0" data-settings-search-items={JSON.stringify(layout.searchItems)}>
    {@render menu()}
</aside>
<div use:teleport={'main-nav-context-0'} class="nav-context-menu">
    {@render menu()}
</div>
