<script lang="ts">
    // The "DNS entries" dialog of livewire/project/cluster-application/partials/domains.blade.php: the records to create at
    // a DNS provider that is not connected.
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import Dialog from '../domains/Dialog.svelte';
    import type { ClusterDomainsProps } from './types';

    let { open = $bindable(), ingress, hosts }: { open: boolean; ingress: ClusterDomainsProps['ingress']; hosts: string[] } = $props();
</script>

{#snippet copyCell(text: string, label: string)}
    <td class="px-3 py-2.5">
        <div class="flex min-w-0 items-center gap-1.5">
            <span class="min-w-0 break-all">{text}</span>
            <CopyButton value={text} {label} />
        </div>
    </td>
{/snippet}

<Dialog {open} title="DNS entries" class="flex w-full max-w-2xl flex-col overflow-hidden" onclose={() => (open = false)}>
    <div class="application-settings-section-body flex flex-col gap-4">
        <p class="text-sm leading-6 text-neutral-600 dark:text-fg-dim">
            Ingress servers of the cluster route HTTP traffic for these domains to this
            application. Create matching Type / Name / Value records at your DNS provider.
        </p>
        {#if ingress.addresses.length === 0}
            <Callout type="warning" title="No ingress server">
                This cluster has no ingress server, so the domains are not reachable yet.
                {#if ingress.nodesUrl}
                    <AppLink class="font-medium underline" href={ingress.nodesUrl}>Turn on ingress for a server</AppLink>.
                {/if}
            </Callout>
        {:else if hosts.length === 0}
            <Callout type="info" title="Nothing to configure">
                No domains are configured yet. Point an A record for each domain to one or more
                of these addresses:
                {ingress.addresses.join(', ')}
            </Callout>
        {:else}
            <div class="overflow-x-auto rounded-md border border-neutral-200 dark:border-coolgray-300">
                <table class="w-full min-w-[32rem] text-left text-sm">
                    <thead class="bg-neutral-50 text-[12px] uppercase tracking-wide text-neutral-500 dark:bg-coolgray-100 dark:text-fg-dim">
                        <tr>
                            <th class="px-3 py-2 font-medium">Type</th>
                            <th class="px-3 py-2 font-medium">Name</th>
                            <th class="px-3 py-2 font-medium">Value</th>
                        </tr>
                    </thead>
                    <tbody class="divide-y divide-neutral-200 dark:divide-coolgray-300">
                        {#each hosts as host (host)}
                            {#each ingress.addresses as address (address)}
                                <tr class="text-[13px] text-black dark:text-fg">
                                    <td class="px-3 py-2.5">A</td>
                                    {@render copyCell(host, 'Copy name')}
                                    {@render copyCell(address, 'Copy value')}
                                </tr>
                            {/each}
                        {/each}
                    </tbody>
                </table>
            </div>
        {/if}
        <p class="text-[12px] text-neutral-500 dark:text-fg-dim">
            {#if ingress.tls}
                When a domain points to the ingress servers, they get a Let's Encrypt certificate
                for it and redirect HTTP to HTTPS. Until then, they serve it over HTTP on port 80.
                Ports 80 and 443 must be open on the ingress servers.
            {:else}
                HTTPS is not available for this cluster: it needs the latest Sentinel on every server
                of the cluster and an ACME directory on this instance. Until then, ingress serves
                these domains over HTTP on port 80.
            {/if}
        </p>
        <div class="flex justify-end pt-2">
            <Button isHighlighted onclick={() => (open = false)}>Done</Button>
        </div>
    </div>
</Dialog>
