<script lang="ts">
    // components/skeleton/logs.blade.php: a runtime log panel with header, toolbar, and log lines.
    import type { ClassValue } from 'svelte/elements';
    import Skeleton from '../Skeleton.svelte';

    let { class: className = '' }: { class?: ClassValue } = $props();

    // Vary the line widths so rows read as log output, not a solid block.
    const widths = ['w-3/5', 'w-2/5', 'w-4/5', 'w-1/2', 'w-3/4', 'w-1/3', 'w-2/3', 'w-1/2'];
</script>

<div role="status" class={['runtime-log-shell overflow-hidden', className]}>
    <span class="sr-only">Loading containers</span>
    <div class="flex min-h-11 items-center gap-2 px-3.5">
        <Skeleton class="size-4 rounded" />
        <Skeleton class="h-3 w-48 rounded-full" />
    </div>
    <div class="flex items-center gap-2 border-y border-neutral-200 px-3.5 py-2.5 dark:border-white/[0.07]">
        {#each { length: 4 }, i (i)}
            <Skeleton class="size-6" />
        {/each}
        <Skeleton class="ml-auto hidden h-7 w-56 rounded-lg sm:block" />
        <Skeleton class="hidden h-7 w-32 rounded-lg sm:block" />
        <Skeleton class="h-7 w-20 rounded-lg" />
        <Skeleton class="h-7 w-20 rounded-lg" />
    </div>
    <div class="flex flex-col gap-2.5 px-4 py-4">
        {#each widths as width, i (i)}
            <div class="flex items-center gap-3">
                <Skeleton class="hidden h-3 w-36 shrink-0 rounded-full sm:block" />
                <Skeleton class={['h-3 rounded-full', width]} />
            </div>
        {/each}
    </div>
</div>
