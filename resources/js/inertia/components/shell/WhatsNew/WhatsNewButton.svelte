<script lang="ts">
    // The account-menu trigger of livewire/settings-dropdown.blade.php (trigger="account-menu").
    import { unreadCount } from './whatsNew.svelte';

    let { onopen }: { onopen: () => void } = $props();

    const count = $derived(unreadCount());
</script>

<div class="w-full">
    <button onclick={onopen} type="button" class="listbox-option relative w-full text-left">
        <span class="flex items-center gap-2">
            <svg class="size-4 opacity-80" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8"
                    d="M9.813 15.904 9 18.75l-.813-2.846a4.5 4.5 0 0 0-3.091-3.091L2.25 12l2.846-.813a4.5 4.5 0 0 0 3.091-3.091L9 5.25l.813 2.846a4.5 4.5 0 0 0 3.091 3.091L15.75 12l-2.846.813a4.5 4.5 0 0 0-3.091 3.091ZM18.259 8.715 18 9.75l-.259-1.035a3.375 3.375 0 0 0-2.456-2.456L14.25 6l1.035-.259a3.375 3.375 0 0 0 2.456-2.456L18 2.25l.259 1.035a3.375 3.375 0 0 0 2.456 2.456L21.75 6l-1.035.259a3.375 3.375 0 0 0-2.456 2.456Z" />
            </svg>
            What's New
        </span>
        {#if count > 0}
            <span class="ml-auto flex h-4 min-w-4 items-center justify-center rounded-full bg-error px-1 text-[10px] text-white"
                aria-label="{count} unread changelog {count === 1 ? 'entry' : 'entries'}">
                {count > 9 ? '9+' : count}
            </span>
        {/if}
    </button>
</div>
