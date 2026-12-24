<script lang="ts">
    // The menu of components/cluster-applications/sidebar.blade.php and components/cluster-stacks/sidebar.blade.php.
    import StarredMenuGroup from '@/components/starred-menu/StarredMenuGroup.svelte';
    import StarredMenuToggle from '@/components/starred-menu/StarredMenuToggle.svelte';
    import ExperimentalIcon from '@/components/ui/ExperimentalIcon.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { visit } from '@/lib/shell.svelte';
    import { scrollToSettingsSection } from '../../../page-globals.js';
    import type { ClusterMenuData } from './clusterTypes';

    let { menu }: { menu: ClusterMenuData } = $props();

    // A disabled page cannot be opened, so it is not starrable.
    const starrable = $derived(menu.groups.flatMap((group) => group.items)
        .flatMap(({ key, label, icon, href, active }) => (key !== null && href !== null ? [{ key, label, icon, href, active, navigate: true }] : [])));

    let activeSection = $state('');

    function openSection(id: string): void {
        activeSection = id;
        history.replaceState(history.state, '', `#${id}`);
        scrollToSettingsSection(id);
    }
</script>

<nav aria-label={menu.label} class="grid grid-cols-1 gap-0.5">
    {#if menu.backToStack}
        <a class="menu-item" data-page-only href={menu.backToStack} use:visit>
            <Reicon name="logout" class="menu-item-icon rotate-180" />
            <span class="menu-item-label">Back to stack</span>
        </a>
        <div class="my-2 border-t border-neutral-200 dark:border-white/[0.06]" aria-hidden="true"></div>
    {/if}
    <StarredMenuGroup menu={menu.starredMenu} items={starrable} />
    {#each menu.groups as group, groupIndex (group.group)}
        {#if groupIndex > 0}
            <div class="my-2 border-t border-neutral-200 dark:border-white/[0.06]" aria-hidden="true"></div>
        {/if}
        {#each group.items as item (item.label)}
            {#if item.key === null || item.href === null}
                <span class="menu-item cursor-not-allowed opacity-50" aria-disabled="true" title="Not available on clusters yet">
                    <Reicon name={item.icon} class="menu-item-icon" />
                    <span class="menu-item-label">{item.label}</span>
                    {#if item.experimental}
                        <ExperimentalIcon class="ml-auto shrink-0" />
                    {/if}
                </span>
            {:else}
                <div class="starred-menu-row">
                    <a href={item.href} use:visit aria-current={item.active ? 'page' : undefined} class={['menu-item', item.active && 'menu-item-active']}>
                        <Reicon name={item.icon} class="menu-item-icon" />
                        <span class="menu-item-label">{item.label}</span>
                        {#if item.experimental}
                            <ExperimentalIcon class="ml-auto shrink-0" />
                        {/if}
                    </a>
                    <StarredMenuToggle menu={menu.starredMenu} page={item.key} label={item.label} />
                </div>
                {#if item.active && item.showSections && item.sections.length > 0}
                    <div class="nav-children flex flex-col gap-0.5 py-1">
                        {#each item.sections as section (section.id)}
                            <button type="button" class={['menu-subitem', activeSection === section.id && 'menu-subitem-active']}
                                onclick={() => openSection(section.id)}>
                                <span class="menu-item-label text-left">{section.label}</span>
                            </button>
                        {/each}
                    </div>
                {/if}
            {/if}
        {/each}
    {/each}
</nav>
