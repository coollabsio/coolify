<script lang="ts">
    // components/table/sort.blade.php: a "Sort" dropdown. children gets the close function of the dropdown.
    import type { Snippet } from 'svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import Dropdown from './Dropdown.svelte';

    export type TableSortProps = { children: Snippet<[() => void]> };

    let { children: content }: TableSortProps = $props();
</script>

<div class="table-sort">
    <Dropdown panelClass="w-44!">
        {#snippet trigger(open)}
            <button type="button" class="button" aria-haspopup="listbox" aria-expanded={open}>
                <Reicon name="sort-direction" class="size-3.5" />
                Sort
            </button>
        {/snippet}
        {#snippet children(close)}
            {@render content(close)}
        {/snippet}
    </Dropdown>
</div>
