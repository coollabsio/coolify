<script lang="ts">
    // The "Alpha" pill next to the version: every Svelte page is the new interface, which is in alpha. It opens
    // Appearance, where the user can switch back to the classic interface. HandleInertiaRequests::share() hides it
    // on local installs, which have the Livewire/Svelte dev pill (components/ui-stack-hint.blade.php) instead.
    import { page } from '@inertiajs/svelte';
    import AlphaBadge from '@/components/ui/AlphaBadge.svelte';
    import { visit } from '@/lib/shell.svelte';

    const shown = $derived(Boolean((page.props as { uiAlphaBadge?: boolean }).uiAlphaBadge));
</script>

{#if shown}
    <a href="/profile/appearance" use:visit title="New interface (alpha). Switch back to the classic interface in Appearance."
        class="flex shrink-0 items-center self-center transition-opacity hover:opacity-80">
        <AlphaBadge />
    </a>
{/if}
