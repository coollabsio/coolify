<script lang="ts">
    // A flag cell of the environment variable tables: the check (data-table-cell-check) or the dash (data-table-cell-dash).
    // Props: on (boolean), class (extra classes, for example env-managed-desktop).
    let { on, class: className = '' }: { on: boolean; class?: string } = $props();
</script>

{#if on}
    <span class={[className, 'data-table-cell-check']}>
        <svg xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" stroke-width="2" stroke="currentColor" class="size-4">
            <path stroke-linecap="round" stroke-linejoin="round" d="m4.5 12.75 6 6 9-13.5" />
        </svg>
    </span>
{:else}
    <span class={[className, 'data-table-cell-dash']}>-</span>
{/if}
