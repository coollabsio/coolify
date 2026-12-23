<script lang="ts">
    // livewire/traffic/_sort-header.blade.php: one sortable column header of a traffic list.
    import type { TrafficTable, TrafficRow } from './trafficTable.svelte';

    let { table, column, label, class: className = '', title = null, text = false, dir = null }: {
        table: TrafficTable<TrafficRow>;
        /** The key in the `sort` values of the rows. */
        column: string;
        label: string;
        /** Width and responsive classes; a column that hides on small screens passes `hidden <bp>:inline-flex`. */
        class?: string;
        title?: string | null;
        /** A text column: left-aligned, first sort ascending. */
        text?: boolean;
        /** The first sort direction, when it differs from the default of the alignment. */
        dir?: 'asc' | 'desc' | null;
    } = $props();

    const firstDir = $derived(dir ?? (text ? 'asc' : 'desc'));
    // `hidden` and `inline-flex` on one element conflict, so add the display only when the caller sets none.
    const display = $derived(className.includes('hidden') ? '' : 'inline-flex');
    const sorted = $derived(table.sortedBy(column));
</script>

<button type="button" onclick={() => table.sortBy(column, firstDir)}
    title={title ?? `Sort by ${label.toLowerCase()}`}
    aria-label={`Sort by ${label.toLowerCase()}` + (sorted ? `, sorted ${sorted === 'asc' ? 'ascending' : 'descending'}` : '')}
    class="group {display} items-center gap-1 whitespace-nowrap rounded-sm transition-colors hover:text-black focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-accent dark:hover:text-fg {text ? 'justify-start text-left' : 'flex-row-reverse justify-start text-right'} {className} {sorted ? 'text-black dark:text-fg' : ''}">
    <span>{label}</span>
    <svg class={['size-3 shrink-0 transition-[opacity,transform]', sorted ? 'opacity-100' : 'opacity-0 group-hover:opacity-50', sorted === 'asc' && 'rotate-180']}
        viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" aria-hidden="true">
        <path stroke-linecap="round" stroke-linejoin="round" d="M6 9l6 6 6-6" />
    </svg>
</button>
