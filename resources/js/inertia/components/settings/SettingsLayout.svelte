<script lang="ts" module>
    import type { Snippet } from 'svelte';
    import { teleport } from '@/components/server/api';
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
            { label: 'Cluster trust', href: '/settings/cluster-trust' },
        ],
    };

    // settingsSearchItems() of bootstrap/helpers/shared.php: the pages for the "This page" scope of the
    // command palette (currentPageSearchItems() of resources/js/page-globals.js reads [data-settings-search-items]).
    // Only Go has the Workers page, and only its sidebar has the entry. Cluster trust is in the navigation only while Nodes are enabled.
    const searchItems = (withWorkers: boolean, withClusterTrust: boolean): string => JSON.stringify(
        Object.entries(settingsMenuSections).flatMap(([group, items]) =>
            items.filter((item) => (withWorkers || item.href !== '/settings/workers') && (withClusterTrust || item.href !== '/settings/cluster-trust')).map((item) => ({
                label: item.label,
                breadcrumb: group,
                search_text: `${item.label} ${group}`,
                href: new URL(item.href, window.location.origin).href,
                navigate: true,
            })),
        ),
    );
</script>

<script lang="ts">
    import { page } from '@inertiajs/svelte';

    // components/settings/layout.blade.php: the frame of the instance settings pages. The pages are in the
    // Settings submenu of the main sidebar (App\Support\Navigation), so the layout has no own navigation.
    let { children, submenu }: SettingsLayoutProps = $props();
    const hasClusterTrust = $derived(JSON.stringify(page.props.nav ?? null).includes('/settings/cluster-trust'));
    const withWorkers = $derived(
        shellProps().nav?.sections.some((section) => section.items.some((item) => item.children?.some((child) => child.href?.endsWith('/settings/workers')))) ?? false,
    );
</script>

<section class="application-settings-workspace w-full max-w-none">
    <header class="settings-mobile-header xl:hidden">
        <h1 class="settings-mobile-title">Instance Settings</h1>
        <p class="settings-mobile-description">Configure global settings for this Coolify instance.</p>
    </header>
    <div hidden data-settings-search-items={searchItems(withWorkers, hasClusterTrust)}></div>
    {#if submenu}
        <!-- The slot of the active entry exists only in the desktop sidebar, so without it the node stays hidden. -->
        <div use:teleport={'main-nav-active-children'}>{@render submenu()}</div>
    {/if}
    <div class="min-w-0">
        {@render children()}
    </div>
</section>
