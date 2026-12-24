<script lang="ts" module>
    import type { Snippet } from 'svelte';

    export type SettingsLayoutProps = {
        children: Snippet;
        /** Sub-items of the current page, shown under its entry in the main sidebar (Blade: <x-slot:submenu>). */
        submenu?: Snippet;
    };

    type MenuItem = { label: string; href: string };

    // components/settings/layout.blade.php $settingsMenuSections (the routes of the settings.* pages).
    const settingsMenuSections: Record<string, MenuItem[]> = {
        Configuration: [
            { label: 'General', href: '/settings' },
            { label: 'Advanced', href: '/settings/advanced' },
            { label: 'Updates', href: '/settings/updates' },
            { label: 'Image Scanning', href: '/settings/image-scanning' },
        ],
        Instance: [
            { label: 'Authentication', href: '/settings/oauth' },
            { label: 'Email', href: '/settings/email' },
            { label: 'Backup', href: '/settings/backup' },
        ],
    };

    /**
     * Livewire's @teleport('#main-nav-active-children'): moves the node into the slot of the active settings
     * entry of the desktop sidebar. The slot exists only there, so without it the node stays hidden.
     */
    function teleportToActiveChildren(node: HTMLElement): { destroy(): void } {
        let frame = 0;
        const place = (retry: boolean) => {
            const target = document.getElementById('main-nav-active-children');
            if (target) {
                node.style.display = '';
                target.appendChild(node);
            } else if (retry) {
                frame = requestAnimationFrame(() => place(false));
            }
        };
        node.style.display = 'none';
        place(true);

        return {
            destroy() {
                cancelAnimationFrame(frame);
                node.remove();
            },
        };
    }
</script>

<script lang="ts">
    import { page } from '@inertiajs/svelte';

    // components/settings/layout.blade.php: the frame of the instance settings pages. The pages are in the
    // Settings submenu of the main sidebar (App\Support\Navigation), so the layout has no own navigation.
    let { children, submenu }: SettingsLayoutProps = $props();

    // settingsSearchItems() of bootstrap/helpers/shared.php: the pages for the "This page" scope of the
    // command palette (currentPageSearchItems() of resources/js/page-globals.js reads [data-settings-search-items]).
    // Cluster trust is in the navigation only while Nodes are enabled.
    const hasClusterTrust = $derived(JSON.stringify(page.props.nav ?? null).includes('/settings/cluster-trust'));
    const searchItems = $derived(
        JSON.stringify(
            Object.entries(settingsMenuSections).flatMap(([group, items]) =>
                (group === 'Instance' && hasClusterTrust ? [...items, { label: 'Cluster trust', href: '/settings/cluster-trust' }] : items).map((item) => ({
                    label: item.label,
                    breadcrumb: group,
                    search_text: `${item.label} ${group}`,
                    href: new URL(item.href, window.location.origin).href,
                    navigate: true,
                })),
            ),
        ),
    );
</script>

<section class="application-settings-workspace w-full max-w-none">
    <header class="settings-mobile-header xl:hidden">
        <h1 class="settings-mobile-title">Instance Settings</h1>
        <p class="settings-mobile-description">Configure global settings for this Coolify instance.</p>
    </header>
    <div hidden data-settings-search-items={searchItems}></div>
    {#if submenu}
        <div use:teleportToActiveChildren>{@render submenu()}</div>
    {/if}
    <div class="min-w-0">
        {@render children()}
    </div>
</section>
