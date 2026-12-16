<script lang="ts">
    // components/reicon.blade.php. The glyphs load from one cached sprite (App\Support\Reicons).
    // 'danger' is the shield-alert glyph in the error color, for Danger Zone menu items.
    import type { ClassValue } from 'svelte/elements';
    import { iconHref } from '@/lib/shell.svelte';

    let { name, class: className = '' }: { name: string; class?: ClassValue } = $props();
</script>

<svg class={['size-4', name === 'danger' && 'text-error', className]} viewBox="0 0 24 24" fill="none"
    xmlns="http://www.w3.org/2000/svg" aria-hidden="true">
    <use href={iconHref(name)}></use>
</svg>
