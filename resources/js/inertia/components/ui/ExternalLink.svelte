<script lang="ts">
    // components/external-link.blade.php: the "opens elsewhere" arrow icon. `class` replaces the default classes, as in Blade.
    import type { ClassValue } from 'svelte/elements';

    let { class: className = 'inline-flex w-3 h-3 dark:text-neutral-400 text-black' }: { class?: ClassValue } = $props();
</script>

<svg class={className} fill="none" stroke="currentColor" viewBox="0 0 24 24">
    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
        d="M10 6H6a2 2 0 00-2 2v10a2 2 0 002 2h10a2 2 0 002-2v-4M14 4h6m0 0v6m0-6L10 14" />
</svg>
