<script lang="ts">
    // components/table/row-actions.blade.php: a "..." menu at the far right of a table row. Put RowAction items in
    // children; destructive items go in `danger` (red, below a divider). A click on any item closes the menu.
    // With `button`, the trigger is a button with the label, for the header of a section.
    import type { Snippet } from 'svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import Dropdown from './Dropdown.svelte';

    export type TableRowActionsProps = {
        label?: string;
        button?: boolean;
        /** Wider menus for items with a description line. */
        panelClass?: string;
        children?: Snippet;
        danger?: Snippet;
    };

    let { label = 'Actions', button = false, panelClass = 'w-44!', children: content, danger }: TableRowActionsProps = $props();
</script>

<Dropdown {panelClass} role="menu">
    {#snippet trigger(open)}
        {#if button}
            <button type="button" class="button gap-1.5" aria-haspopup="menu" aria-expanded={open}>
                {label}
                <span class={['inline-flex transition-transform', open && 'rotate-180']}>
                    <Reicon name="chevron-down" class="size-3 opacity-55" />
                </span>
            </button>
        {:else}
            <button type="button" class="icon-button" title={label} aria-label={label} aria-haspopup="menu" aria-expanded={open}>
                <Reicon name="dots-horizontal" />
            </button>
        {/if}
    {/snippet}
    {#snippet children(close)}
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
        <div class="contents" onclick={(event) => (event.target as Element).closest('[role=menuitem]') && close()}>
            {@render content?.()}
            {#if danger}
                {#if content}
                    <div class="my-1 border-t border-neutral-200 dark:border-white/[0.08]"></div>
                {/if}
                <div class="row-actions-danger contents">
                    {@render danger()}
                </div>
            {/if}
        </div>
    {/snippet}
</Dropdown>
