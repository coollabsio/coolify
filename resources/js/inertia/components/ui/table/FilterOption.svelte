<script lang="ts">
    // One option of a table Filter: the label (children), an optional number of rows, and the check mark.
    import type { Snippet } from 'svelte';
    import CheckMark from './CheckMark.svelte';

    let { selected, count, onclick, children }: { selected: boolean; count?: number; onclick: () => void; children: Snippet } = $props();
</script>

<button type="button" class="listbox-option" role="option" aria-selected={selected ? 'true' : 'false'} {onclick}>
    {@render children()}
    {#if count === undefined}
        <CheckMark {selected} />
    {:else}
        <span class="flex shrink-0 items-center gap-2">
            <span class="text-[11px] tabular-nums text-neutral-500 dark:text-fg-faint">{count.toLocaleString('en-US')}</span>
            <CheckMark {selected} />
        </span>
    {/if}
</button>
