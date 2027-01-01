<script lang="ts">
    // livewire/node-cluster/sections/nodes.blade.php.
    import ClusterLayout from '@/components/cluster/ClusterLayout.svelte';
    import SentinelUpgradeLog, { type SentinelUpgradeLogEntry } from '@/components/cluster/SentinelUpgradeLog.svelte';
    import ServerRow, { type ClusterServer } from '@/components/cluster/ServerRow.svelte';
    import type { ClusterPageProps } from '@/components/cluster/types';
    import { sectionRequest } from '@/components/resource/section';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Listbox, { type ListboxOption } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { visit } from '@/lib/shell.svelte';

    let { clusterLayout, canUpdate, actionUrl, data }: ClusterPageProps & {
        data: {
            canCreateNode: boolean;
            createNodeUrl: string;
            hasNoOnlineIngressNode: boolean;
            hasPendingNodes: boolean;
            routedWorkloadsCount: number;
            ingressNodesCount: number;
            nodes: ClusterServer[];
            availableNodes: ListboxOption[];
            sentinelUpgrade: { isRunning: boolean; canStart: boolean; version: string | null; nodesCount: number; reconnectTimeout: string; log: SentinelUpgradeLogEntry[] };
        };
    } = $props();

    const canAddServer = $derived(canUpdate && data.availableNodes.length > 0);
    const hasActions = $derived(data.canCreateNode || data.sentinelUpgrade.canStart || canAddServer);

    let addOpen = $state(false);
    let nodeUuid = $state('');
    let nodeError = $state<string>();
    let adding = $state(false);

    // An upgrade was queued on this page: its first operation can start later, so poll for two minutes.
    let upgradeQueued = $state(false);
    let upgradeTimer: ReturnType<typeof setTimeout> | undefined;
    $effect(() => () => clearTimeout(upgradeTimer));
    const pollsUpgrade = $derived(data.sentinelUpgrade.isRunning || upgradeQueued);

    async function run<T>(action: string, payload: Record<string, unknown> = {}) {
        return sectionRequest<T>(`${actionUrl}/${action}`, payload, { reload: ['data', 'clusterLayout'] });
    }

    async function addServer(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        adding = true;
        const { errors, body } = await run<{ assigned: boolean }>('servers', { nodeUuid });
        adding = false;
        nodeError = errors.nodeUuid;
        if (body?.assigned) {
            nodeUuid = '';
            addOpen = false;
        }
    }

    async function upgradeSentinel(): Promise<true> {
        const { body } = await run<{ queued: boolean }>('sentinel/upgrade');
        if (body?.queued) {
            clearTimeout(upgradeTimer);
            upgradeQueued = true;
            upgradeTimer = setTimeout(() => (upgradeQueued = false), 120_000);
        }
        return true;
    }
</script>

{#snippet actions()}
    {#if data.sentinelUpgrade.canStart}
        <ModalConfirmation title="Upgrade Sentinel in this cluster?" buttonTitle="Upgrade Sentinel"
            actions={[
                `Sentinel ${data.sentinelUpgrade.version} is installed over SSH on ${data.sentinelUpgrade.nodesCount} ${data.sentinelUpgrade.nodesCount === 1 ? 'server' : 'servers'}, one at a time.`,
                'Each server must reconnect to Coolify before the next one starts.',
                `If a server does not reconnect within ${data.sentinelUpgrade.reconnectTimeout}, its previous version is restored over SSH and the upgrade stops.`,
            ]}
            confirmWithText={false} confirmWithPassword={false} step2ButtonText="Upgrade Sentinel"
            warningMessage="The control connection of each server drops briefly while Sentinel restarts." onsubmit={upgradeSentinel} />
    {/if}
    {#if data.canCreateNode}
        <a class="button" href={data.createNodeUrl} use:visit>
            <Reicon name="plus" class="size-3.5" />
            Connect new server
        </a>
    {/if}
    {#if canAddServer}
        <ModalInput title="Add server to cluster" bind:open={addOpen}>
            {#snippet content()}
                <button type="button" class="button button-highlighted">
                    <Reicon name="plus" class="size-3.5" />
                    Add server
                </button>
            {/snippet}
            <form onsubmit={addServer} class="flex flex-col gap-4">
                <Listbox id="nodeUuid" label="Server" placeholder="Select a server" required portal options={data.availableNodes} bind:value={nodeUuid} error={nodeError} />
                <div class="flex justify-end">
                    <Button type="submit" isHighlighted loading={adding}>Add server</Button>
                </div>
            </form>
        </ModalInput>
    {/if}
{/snippet}

<ClusterLayout {clusterLayout} activeMenu="nodes" polling={data.hasPendingNodes || pollsUpgrade}>
    <SettingsSection id="node-cluster-nodes-section" title="Servers" helper="Servers in this cluster share an encrypted private network." flush
        actions={hasActions ? actions : undefined}>
        {#if data.hasNoOnlineIngressNode}
            <div class="border-b border-neutral-200 p-4 dark:border-white/[0.08]">
                <Callout type="danger" title="No ingress server is online">
                    The domains of this cluster are down. Select Turn on ingress for an online server, and Turn off ingress for the offline one. Coolify updates the DNS records that it manages. Point your other DNS records to the new ingress server.
                </Callout>
            </div>
        {/if}

        {#if data.nodes.length === 0}
            <div class="p-4">
                <Empty size="sm" title="No servers in this cluster" description="Add a server to start the private network." iconName="servers"
                    children={data.canCreateNode ? connectAction : undefined} />
            </div>
        {:else}
            <div class="overflow-x-auto">
                <div class="grid min-w-[720px] grid-cols-[minmax(0,1fr)_7rem_7rem_9rem_9rem_2.5rem] items-center gap-3 px-4 border-b border-neutral-200 bg-neutral-50 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                    <div>Server</div>
                    <div>Status</div>
                    <div>Network</div>
                    <div>Ingress</div>
                    <div>Builds</div>
                    <div></div>
                </div>
                {#each data.nodes as node (node.uuid)}
                    <ServerRow {node} {canUpdate} routedWorkloadsCount={data.routedWorkloadsCount} ingressNodesCount={data.ingressNodesCount}
                        onaction={async (action, payload) => { await run(`servers/${node.uuid}/${action}`, payload); }} />
                {/each}
            </div>
        {/if}

        {#if data.sentinelUpgrade.log.length > 0 || pollsUpgrade}
            <SentinelUpgradeLog entries={data.sentinelUpgrade.log} />
        {/if}
    </SettingsSection>
</ClusterLayout>

{#snippet connectAction()}
    <a class="button button-highlighted" href={data.createNodeUrl} use:visit>
        <Reicon name="plus" class="size-3.5" />
        Connect new server
    </a>
{/snippet}
