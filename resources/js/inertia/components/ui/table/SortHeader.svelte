<script lang="ts">
    // components/table/sort-header.blade.php (Alpine variant): the first click sorts by `first`, the next click
    // flips the direction. An arrow shows the active direction. For a server-side sort (the `action` variant), pass the
    // current value as sortBy, run the request in `then`, and set `loading` while it runs: the header shows a spinner.
    export type TableSortHeaderProps = {
        label: string;
        asc: string;
        desc: string;
        first?: 'asc' | 'desc';
        sortBy: string;
        then?: () => void;
        loading?: boolean;
        class?: string;
    };

    let {
        label,
        asc,
        desc,
        first = 'asc',
        sortBy = $bindable(),
        then,
        loading = false,
        class: className = '',
    }: TableSortHeaderProps = $props();

    const firstValue = $derived(first === 'desc' ? desc : asc);
    const otherValue = $derived(first === 'desc' ? asc : desc);
    const ariaBase = $derived(`Sort by ${label.toLowerCase()}`);
    const sorted = $derived(sortBy === asc || sortBy === desc);

    function click(): void {
        sortBy = sortBy === firstValue ? otherValue : firstValue;
        then?.();
    }
</script>

<button type="button" onclick={click} aria-busy={loading || undefined}
    aria-label={ariaBase + (sortBy === asc ? ', sorted ascending' : sortBy === desc ? ', sorted descending' : '')}
    class={['table-sort-header group', className, sorted && 'is-sorted']}>
    <span class="truncate">{label}</span>
    <svg style:display={loading ? 'none' : null} class={['table-sort-header-icon', sorted && 'is-visible', sortBy === desc && 'rotate-180']} viewBox="0 0 24 24"
        fill="none" stroke="currentColor" stroke-width="2.5" aria-hidden="true">
        <path stroke-linecap="round" stroke-linejoin="round" d="M6 15l6-6 6 6" />
    </svg>
    {#if loading}
        <svg class="size-3 shrink-0 animate-spin" viewBox="0 0 24 24" fill="none" aria-hidden="true">
            <circle class="opacity-20" cx="12" cy="12" r="9" stroke="currentColor" stroke-width="3" />
            <path d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" stroke-width="3" stroke-linecap="round" />
        </svg>
    {/if}
</button>
