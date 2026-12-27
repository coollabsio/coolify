<script lang="ts">
    // The dialogs of cloudflare-autoconfigure.blade.php (Configure DNS on Cloudflare, DNS entries) and
    // dns-provider-management.blade.php (Configure DNS through a connected DNS provider).
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import ExternalLink from '@/components/ui/ExternalLink.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { toast } from '@/lib/toast';
    import { copyText } from '../../../../../clipboard.js';
    import type { DomainsClient } from './client.svelte';
    import Dialog from './Dialog.svelte';
    import type { DnsHint, DnsView } from './types';

    let { view, client, checkAllUrl }: {
        view: DnsView;
        client: DomainsClient;
        /** The check-dns endpoint of the section (Recheck checks all domains). */
        checkAllUrl: string;
    } = $props();

    const busy = $derived(client.busy);

    /** The "Add with ..." providers of a record: proposals of a public address that Coolify does not manage yet. */
    const recordProviders = (record: DnsHint) =>
        record.isPublic ? client.proposals.filter((proposal) => proposal.hostname === record.name && !proposal.managed) : [];
    const hintsWithoutPublicAddress = $derived(client.proposals.length > 0 && view.dnsHints.some((record) => !record.isPublic));

    let copied = $state(false);

    async function copyAll(): Promise<void> {
        try {
            await copyText(view.dnsCopyText);
            copied = true;
            setTimeout(() => (copied = false), 2000);
        } catch {
            toast('warning', 'Could not copy to clipboard.');
        }
    }

    const recheck = (): Promise<void> => client.recheckDnsRecords(checkAllUrl);
</script>

