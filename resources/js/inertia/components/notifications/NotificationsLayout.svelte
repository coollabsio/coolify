<script lang="ts" module>
    import type { Snippet } from 'svelte';

    /** An item of the "This page" scope of the command palette (settingsSearchItems() of bootstrap/helpers/shared.php). */
    export type SearchItem = { label: string; breadcrumb: string; search_text: string; href: string; navigate: boolean };
</script>

<script lang="ts">
    // components/notification/settings-layout.blade.php: the frame of the notification pages. The pages are in the
    // Notifications submenu of the main sidebar (App\Support\Navigation), so the layout has no own navigation.
    let { searchItems, children }: { searchItems: SearchItem[]; children: Snippet } = $props();
</script>

<section class="w-full max-w-none">
    <header class="settings-mobile-header xl:hidden">
        <h1 class="settings-mobile-title">Notifications</h1>
        <p class="settings-mobile-description">Configure how your team receives deployment and system alerts.</p>
    </header>
    <!-- Feeds the page search with the Notifications pages. -->
    <div hidden data-settings-search-items={JSON.stringify(searchItems)}></div>
    <div class="min-w-0">
        {@render children()}
    </div>
</section>
