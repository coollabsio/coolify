<script lang="ts">
    // The chips of the "Advanced options" card of the cloud provider forms (advancedXOptionsSummary).
    let { items }: { items: string[] } = $props();
</script>

{#if items.length > 0}
    <div class="mb-4 flex flex-wrap gap-1.5">
        {#each items as item, index (index)}
            <span
                class="rounded-full bg-neutral-100 px-2 py-0.5 text-[10px] font-medium text-neutral-600 dark:bg-white/[0.06] dark:text-fg-dim">
                {item}
            </span>
        {/each}
    </div>
{/if}
