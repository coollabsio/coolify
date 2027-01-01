<script lang="ts" module>
    import type { StatusBadgeType } from './StatusBadge.svelte';

    export type DomainDns = {
        hostname: string;
        /** App\Enums\DomainDnsStatus with its label() and badgeType(). */
        status: 'automatic' | 'not_connected' | 'automatic_off' | 'manual';
        label: string;
        badgeType: StatusBadgeType;
        provider: string | null;
    };

    /** A public address of an ingress server and its DNS record type (dnsRecordTypeForIp()). */
    export type IngressAddress = { type: string; address: string };
</script>

<script lang="ts">
    // components/dns-domain-status.blade.php: who changes the DNS records of a domain, and the records to create.
    import type { ClassValue } from 'svelte/elements';
    import AppLink from './AppLink.svelte';
    import StatusBadge from './StatusBadge.svelte';

    let { domain, addresses = [], hidden = false, pulse = false, class: className = '' }: {
        domain: DomainDns;
        addresses?: IngressAddress[];
        /** Shows dots instead of the addresses (`masked` of the Blade component, while they are not shown). */
        hidden?: boolean;
        pulse?: boolean;
        class?: ClassValue;
    } = $props();
</script>

<div class={className}>
    <StatusBadge status={domain.label} type={domain.badgeType} {pulse} />
    {#if domain.status === 'not_connected'}
        <div class="pt-1 text-[12px] whitespace-normal text-neutral-500 dark:text-fg-dim">
            {domain.provider} serves this domain. Add a {domain.provider} token with automatic DNS in the
            <AppLink class="underline" href="/security/integration-tokens">DNS settings of the team</AppLink>, so Coolify changes the record. Until then, create the records yourself.
        </div>
    {:else if domain.status === 'manual'}
        <div class="pt-1 text-[12px] whitespace-normal text-neutral-500 dark:text-fg-dim">Create the records at your DNS provider.</div>
    {/if}
    {#if domain.status === 'not_connected' || domain.status === 'manual'}
        {#if addresses.length === 0}
            <div class="pt-1 text-[12px] whitespace-normal text-neutral-500 dark:text-fg-dim">No ingress server of the cluster has a public address yet.</div>
        {:else}
            <ul class="pt-1 font-mono text-[12px] text-neutral-700 dark:text-fg">
                {#each addresses as { type, address } (address)}
                    <li style="overflow-wrap: anywhere">{domain.hostname} {type}
                        {#if hidden}
                            <span class="tracking-widest text-neutral-400 dark:text-fg-faint" aria-hidden="true">••••••••</span>
                        {:else}
                            {address}
                        {/if}
                    </li>
                {/each}
            </ul>
        {/if}
    {/if}
</div>
