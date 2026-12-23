<script lang="ts">
    // components/two-factor-badge.blade.php
    let { enabled = false }: { enabled?: boolean } = $props();
</script>

<span title={enabled ? 'Two-factor authentication is enabled for this account.' : 'This account is not protected by two-factor authentication.'}
    class={['inline-flex items-center', enabled ? 'text-green-600 dark:text-green-400' : 'text-neutral-400 dark:text-fg-faint']}>
    {#if enabled}
        <svg class="size-4 shrink-0" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24"
            stroke-width="1.5" stroke="currentColor" aria-hidden="true">
            <path stroke-linecap="round" stroke-linejoin="round"
                d="M9 12.75 11.25 15 15 9.75m-3-7.036A11.959 11.959 0 0 1 3.598 6 11.99 11.99 0 0 0 3 9.749c0 5.592 3.824 10.29 9 11.622 5.176-1.332 9-6.03 9-11.622 0-1.31-.21-2.571-.598-3.751h-.152c-3.196 0-6.1-1.248-8.25-3.285Z" />
        </svg>
    {:else}
        <span class="text-[12px]" aria-hidden="true">Off</span>
    {/if}
    <span class="sr-only">Two-factor authentication is {enabled ? 'enabled' : 'disabled'}</span>
</span>
