<script lang="ts">
    // livewire/node/internal-dns.blade.php (Livewire\Node\InternalDns).
    import NodeLayout from '@/components/cluster/NodeLayout.svelte';
    import type { NodeLayoutData } from '@/components/cluster/types';
    import DnsRecordRow, { type DnsRecord } from '@/components/node/DnsRecordRow.svelte';
    import RefreshButton from '@/components/node/RefreshButton.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { toast } from '@/lib/toast';

    let { nodeLayout, records }: { nodeLayout: NodeLayoutData; records: { error: string | null; endpoints: DnsRecord[] } } = $props();

    const columns = 'grid min-w-[850px] grid-cols-[minmax(15rem,1.8fr)_minmax(8rem,0.8fr)_minmax(10rem,1fr)_7rem_8rem] border-b border-neutral-200 px-4 py-2.5';

    function refreshed(): void {
        if (records.error) {
            toast('error', 'Error', records.error);
        } else {
            toast('success', 'Success', 'Internal DNS records refreshed.');
        }
    }
</script>

<NodeLayout {nodeLayout} activeMenu="internal-dns">
    <SettingsSection title="Internal DNS" flush
        helper="Private hostnames that workloads in this cluster use to reach each other. Records are shared by every server in the cluster.">
        {#snippet actions()}
            <RefreshButton title="Refresh DNS records" only={['records']} ondone={refreshed} />
        {/snippet}

        {#if records.error}
            <div class="p-4"><Callout type="warning" title="Internal DNS is unavailable">{records.error}</Callout></div>
        {:else if records.endpoints.length === 0}
            <div class="p-4">
                <Empty size="sm" title="No internal DNS records" description="Deploy a workload to publish its internal hostname." iconName="network" />
            </div>
        {:else}
            <div class="overflow-x-auto">
                <div class="{columns} text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:text-fg-faint">
                    <div>Hostname</div>
                    <div>Address</div>
                    <div>Server</div>
                    <div>Status</div>
                    <div>Last update</div>
                </div>
                {#each records.endpoints as record, index (`${record.hostname}-${record.address}-${index}`)}
                    <DnsRecordRow {record} class={columns} />
                {/each}
            </div>
        {/if}
    </SettingsSection>
</NodeLayout>
