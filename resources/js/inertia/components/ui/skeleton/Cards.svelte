<script lang="ts">
    // components/skeleton/cards.blade.php: a card grid with an icon tile, a title, and two description lines per card.
    import type { ClassValue } from 'svelte/elements';
    import Skeleton from '../Skeleton.svelte';

    let { count = 6, label = 'Loading', class: className = '' }: { count?: number; label?: string; class?: ClassValue } = $props();
</script>

<div role="status" class={['grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3', className]}>
    <span class="sr-only">{label}</span>
    {#each { length: count }, _i (_i)}
        <div aria-hidden="true" class="flex min-h-48 flex-col rounded-xl border border-neutral-200 p-4 dark:border-white/[0.08]">
            <div class="flex items-center gap-3">
                <Skeleton class="size-11 shrink-0 rounded-xl" />
                <div class="flex flex-1 flex-col gap-2">
                    <Skeleton class="h-3 w-1/2 rounded-full" />
                    <Skeleton class="h-2.5 w-1/4 rounded-full" />
                </div>
            </div>
            <Skeleton class="mt-4 h-2.5 w-full rounded-full" />
            <Skeleton class="mt-2 h-2.5 w-3/4 rounded-full" />
        </div>
    {/each}
</div>
