<script lang="ts">
    // layouts/boarding.blade.php: the onboarding page without the app shell, centered.
    import type { Snippet } from 'svelte';

    let { children }: { children: Snippet } = $props();
</script>

<main class="min-h-screen flex items-center justify-center p-4">
    {@render children()}
</main>
