<script lang="ts" module>
    import type { Snippet } from 'svelte';

    export type SecurityLayoutData = {
        /** settingsSearchItems() of the Keys & Tokens pages that the user can open (App\Support\SecurityLayout). */
        searchItems: unknown[];
    };
</script>

<script lang="ts">
    // components/security/settings-layout.blade.php: the frame of the Keys & Tokens pages. The pages are in the
    // Keys & Tokens submenu of the main sidebar (App\Support\Navigation), so the layout has no own navigation.
    let { securityLayout, actions, children }: { securityLayout: SecurityLayoutData; actions?: Snippet; children: Snippet } = $props();
</script>

<section class="w-full max-w-none">
    <header class="settings-mobile-header xl:hidden">
        <h1 class="settings-mobile-title">Keys & Tokens</h1>
        <p class="settings-mobile-description">Manage SSH keys, cloud credentials, and API access tokens.</p>
    </header>
    <div hidden data-settings-search-items={JSON.stringify(securityLayout.searchItems)}></div>
    <div class="min-w-0">
        {#if actions}
            <div class="mb-3 flex min-h-8 flex-wrap items-center justify-end gap-2">
                {@render actions()}
            </div>
        {/if}
        {@render children()}
    </div>
</section>
