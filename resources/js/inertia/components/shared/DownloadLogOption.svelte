<script lang="ts">
    // The export menu option of the log viewers that loads a full log, with a spinner while it loads.
    let { label, downloading, onclick }: { label: string; downloading: boolean; onclick: () => void } = $props();
</script>

<button type="button" role="menuitem" {onclick} disabled={downloading}
    class={['listbox-option', downloading && 'opacity-50 cursor-not-allowed']}>
    {#if !downloading}
        <span class="flex-1 text-left">{label}</span>
    {:else}
        <span class="flex items-center gap-2">
            <svg class="w-4 h-4 animate-spin" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24">
                <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
                <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
            </svg>
            Downloading...
        </span>
    {/if}
</button>
