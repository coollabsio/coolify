<script lang="ts" module>
    import type { ListboxOption } from '@/components/ui/Listbox.svelte';

    type ClusterMoveView = {
        id: number;
        status: 'running' | 'completed' | 'failed';
        step: string;
        error: string | null;
        log: string;
        lostSettings: string[];
        target: { isStack: boolean; name: string; url: string } | null;
        deletesOn: string | null;
        deletesIn: string | null;
        /** The v4 proxy still forwards the domains. */
        forward: { minimumHours: number; deletesAfterStop: string } | null;
        missingDns: { hostname: string; missing: string[] }[];
        canMoveBack: boolean;
    };

    /** MoveToClusterController::props(). */
    export type MoveToClusterProps = {
        /** The latest move, null when it does not matter for the card (none, moved back, purged). */
        move: ClusterMoveView | null;
        environmentId: string;
        clusters: { value: string; label: string; nodes: ListboxOption[] }[];
        environmentOptions: ListboxOption[];
        maxKeepDays: number;
        urls: { check: string; move: string; moveBack: string; stopForwarding: string; status: string };
    };
</script>

<script lang="ts">
    // livewire/project/shared/move-to-cluster.blade.php (Sections\MoveToClusterController): select the cluster, the
    // environment, and a server, check, and move. Shows the steps of a running move, and Move back while the v4
    // resource is kept.
    import { onDestroy, untrack } from 'svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import DnsDomainStatus, { type DomainDns, type IngressAddress } from '@/components/ui/DnsDomainStatus.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ExperimentalIcon from '@/components/ui/ExperimentalIcon.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { sectionRequest } from './section';

    type Check = {
        reasons: string[];
        lostSettings: string[];
        domainDns: DomainDns[];
        manualDnsDomains: string[];
        ingressAddresses: IngressAddress[];
        hasAutomaticOff: boolean;
    };

    let { cluster: card }: { cluster: MoveToClusterProps } = $props();

    let move = $derived(card.move);
    // svelte-ignore state_referenced_locally
    let clusterId = $state<string | null>(card.clusters[0]?.value ?? null);
    // svelte-ignore state_referenced_locally
    let environmentId = $state<string | null>(card.environmentId);
    let nodeId = $state<string | null>(null);
    /** Null until the user runs the check, and after each change of the selection. */
    let check = $state<Check | null>(null);
    let checking = $state(false);

    const nodeOptions = $derived(card.clusters.find((cluster) => cluster.value === clusterId)?.nodes ?? []);
    const passed = $derived(check !== null && check.reasons.length === 0);
    const selection = $derived({ clusterId, environmentId, nodeId });

    async function runCheck(): Promise<void> {
        const checked = selection;
        checking = true;
        const result = await sectionRequest<{ check?: Check }>(card.urls.check, checked, { reload: [] });
        checking = false;
        // A selection that changed during the check needs a new check.
        if (result.body?.check && checked === selection) {
            check = result.body.check;
        }
    }

    async function startMove(): Promise<true> {
        const result = await sectionRequest<{ reasons?: string[]; toasts?: { type: string }[] }>(card.urls.move, selection);
        if (result.body?.reasons) {
            check = { reasons: result.body.reasons, lostSettings: [], domainDns: [], manualDnsDomains: [], ingressAddresses: [], hasAutomaticOff: false };
        } else if (result.body?.toasts?.some((item) => item.type === 'success')) {
            check = null;
        }
        return true;
    }

    async function post(url: string): Promise<true> {
        await sectionRequest(url);
        return true;
    }

    // wire:poll.3s while the move runs. A hidden tab does not poll.
    let destroyed = false;
    onDestroy(() => (destroyed = true));
    $effect(() => {
        if (move?.status !== 'running') {
            return;
        }
        const url = untrack(() => card.urls.status);
        let busy = false;
        const timer = setInterval(async () => {
            if (busy || document.hidden) {
                return;
            }
            busy = true;
            try {
                const response = await fetch(url, { credentials: 'same-origin', headers: { Accept: 'application/json', 'X-Requested-With': 'XMLHttpRequest' } });
                if (response.ok && !destroyed) {
                    move = ((await response.json()) as { move: ClusterMoveView | null }).move;
                }
            } catch {
                // The next poll tries again.
            } finally {
                busy = false;
            }
        }, 3000);

        return () => clearInterval(timer);
    });
