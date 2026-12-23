<script lang="ts">
    // components/skeleton/table.blade.php: a label column and a trailing value per row.
    // `flush` draws edge-to-edge rows with dividers, matching a flush settings-section list.
    import Skeleton from '../Skeleton.svelte';

    let { rows = 6, flush = false }: { rows?: number; flush?: boolean } = $props();

    // Vary the leading-column widths so rows read as content, not a solid block.
    const widths = ['w-3/5', 'w-2/5', 'w-1/2', 'w-3/4', 'w-1/3', 'w-2/3'];
</script>

{#if flush}
    <div class="flex flex-col">
        {#each { length: rows }, i (i)}
            <div class="flex min-h-11 items-center gap-3 border-b border-neutral-200 px-4 py-2 last:border-b-0 dark:border-white/[0.07]">
                <Skeleton class={['h-3 rounded-full', widths[i % widths.length]]} />
                <Skeleton class="ml-auto h-3 w-10 shrink-0 rounded-full" />
            </div>
        {/each}
    </div>
{:else}
    <div class="flex flex-col gap-2.5">
        {#each { length: rows }, i (i)}
            <div class="flex items-center justify-between gap-4">
                <Skeleton class={['h-3 rounded-full', widths[i % widths.length]]} />
                <Skeleton class="h-3 w-10 shrink-0 rounded-full" />
            </div>
        {/each}
    </div>
{/if}
