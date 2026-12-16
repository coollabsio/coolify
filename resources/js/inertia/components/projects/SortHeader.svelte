<script lang="ts">
    // components/table/sort-header.blade.php (Alpine variant): the first click sorts by `first`, the next click
    // flips the direction. An arrow shows the active direction.
    let {
        label,
        asc,
        desc,
        first = 'asc',
        sortBy = $bindable(),
        then,
        class: className = '',
    }: {
        label: string;
        asc: string;
        desc: string;
        first?: 'asc' | 'desc';
        sortBy: string;
        then?: () => void;
        class?: string;
    } = $props();

    const firstValue = $derived(first === 'desc' ? desc : asc);
    const otherValue = $derived(first === 'desc' ? asc : desc);
    const ariaBase = $derived(`Sort by ${label.toLowerCase()}`);
    const sorted = $derived(sortBy === asc || sortBy === desc);

    function click(): void {
        sortBy = sortBy === firstValue ? otherValue : firstValue;
        then?.();
    }
</script>

<button type="button" onclick={click}
    aria-label={ariaBase + (sortBy === asc ? ', sorted ascending' : sortBy === desc ? ', sorted descending' : '')}
    class={['table-sort-header group', className, sorted && 'is-sorted']}>
    <span class="truncate">{label}</span>
    <svg class={['table-sort-header-icon', sorted && 'is-visible', sortBy === desc && 'rotate-180']} viewBox="0 0 24 24"
        fill="none" stroke="currentColor" stroke-width="2.5" aria-hidden="true">
        <path stroke-linecap="round" stroke-linejoin="round" d="M6 15l6-6 6 6" />
    </svg>
</button>
