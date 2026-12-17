<script lang="ts" module>
    export type TeamLayoutSearchItem = { label: string; breadcrumb: string; search_text: string; href: string; navigate: boolean };
    /** The `teamLayout` prop of the team pages (App\Support\TeamLayout). */
    export type TeamLayoutProps = { searchItems: TeamLayoutSearchItem[] };
</script>

<script lang="ts">
    // components/team/settings-layout.blade.php: the frame of the team pages. The pages are in the Team submenu of the
    // main sidebar (App\Support\Navigation), so the layout has no own navigation.
    import type { Snippet } from 'svelte';

    let { layout, children }: { layout: TeamLayoutProps; children: Snippet } = $props();
</script>

<section class="w-full max-w-none">
    <header class="settings-mobile-header xl:hidden">
        <h1 class="settings-mobile-title">Team</h1>
        <p class="settings-mobile-description">Manage your team, members, and access settings.</p>
    </header>
    <!-- Feeds the page search with the team pages. -->
    <div hidden data-settings-search-items={JSON.stringify(layout.searchItems)}></div>
    <div class="min-w-0">
        {@render children()}
    </div>
</section>
