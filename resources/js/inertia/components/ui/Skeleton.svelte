<script lang="ts">
    // components/skeleton.blade.php: a shimmer block. Size and shape come from `class`, e.g. class="h-6 w-24 rounded-full".
    import type { ClassValue } from 'svelte/elements';

    let { class: className = '' }: { class?: ClassValue } = $props();
</script>

<div aria-hidden="true" class={['animate-pulse rounded-md bg-neutral-200/80 dark:bg-white/[0.06]', className]}></div>
