<script lang="ts" module>
    import type { Snippet } from 'svelte';
    import { shellProps } from '../../lib/shell.svelte';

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
            { label: 'Workers', href: '/settings/workers' },
        ],
        Instance: [
            { label: 'Authentication', href: '/settings/oauth' },
            { label: 'Email', href: '/settings/email' },
            { label: 'Backup', href: '/settings/backup' },
        ],
    };

    // settingsSearchItems() of bootstrap/helpers/shared.php: the pages for the "This page" scope of the
    // command palette (currentPageSearchItems() of resources/js/page-globals.js reads [data-settings-search-items]).
    // Only Go has the Workers page, and only its sidebar has the entry.
    const searchItems = (withWorkers: boolean): string => JSON.stringify(
        Object.entries(settingsMenuSections).flatMap(([group, items]) =>
            items.filter((item) => withWorkers || item.href !== '/settings/workers').map((item) => ({
                label: item.label,
                breadcrumb: group,
                search_text: `${item.label} ${group}`,
                href: new URL(item.href, window.location.origin).href,
                navigate: true,
            })),
        ),
    );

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
    // components/settings/layout.blade.php: the frame of the instance settings pages. The pages are in the
    // Settings submenu of the main sidebar (App\Support\Navigation), so the layout has no own navigation.
    let { children, submenu }: SettingsLayoutProps = $props();
    const withWorkers = $derived(
        shellProps().nav?.sections.some((section) => section.items.some((item) => item.children?.some((child) => child.href?.endsWith('/settings/workers')))) ?? false,
    );
</script>

<section class="application-settings-workspace w-full max-w-none">
    <header class="settings-mobile-header xl:hidden">
        <h1 class="settings-mobile-title">Instance Settings</h1>
        <p class="settings-mobile-description">Configure global settings for this Coolify instance.</p>
    </header>
    <div hidden data-settings-search-items={searchItems(withWorkers)}></div>
    {#if submenu}
        <div use:teleportToActiveChildren>{@render submenu()}</div>
    {/if}
    <div class="min-w-0">
        {@render children()}
    </div>
</section>
