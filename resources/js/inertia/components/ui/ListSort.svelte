<script lang="ts">
    // The "Sort" menu above the grid of a list page; the table sorts with its headers.
    import Dropdown from '@/components/ui/table/Dropdown.svelte';

    let { options, sortBy = $bindable(), onchange, panelClass = 'w-52!' }: {
        options: { value: string; label: string }[];
        sortBy: string;
        onchange?: () => void;
        panelClass?: string;
    } = $props();
</script>

<Dropdown {panelClass}>
    {#snippet trigger(open)}
        <button type="button" class="button" aria-haspopup="listbox" aria-expanded={open}>
            <svg class="size-3.5 opacity-65" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                <path d="M8 5v14m0 0-3-3m3 3 3-3M16 19V5m0 0-3 3m3-3 3 3"
                    stroke="currentColor" stroke-width="1.7" stroke-linecap="round"
                    stroke-linejoin="round" />
            </svg>
            Sort
        </button>
    {/snippet}
    {#snippet children(close)}
        {#each options as option (option.value)}
            <button type="button" class="listbox-option"
                onclick={() => { sortBy = option.value; close(); onchange?.(); }}>
                <span class="flex-1">{option.label}</span>
                <svg style:display={sortBy === option.value ? null : 'none'} class="size-3.5 text-black dark:text-fg"
                    viewBox="0 0 12 12" fill="none" aria-hidden="true">
                    <path d="m2.5 6.25 2.1 2.1 4.9-5" stroke="currentColor"
                        stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" />
                </svg>
            </button>
        {/each}
    {/snippet}
</Dropdown>