</script>

{#snippet badges()}
    <ExperimentalIcon class="self-center" />
{/snippet}

<div>
    <SettingsSection id="move-to-cluster-section" title="Move to cluster" {badges}
        helper="Create this resource on a cluster with its settings and data, then stop it here. It stays stopped for 7 days, so you can move it back.">
        {#if move && move.status !== 'failed'}
            <div class="flex flex-col gap-3">
                {#if move.status === 'running'}
                    <Callout type="info" title="The move runs">
                        Step: {move.step}. The downtime starts when the v4 resource stops.
                    </Callout>
                {:else}
                    <Callout type="success" title="Moved to the cluster">
                        The v4 resource is stopped.
                        {#if move.forward}
                            Coolify deletes it and its volumes when the DNS records of the domains point to the cluster, or when you stop forwarding, at the latest on {move.deletesOn}.
                        {:else}
                            Coolify deletes it and its volumes {move.deletesIn}.
                        {/if}
                    </Callout>
                {/if}

                {#if move.target}
                    <div>
                        <AppLink class="button" href={move.target.url}>{move.target.isStack ? 'Open the cluster stack' : 'Open the cluster resource'}</AppLink>
                    </div>
                {/if}

                {#if move.missingDns.length > 0}
                    <Callout type="warning" title="Change these DNS records">
                        Point each domain to the ingress servers of the cluster, with an A or AAAA record for each address:
                        <ul class="mt-1 list-disc pl-5">
                            {#each move.missingDns as hostname, index (index)}
                                <li><code>{hostname.hostname}</code> → {hostname.missing.join(', ')}</li>
                            {/each}
                        </ul>
                    </Callout>
                {/if}

                {#if move.lostSettings.length > 0}
                    <p class="text-[13px] text-neutral-500 dark:text-fg-dim">
                        Not moved: {move.lostSettings.join(', ')}.
                    </p>
                {/if}

                {#if move.forward}
                    <Callout type="info" title="The v4 proxy forwards the domains">
                        Clients with an old DNS answer still reach the cluster through the proxy of the v4 server. The forward ends when every domain points only to the cluster, at the earliest {move.forward.minimumHours} hours after the move, or when the v4 resource is deleted.
                        A domain behind the Cloudflare proxy never points to the cluster in DNS: click Stop forwarding when you changed its record.
                    </Callout>
                    <div class="flex justify-end">
                        <ModalConfirmation title="Stop forwarding?" buttonTitle="Stop forwarding" confirmWithText={false} confirmWithPassword={false}
                            step2ButtonText="Stop forwarding"
                            actions={[
                                'The proxy of the v4 server no longer sends the domains to the cluster.',
                                'Clients that still use the address of the v4 server get an error until their DNS answer expires.',
                                `Coolify no longer waits for the DNS change, and deletes the v4 resource ${move.forward.deletesAfterStop}`,
                            ]}
                            onsubmit={() => post(card.urls.stopForwarding)} />
                    </div>
                {/if}

                <pre class="max-h-60 overflow-auto rounded bg-neutral-100 p-2 text-xs dark:bg-white/[0.04]">{move.log}</pre>

                {#if move.canMoveBack}
                    <div class="flex justify-end">
                        <ModalConfirmation title="Move back?" buttonTitle="Move back" confirmWithText={false} confirmWithPassword={false} step2ButtonText="Move back"
                            actions={[
                                'The v4 resource starts again with its data as it was before the move.',
                                'The cluster resource stops, and the domains go back to the v4 resource.',
                                'Data written on the cluster after the move is not copied back.',
                            ]}
                            onsubmit={() => post(card.urls.moveBack)} />
                    </div>
                {/if}
            </div>
        {:else}
            {#if move}
                <Callout type="danger" title="The last move failed">
                    {move.error}
                    {#if move.target?.isStack}
                        <p class="text-[13px] text-neutral-500 dark:text-fg-dim">
                            Cluster stack:
                            <AppLink class="underline" href={move.target.url}>{move.target.name}</AppLink>
                        </p>
                    {:else if move.target}
                        The cluster resource {move.target.name} stays; delete it before you try again.
                    {/if}
                </Callout>
            {/if}

            {#if card.clusters.length === 0}
                <Empty size="sm" title="No clusters" description="Create a cluster with at least one server first." iconName="servers" />
            {:else}
                <div class="grid gap-4 md:grid-cols-3">
                    <Listbox id="move-to-cluster-cluster" label="Cluster" options={card.clusters} portal
                        bind:value={() => clusterId, (value: ListboxValue) => (clusterId = String(value))}
                        onchange={() => { nodeId = null; check = null; }} />
                    <Listbox id="move-to-cluster-environment" label="Project and environment" options={card.environmentOptions} portal searchable
                        bind:value={() => environmentId, (value: ListboxValue) => (environmentId = String(value))}
                        onchange={() => { check = null; }} />
                    <Listbox id="move-to-cluster-node" label="Server" options={nodeOptions} portal
                        bind:value={() => nodeId, (value: ListboxValue) => (nodeId = String(value ?? ''))}
                        onchange={() => { check = null; }} />
                </div>

                {#if check && check.reasons.length > 0}
                    <Callout type="danger" title="This resource cannot move" class="mt-4">
                        <ul class="list-disc pl-5">
                            {#each check.reasons as reason, index (index)}
                                <li>{reason}</li>
                            {/each}
                        </ul>
                    </Callout>
                {:else if check}
                    <Callout type="success" title="The checks passed" class="mt-4">
                        {check.lostSettings.length > 0 ? `These settings do not move: ${check.lostSettings.join(', ')}.` : 'Every setting moves.'}
                    </Callout>
                    {#if check.domainDns.length > 0}
                        <div class="mt-4">
                            <h4 class="text-[13px] font-medium text-black dark:text-fg">DNS of the domains</h4>
                            <ul class="mt-2 divide-y divide-neutral-200 text-[13px] dark:divide-white/10">
                                {#each check.domainDns as domain (domain.hostname)}
                                    <li class="flex flex-col gap-1 py-2 sm:flex-row sm:gap-4">
                                        <span class="shrink-0 font-mono text-[12px] text-black sm:w-64 dark:text-fg" style="overflow-wrap: anywhere">{domain.hostname}</span>
                                        <DnsDomainStatus class="min-w-0 flex-1" {domain} addresses={check.ingressAddresses} />
                                    </li>
                                {/each}
                            </ul>
                            {#if check.hasAutomaticOff}
                                <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">After the move, create the records of the domains with automatic DNS off with Create records on the Domains page of the cluster resource.</p>
                            {/if}
                        </div>
                    {/if}
                {/if}

                <div class="mt-4 flex justify-end gap-2">
                    <Button loading={checking} onclick={runCheck}>Check</Button>
                    {#if passed && check}
                        <ModalConfirmation title="Move to the cluster?" buttonTitle="Move to cluster" confirmWithText={false} confirmWithPassword={false}
                            step2ButtonText="Move to cluster"
                            actions={[
                                'Coolify creates the resource on the cluster and copies the data two times.',
                                'This resource stops before the second copy. The downtime lasts until the cluster resource is healthy and the domains point to the cluster.',
                                'This resource stays stopped for at least 7 days. Then Coolify deletes it and its volumes.',
                                ...(check.manualDnsDomains.length === 0 ? [] : [`You must point the DNS records of ${check.manualDnsDomains.join(', ')} to the cluster after the move. Until then, the proxy of this server forwards them, and Coolify keeps this resource for up to ${card.maxKeepDays} days.`]),
                            ]}
                            onsubmit={startMove} />
                    {/if}
                </div>
            {/if}
        {/if}
    </SettingsSection>
</div>
