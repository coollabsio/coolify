<script lang="ts">
    // layouts/simple.blade.php (components/layout-simple): the page shell of the signed-out pages.
    // A page uses it with `export { default as layout } from '@/layouts/GuestLayout.svelte'` in <script module>.
    import type { Snippet } from 'svelte';

    let { children }: { children: Snippet } = $props();
</script>

<main class="h-full bg-neutral-50 dark:bg-base">
    {@render children()}
</main>
