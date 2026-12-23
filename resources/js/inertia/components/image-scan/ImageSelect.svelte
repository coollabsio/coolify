<script lang="ts">
    // components/image-scan/image-select.blade.php: the image picker of a findings toolbar. Renders only for more
    // than one image. Props: options (image refs), selected (selected refs; one is shown, else "All images"),
    // onselect(ref) with '' for every image.
    import Reicon from '@/components/ui/Reicon.svelte';
    import TableDropdown from '@/components/ui/table/Dropdown.svelte';

    let { options = [], selected = [], onselect }: {
        options?: string[];
        selected?: string[];
        onselect: (image: string) => void;
    } = $props();

    const current = $derived(selected.length === 1 ? selected[0] : null);
    const items = $derived([{ value: '', label: 'All images' }, ...options.map((option) => ({ value: option, label: option }))]);
</script>

{#if options.length > 1}
    <TableDropdown panelClass="min-w-56! max-w-80! p-1!">
        {#snippet trigger(open)}
            <button type="button" aria-haspopup="listbox" aria-expanded={open}
                class={['button max-w-64 min-w-0 normal-case!', current !== null && 'button-highlighted']}>
                <Reicon name="layers" class="size-3.5 shrink-0" />
                <span class="truncate" title={current ?? 'All images'}>{current ?? 'All images'}</span>
                <Reicon name="chevron-down" class="size-3.5 shrink-0" />
            </button>
        {/snippet}
        {#snippet children(close)}
            {#each items as item (item.value)}
                <button type="button" class="listbox-option" role="option" aria-selected={(current ?? '') === item.value ? 'true' : 'false'}
                    onclick={() => { onselect(item.value); close(); }}>
                    <span class={['truncate', item.value !== '' && 'font-mono text-[12px]']} title={item.label}>{item.label}</span>
                    {#if (current ?? '') === item.value}
                        <Reicon name="check" class="size-3.5 shrink-0" />
                    {/if}
                </button>
            {/each}
        {/snippet}
    </TableDropdown>
{/if}
