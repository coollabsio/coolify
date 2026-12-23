<script lang="ts">
    // components/shared-variables/layout.blade.php (with sidebar.blade.php): the page title on small screens, the
    // page search items, and the page body. The pages are in the Shared Variables submenu of the main sidebar.
    import type { Snippet } from 'svelte';

    let { searchItems, children }: {
        /** The page search items of sidebar.blade.php (settingsSearchItems()). */
        searchItems: unknown[];
        children: Snippet;
    } = $props();
</script>

<section class="application-settings-workspace w-full max-w-none">
    <header class="mb-6 xl:hidden">
        <h1 class="text-[24px]! leading-7! font-semibold! tracking-tight!">Shared variables</h1>
        <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">Reusable environment variables across resources</p>
    </header>

    <div hidden data-settings-search-items={JSON.stringify(searchItems)}></div>
    <div class="min-w-0">
        {@render children()}
    </div>
</section>
