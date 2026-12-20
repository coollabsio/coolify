<script lang="ts">
    // components/table/filter.blade.php: a "Filter" dropdown (multiselectable listbox) with a reset row at the bottom.
    // children gets the close function of the dropdown.
    import type { Snippet } from 'svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import Dropdown from './Dropdown.svelte';

    export type TableFilterProps = {
        activeCount?: number;
        activeText?: string | null;
        resetLabel?: string;
        onreset: () => void;
        children: Snippet<[() => void]>;
    };

    let { activeCount = 0, activeText = null, resetLabel = 'Reset filters', onreset, children: content }: TableFilterProps = $props();
</script>

<div class="table-filter">
    <Dropdown panelClass="w-max! max-w-72! overflow-hidden! p-0!" multiselectable>
        {#snippet trigger(open)}
            <button type="button" aria-haspopup="listbox" aria-expanded={open} title={activeText || undefined}
                class={['button max-w-80 min-w-0', activeCount > 0 && 'button-highlighted']}>
                <Reicon name="filter" class="size-3.5 shrink-0" />
                <span class="truncate">{activeText || 'Filter'}</span>
                {#if activeCount > 0}
                    <span class="shrink-0 rounded-full bg-neutral-100 px-1.5 py-0.5 text-[10px] font-medium text-neutral-500 dark:bg-white/[0.07] dark:text-fg-dim">{activeCount}</span>
                {/if}
            </button>
        {/snippet}
        {#snippet children(close)}
            <div class="max-h-80 overflow-x-hidden overflow-y-auto p-1">{@render content(close)}</div>
            <div class="border-t border-neutral-200 bg-white p-1 dark:border-white/10 dark:bg-raised">
                <button type="button" class="listbox-option text-neutral-500 dark:text-fg-dim" disabled={activeCount === 0}
                    onclick={() => { onreset(); close(); }}>
                    <span>{resetLabel}</span>
                    <Reicon name="x" class="size-3.5" />
                </button>
            </div>
        {/snippet}
    </Dropdown>
</div>