<Dialog open={client.cloudflareOpen} title="Configure DNS on Cloudflare" class="flex w-full max-w-lg flex-col overflow-hidden"
    onclose={() => (client.cloudflareOpen = false)}>
    <div class="application-settings-section-body flex flex-col gap-4">
        <p class="text-sm leading-6 text-neutral-600 dark:text-fg-dim">
            Opens Cloudflare Domain Connect for every domain on this resource, with A records
            prefilled to this server’s IP. Authorize each change in Cloudflare.
        </p>

        <div>
            <p class="mb-1.5 text-sm font-medium text-black dark:text-white">Domains</p>
            <ul class="max-h-40 space-y-1 overflow-y-auto rounded-md border border-neutral-200 bg-neutral-50 px-3 py-2 font-mono text-[13px] text-black dark:border-coolgray-300 dark:bg-coolgray-100 dark:text-fg">
                {#each client.cloudflareHosts as host (host)}
                    <li>{host}</li>
                {/each}
            </ul>
        </div>

        <Input label="Server IP (A record target)" value={view.cloudflare.ip} readonly
            helper="This IP is taken from the destination server." />

        <div class="flex flex-wrap items-center justify-end gap-2 pt-2">
            <Button onclick={() => (client.cloudflareOpen = false)}>Cancel</Button>
            <Button isHighlighted loading={busy === 'applyCloudflareAutoconfigure'} onclick={() => client.applyCloudflare()}>
                Open Cloudflare
                <ExternalLink class="size-3 opacity-70" />
            </Button>
        </div>
    </div>
</Dialog>

<Dialog open={client.recordsOpen} title="DNS entries" class="flex w-full max-w-2xl flex-col overflow-hidden" onclose={() => (client.recordsOpen = false)}>
    <div class="application-settings-section-body flex flex-col gap-4">
        <p class="text-sm leading-6 text-neutral-600 dark:text-fg-dim">
            Hosts that still need DNS at your provider (working domains are omitted). Create matching
            Type / Name / Value records so traffic reaches this server.
        </p>

        {#if !view.serverIp && view.dnsHints.length === 0}
            <Callout type="warning" title="No server IP">
                Could not determine a public IP for this destination. Set the server IP (or instance public IPv4 for localhost) first.
            </Callout>
        {:else if view.dnsHints.length === 0}
            <Callout type="info" title="Nothing to configure">
                No pending DNS entries. All listed domains already resolve correctly, or no domains are configured yet.
                Use Recheck after changing DNS.
            </Callout>
        {:else}
            {#if hintsWithoutPublicAddress}
                <Callout type="warning" title="No public IP">{view.noPublicAddressMessage}</Callout>
            {/if}
            <div class="overflow-x-auto rounded-md border border-neutral-200 dark:border-coolgray-300">
                <table class="w-full min-w-[32rem] text-left text-sm">
                    <thead class="bg-neutral-50 text-[12px] uppercase tracking-wide text-neutral-500 dark:bg-coolgray-100 dark:text-fg-dim">
                        <tr>
                            <th class="px-3 py-2 font-medium">Type</th>
                            <th class="px-3 py-2 font-medium">Name</th>
                            <th class="px-3 py-2 font-medium">Value</th>
                            <th class="px-3 py-2 font-medium"><span class="sr-only">Action</span></th>
                        </tr>
                    </thead>
                    <tbody class="divide-y divide-neutral-200 dark:divide-coolgray-300">
                        {#each view.dnsHints as record (`${record.type}|${record.name}|${record.value}`)}
                            <tr class="text-[13px] text-black dark:text-fg">
                                <td class="px-3 py-2.5">{record.type}</td>
                                <td class="px-3 py-2.5">
                                    <div class="flex min-w-0 items-center gap-1.5">
                                        <span class="min-w-0 break-all">{record.name}</span>
                                        <CopyButton value={record.name} label="Copy name" />
                                    </div>
                                </td>
                                <td class="px-3 py-2.5">
                                    <div class="flex min-w-0 items-center gap-1.5">
                                        <span class="min-w-0 break-all">{record.value}</span>
                                        <CopyButton value={record.value} label="Copy value" />
                                    </div>
                                </td>
                                <td class="px-3 py-2.5 text-right">
                                    {#each recordProviders(record) as provider (provider.zoneId)}
                                        <Button authDisabled={!view.canUpdate} disabled={!view.canUpdate} loading={busy === 'createManagedDnsRecord'}
                                            onclick={() => client.createDnsRecord(record.name, provider.zoneId, record.value)}>
                                            Add with {provider.credential}
                                        </Button>
                                    {/each}
                                </td>
                            </tr>
                        {/each}
                    </tbody>
                </table>
            </div>

            {#if view.dnsCopyText}
                <div class="flex flex-wrap items-center justify-between gap-2">
                    <p class="text-[12px] text-neutral-500 dark:text-fg-dim">
                        {view.dnsHints.length}
                        {view.dnsHints.length === 1 ? 'entry' : 'entries'}
                        · BIND zone format
                    </p>
                    <button type="button" class="button shrink-0" title="Copy as BIND-compatible zone file" onclick={copyAll}>
                        <span>{copied ? 'Copied' : 'Copy all'}</span>
                    </button>
                </div>
            {/if}
        {/if}

        <div class="flex flex-wrap items-center justify-between gap-2 pt-2">
            <Button onclick={recheck} title="Recheck DNS"
                loading={busy === 'recheckDnsRecordsInModal' || busy === 'checkAllDns' || (busy ?? '').startsWith('checkDomainDns')}>
                <Reicon name="refresh" class="size-3.5" />
                Recheck
            </Button>
            <Button isHighlighted onclick={() => (client.recordsOpen = false)}>Done</Button>
        </div>
    </div>
</Dialog>

<Dialog open={client.dnsProviderOpen} title="Configure DNS" class="flex w-full max-w-2xl flex-col overflow-hidden" onclose={() => (client.dnsProviderOpen = false)}>
    <div class="application-settings-section-body flex flex-col gap-3">
        <p class="text-sm text-neutral-600 dark:text-fg-dim">Coolify matched each hostname to a zone available through your connected DNS credentials.</p>
        {#if client.proposals.some((proposal) => !proposal.target)}
            <Callout type="warning" title="No public IP">{view.noPublicAddressMessage}</Callout>
        {/if}
        {#each client.proposals as proposal (`${proposal.hostname}|${proposal.zoneId}`)}
            {@const conflict = client.dnsConflict(proposal)}
            <div class="flex flex-col gap-3 rounded-lg border border-neutral-200 p-3 dark:border-white/[0.08] sm:flex-row sm:items-center sm:justify-between">
                <div class="min-w-0 text-sm"><div class="truncate font-medium text-black dark:text-fg">{proposal.hostname}</div>
                    <div class="text-xs text-neutral-500 dark:text-fg-dim">{proposal.credential} · {proposal.zone}{#if proposal.target} · {proposal.target}{/if}</div>
                </div>
                {#if conflict}
                    <div class="flex flex-col items-end gap-2 text-xs"><span class="text-red-600 dark:text-red-400">Currently {conflict.current}</span>
                        <ModalConfirmation title="Replace conflicting DNS record?" isErrorButton buttonTitle="Replace record"
                            actions={[`Replace ${proposal.hostname} value ${conflict.current} with ${conflict.proposed}`, 'Coolify will manage the replaced record.']}
                            confirmWithPassword={false} confirmWithText={false} step2ButtonText="Replace record" authDisabled={!view.canUpdate}
                            onsubmit={async () => { await client.replaceDnsRecord(proposal.hostname, proposal.zoneId); return true; }} />
                    </div>
                {:else if proposal.managed}
                    <StatusBadge status="Managed by Coolify" type="success" />
                {:else if !proposal.target}
                    <span class="text-xs text-neutral-500 dark:text-fg-dim">Add manually</span>
                {:else}
                    <Button isHighlighted authDisabled={!view.canUpdate} disabled={!view.canUpdate} loading={busy === 'createManagedDnsRecord'}
                        onclick={() => client.createDnsRecord(proposal.hostname, proposal.zoneId)}>Create DNS record</Button>
                {/if}
            </div>
        {/each}
    </div>
</Dialog>
