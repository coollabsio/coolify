<script lang="ts">
    // components/skeleton/list.blade.php: rows with a leading icon tile, a title, a meta line, and trailing buttons.
    import type { ClassValue } from 'svelte/elements';
    import Skeleton from '../Skeleton.svelte';

    let { rows = 4, buttons = 1, label = 'Loading', class: className = '' }: { rows?: number; buttons?: number; label?: string; class?: ClassValue } = $props();

    // Vary the title widths so rows read as content, not a solid block.
    const widths = ['w-2/5', 'w-1/3', 'w-1/2', 'w-1/4'];
</script>

<div role="status" class={['flex flex-col', className]}>
    <span class="sr-only">{label}</span>
    {#each { length: rows }, i (i)}
        <div aria-hidden="true" class="flex items-center gap-3 border-b border-neutral-200 px-4 py-3.5 last:border-b-0 dark:border-white/[0.07]">
            <Skeleton class="size-9 shrink-0 rounded-lg" />
            <div class="flex min-w-0 flex-1 flex-col gap-2">
                <Skeleton class={['h-3 rounded-full', widths[i % widths.length]]} />
                <Skeleton class="h-2.5 w-32 rounded-full" />
            </div>
            {#each { length: buttons }, b (b)}
                <Skeleton class="hidden h-8 w-24 shrink-0 rounded-lg sm:block" />
            {/each}
        </div>
    {/each}
</div>
