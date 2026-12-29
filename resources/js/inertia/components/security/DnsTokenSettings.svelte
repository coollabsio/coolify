<script lang="ts">
    // The capabilities and the DNS options of a DNS provider token, in the "New token" and the edit dialog.
    import Checkbox from '@/components/ui/Checkbox.svelte';

    let {
        provider, providerName, capabilities = $bindable(), automaticDns = $bindable(), proxiedDns = $bindable(),
        capabilitiesError, idPrefix = '', disabled = false,
    }: {
        provider: string;
        providerName: string;
        capabilities: string[];
        automaticDns: boolean;
        proxiedDns: boolean;
        capabilitiesError?: string;
        idPrefix?: string;
        /** Disables the DNS options. */
        disabled?: boolean;
    } = $props();

    // wire:model.live on the capabilities with Livewire updatedCapabilities(): Tunnel also selects DNS.
    function toggleCapability(capability: string, checked: boolean): void {
        const next = checked ? [...capabilities.filter((value) => value !== capability), capability] : capabilities.filter((value) => value !== capability);
        if (next.includes('tunnel') && !next.includes('dns')) {
            next.push('dns');
        }
        capabilities = next;
    }
</script>

{#if provider === 'cloudflare'}
    <fieldset>
        <legend class="text-sm font-medium text-black dark:text-fg">Capabilities</legend>
        <div class="mt-3 rounded-lg border border-neutral-200 p-1 dark:border-white/[0.08]">
            <Checkbox id="{idPrefix}dns-capability" label="DNS" domValue="dns" fullWidth disabled={capabilities.includes('tunnel')}
                checked={capabilities.includes('dns')} onchange={(checked) => toggleCapability('dns', checked)} />
            <p class="px-2.5 pb-2 text-[11px] text-neutral-500 dark:text-fg-dim">
                Manage Cloudflare DNS records.
            </p>
            <Checkbox id="{idPrefix}tunnel-capability" label="Cloudflare Tunnel" domValue="tunnel" fullWidth
                checked={capabilities.includes('tunnel')} onchange={(checked) => toggleCapability('tunnel', checked)} />
            <p class="px-2.5 pb-2 text-[11px] text-neutral-500 dark:text-fg-dim">
                Create and manage tunnels for server SSH. Needs DNS.
            </p>
        </div>
        {#if capabilitiesError}
            <span class="text-xs text-red-500">{capabilitiesError}</span>
        {/if}
    </fieldset>
{:else}
    <div class="rounded-lg border border-neutral-200 bg-neutral-50 p-3 text-[11px] leading-5 text-neutral-600 dark:border-white/[0.08] dark:bg-white/[0.025] dark:text-fg-dim">
        <div class="font-medium text-black dark:text-fg">Capability: DNS</div>
        <p>Manage {providerName} records.</p>
    </div>
{/if}

<div class="rounded-lg border border-neutral-200 p-1 dark:border-white/[0.08]">
    <Checkbox id="{idPrefix}automatic-dns" label="Automatically configure DNS" fullWidth {disabled} bind:checked={automaticDns} />
    <p class="px-2.5 pb-2 text-[11px] text-neutral-500 dark:text-fg-dim">
        Create DNS records automatically when a new domain has one unambiguous matching credential.
    </p>
</div>
{#if provider === 'cloudflare'}
    <div class="rounded-lg border border-neutral-200 p-1 dark:border-white/[0.08]">
        <Checkbox id="{idPrefix}proxied-dns" label="Proxy DNS records through Cloudflare" fullWidth {disabled} bind:checked={proxiedDns} />
        <p class="px-2.5 pb-2 text-[11px] text-neutral-500 dark:text-fg-dim">
            Create new DNS records with the Cloudflare proxy on (orange cloud), so the server IP is not public. Existing records keep their proxy status.
        </p>
    </div>
{/if}
