<script lang="ts">
    // components/table/toolbar.blade.php: an optional search field on the left, the other controls on the right.
    import type { Snippet } from 'svelte';
    import type { ClassValue } from 'svelte/elements';

    export type TableToolbarProps = { search?: Snippet; children?: Snippet; class?: ClassValue };

    let { search, children, class: className = '' }: TableToolbarProps = $props();
</script>

<div class={['table-toolbar flex flex-col gap-2 sm:flex-row sm:flex-wrap sm:items-center', className]}>
    {#if search}
        <div class="min-w-0 w-full flex-1 sm:max-w-md">{@render search()}</div>
    {/if}
    <div class="flex flex-wrap items-center gap-2 sm:ml-auto">{@render children?.()}</div>
</div>
