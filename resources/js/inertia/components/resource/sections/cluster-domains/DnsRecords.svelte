<script lang="ts">
    // livewire/project/cluster-application/domain-dns.blade.php (App\Support\ClusterDomainDns): the DNS status, the zone, and
    // the managed records of each hostname.
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import DnsDomainStatus from '@/components/ui/DnsDomainStatus.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { sectionRequest } from '../../section';
    import type { ClusterDomainsProps, DnsRecordRow } from './types';

    let { dnsRecords, canUpdate, url }: { dnsRecords: ClusterDomainsProps['dnsRecords']; canUpdate: boolean; url: string } = $props();

    const { addresses, rows } = $derived(dnsRecords);
    // Only a domain that a connected DNS provider manages needs a public address.
    const needsAddress = $derived(rows.some((row) => row.zones.length > 0));
    /** Addresses stay hidden until the user shows them, as on the Node page. */
    let shown = $state<Record<string, boolean>>({});
    let creating = $state<string | null>(null);

    const explanation = (status: DnsRecordRow['status']): string => ({
        Managed: 'The records exist.',
        Pending: 'Coolify creates the records.',
        'Choose a provider': 'Several DNS providers of the team manage this domain. Create the records in one of them.',
    } as Record<string, string>)[status] ?? 'Turn on automatic DNS for the token, or create the records with Create records.';

    async function createRecords(hostname: string, zoneId: number): Promise<void> {
        creating = `${hostname}|${zoneId}`;
        await sectionRequest(url, { hostname, zoneId });
        creating = null;
    }
</script>

{#snippet dots(className = 'tracking-widest')}<span class={className} aria-hidden="true">••••••••</span>{/snippet}

{#if rows.length > 0}
    <SettingsSection id="cluster-application-dns-records" title="DNS records" flush
        helper="Coolify creates an A or AAAA record for each public address of the ingress servers, when one connected DNS provider of the team manages the domain. It changes and deletes only records that it created.">
        {#if addresses.length === 0 && needsAddress}
            <div class="px-4 pt-4">
                <Callout type="warning" title="No public ingress address">
                    No ingress server of the cluster has a public IP address, so Coolify cannot create DNS records.
                    Coolify does not publish private addresses. Turn on ingress on a server with a public IP address
                    on the cluster's Servers tab.
                </Callout>
            </div>
        {/if}
        <div class="overflow-x-auto">
            <table class="w-full min-w-[48rem] table-fixed text-left text-sm">
                <thead class="text-[12px] uppercase tracking-wide text-neutral-500 dark:text-fg-dim">
                    <tr class="border-b border-neutral-200 dark:border-white/10">
                        <th class="w-[26%] px-4 py-2 font-medium">Domain</th>
                        <th class="w-[20%] px-4 py-2 font-medium">DNS provider</th>
                        <th class="w-[20%] px-4 py-2 font-medium">Records</th>
                        <th class="w-[20%] px-4 py-2 font-medium">Status</th>
                        <th class="w-[14%] px-4 py-2 text-right font-medium">Actions</th>
                    </tr>
                </thead>
                <tbody class="divide-y divide-neutral-200 dark:divide-white/10">
                    {#each rows as row (row.hostname)}
                        {@const isShown = shown[row.hostname] ?? false}
                        <tr class="align-top text-[13px] text-black dark:text-fg">
                            <td class="px-4 py-3"><span class="block truncate" title={row.hostname}>{row.hostname}</span></td>
                            <td class="px-4 py-3" style="overflow-wrap: anywhere; white-space: normal">
                                {#each row.zones as zone (zone.id)}
                                    <div>{zone.credential} · {zone.zone}</div>
                                    {#if !zone.automatic}
                                        <div class="text-[12px] text-neutral-500 dark:text-fg-dim">Automatic DNS is off</div>
                                    {/if}
                                {:else}
                                    <span class="text-neutral-500 dark:text-fg-dim"
                                        title="No connected DNS provider of the team manages this domain. Create the records at your DNS provider.">None</span>
                                {/each}
                            </td>
                            <td class="px-4 py-3" style="overflow-wrap: anywhere; white-space: normal">
                                {#if row.records.length > 0 || (row.zones.length === 0 && addresses.length > 0)}
                                    <!-- No title: ui/IconTooltip would keep its first text. -->
                                    <button type="button" class="icon-button float-right size-6!" onclick={() => (shown[row.hostname] = !isShown)}
                                        aria-label={isShown ? 'Hide addresses' : 'Show addresses'}>
                                        <Reicon name="eye" shown={!isShown} class="size-3.5" />
                                        <Reicon name="eye-off2" shown={isShown} class="size-3.5" />
                                    </button>
                                {/if}
                                {#each row.records as record (`${record.type}|${record.content}`)}
                                    <div class="flex flex-wrap items-center gap-x-2">
                                        <span class="font-mono text-[12px]">{record.type}
                                            {#if isShown}<span>{record.content}</span>{:else}{@render dots('tracking-widest text-neutral-400 dark:text-fg-faint')}{/if}</span>
                                        {#if !record.owned}
                                            <span class="text-[12px] text-neutral-500 dark:text-fg-dim">Existing record</span>
                                        {/if}
                                    </div>
                                {:else}
                                    <span class="text-neutral-500 dark:text-fg-dim">None</span>
                                {/each}
                                {#if row.records.length > 0 && row.missing.length > 0}
                                    <div class="text-[12px] text-neutral-500 dark:text-fg-dim">Missing: {#if isShown}<span>{row.missing.join(', ')}</span>{:else}{@render dots()}{/if}</div>
                                {/if}
                            </td>
                            <td class="px-4 py-3" style="overflow-wrap: anywhere; white-space: normal">
                                <DnsDomainStatus domain={row.dns} {addresses} hidden={!isShown} pulse={row.status === 'Pending'} />
                                {#if row.zones.length > 0 && row.status !== 'Failed'}
                                    <div class="pt-1 text-[12px] whitespace-normal text-neutral-500 dark:text-fg-dim">{explanation(row.status)}</div>
                                {/if}
                                {#if row.problem}
                                    <div class="pt-1 text-[12px] break-words whitespace-normal text-red-600 dark:text-red-400">{row.problem}</div>
                                {/if}
                            </td>
                            <td class="px-4 py-3 text-right">
                                {#if canUpdate && addresses.length > 0 && row.missing.length > 0 && row.status !== 'Pending' && row.zones.length > 0}
                                    <div class="flex flex-col items-end gap-1">
                                        {#each row.zones as zone (zone.id)}
                                            <Button onclick={() => createRecords(row.hostname, zone.id)} disabled={creating !== null}
                                                loading={creating === `${row.hostname}|${zone.id}`}>
                                                {row.zones.length > 1 ? `Create in ${zone.credential}` : 'Create records'}
                                            </Button>
                                        {/each}
                                    </div>
                                {/if}
                            </td>
                        </tr>
                    {/each}
                </tbody>
            </table>
        </div>
    </SettingsSection>
{/if}
