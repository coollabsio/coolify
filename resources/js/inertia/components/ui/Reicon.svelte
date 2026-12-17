<script lang="ts">
    // components/reicon.blade.php. The glyphs load from one cached sprite (App\Support\Reicons).
    // 'danger' is the shield-alert glyph in the error color, for Danger Zone menu items.
    // `shown` is <x-reicon x-show="...">: a hidden icon stays in the DOM with display: none, like Alpine's x-show.
    import type { ClassValue } from 'svelte/elements';
    import { iconHref } from '@/lib/shell.svelte';

    let { name, shown = true, class: className = '' }: { name: string; shown?: boolean; class?: ClassValue } = $props();
</script>

<svg class={['size-4', name === 'danger' && 'text-error', className]} viewBox="0 0 24 24" fill="none"
    xmlns="http://www.w3.org/2000/svg" aria-hidden="true" style={shown ? undefined : 'display: none;'}>
    <use href={iconHref(name)}></use>
</svg>
