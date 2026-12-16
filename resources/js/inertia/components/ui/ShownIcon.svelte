<script lang="ts">
    // <x-reicon ... x-show="..." />: the icon stays in the DOM and gets display: none while it is hidden,
    // like Alpine's x-show (components/ui/Reicon.svelte has no style attribute).
    import type { ClassValue } from 'svelte/elements';
    import { iconHref } from '@/lib/shell.svelte';

    let { name, shown, class: className = '' }: { name: string; shown: boolean; class?: ClassValue } = $props();
</script>

<svg class={['size-4', className]} viewBox="0 0 24 24" fill="none"
    xmlns="http://www.w3.org/2000/svg" aria-hidden="true" style={shown ? undefined : 'display: none;'}>
    <use href={iconHref(name)}></use>
</svg>
