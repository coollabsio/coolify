<script lang="ts">
    // The DNS menu of livewire/project/shared/cloudflare-autoconfigure.blade.php: check all DNS, Cloudflare
    // Domain Connect (Coolify Cloud only), and the manual DNS records.
    import { anchorMenu } from '@/lib/anchorMenu';
    import Reicon from '@/components/ui/Reicon.svelte';

    let { showCheckAllDns, domainConnectAvailable, checking, oncheckall, oncloudflare, onmanual }: {
        showCheckAllDns: boolean;
        domainConnectAvailable: boolean;
        checking: boolean;
        oncheckall: () => void;
        oncloudflare: () => void;
        onmanual: () => void;
    } = $props();

    let open = $state(false);
    let root = $state<HTMLDivElement>();

    function choose(action: () => void): void {
        open = false;
        action();
    }
</script>

<svelte:window onclick={(event) => open && !root?.contains(event.target as Node) && (open = false)} />

<div bind:this={root} class="relative">
    <button type="button" class="button" onclick={() => (open = !open)} aria-haspopup="menu" aria-expanded={open}
        title="DNS checks and records for this server">
        <Reicon name="globe" class="size-3.5" />
        DNS
        <span class={['inline-flex transition-transform', open && 'rotate-180']}>
            <svg xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" stroke-width="2" stroke="currentColor" class="size-3.5 shrink-0 opacity-60">
                <path stroke-linecap="round" stroke-linejoin="round" d="m8 9 4-4 4 4m0 6-4 4-4-4" />
            </svg>
        </span>
    </button>
    {#if open}
        <div role="menu" use:anchorMenu class="listbox-panel z-[90]! w-56! min-w-56!">
            {#if showCheckAllDns}
                <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" disabled={checking} onclick={() => choose(oncheckall)}>
                    <Reicon name="refresh" class="size-3.5 shrink-0 opacity-70" />
                    Check all DNS
                </button>
            {/if}
            {#if domainConnectAvailable}
                <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" onclick={() => choose(oncloudflare)}>
                    <Reicon name="globe" class="size-3.5 shrink-0 opacity-70" />
                    Cloudflare
                </button>
            {/if}
            <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" onclick={() => choose(onmanual)}>
                <Reicon name="documentation" class="size-3.5 shrink-0 opacity-70" />
                Manual records
            </button>
        </div>
    {/if}
</div>
