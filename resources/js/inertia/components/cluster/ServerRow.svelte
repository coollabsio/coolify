<script lang="ts" module>
    import type { StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

    export type ClusterServer = {
        uuid: string;
        name: string;
        description: string | null;
        href: string;
        architecture: string | null;
        isUsable: boolean;
        networkState: string;
        networkError: string | null;
        isIngress: boolean;
        ingressState: string;
        servesTls: boolean;
        isTlsIssuer: boolean;
        isBuilder: boolean;
        buildState: 'off' | 'error' | 'active' | 'pending' | 'ready';
        buildError: string | null;
    };

    type Badge = { status: string; type: StatusBadgeType };

    const networkBadges: Record<string, Badge> = {
        converged: { status: 'In sync', type: 'success' },
        error: { status: 'Failed', type: 'error' },
        pending: { status: 'Pending', type: 'warning' },
    };
    const ingressBadges: Record<string, Badge> = {
        active: { status: 'Active', type: 'success' },
        pending: { status: 'Pending', type: 'warning' },
        off: { status: 'Off', type: 'neutral' },
    };
    const buildBadges: Record<ClusterServer['buildState'], Badge> = {
        active: { status: 'Active', type: 'success' },
        ready: { status: 'On', type: 'success' },
        pending: { status: 'Pending', type: 'warning' },
        error: { status: 'Failed', type: 'error' },
        off: { status: 'Off', type: 'neutral' },
    };
</script>

<script lang="ts">
    // A server of livewire/node-cluster/sections/nodes.blade.php with its roles and its action menu.
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import { visit } from '@/lib/shell.svelte';

    let { node, canUpdate, routedWorkloadsCount, ingressNodesCount, onaction }: {
        node: ClusterServer;
        canUpdate: boolean;
        routedWorkloadsCount: number;
        ingressNodesCount: number;
        /** Calls an action endpoint of this server: `ingress` and `builder` with `enabled`, or `tls-issuer`. */
        onaction: (action: 'ingress' | 'builder' | 'tls-issuer', payload?: { enabled: boolean }) => Promise<void>;
    } = $props();

    const networkBadge = $derived(networkBadges[node.networkState] ?? networkBadges.pending);
    const ingressBadge = $derived(ingressBadges[node.ingressState] ?? ingressBadges.off);
    const buildBadge = $derived(buildBadges[node.buildState]);
    // Domains lose this server, so ask first.
    const confirmsIngressOff = $derived(node.isIngress && routedWorkloadsCount > 0);
    let ingressOffOpen = $state(false);

    function toggleIngress(): void {
        if (confirmsIngressOff) {
            ingressOffOpen = true;
        } else {
            onaction('ingress', { enabled: !node.isIngress });
        }
    }
</script>

{#snippet action(icon: string, title: string, description: string)}
    <Reicon name={icon} class="mt-0.5 size-3.5 shrink-0 opacity-70" />
    <span class="flex min-w-0 flex-col text-left">
        <span>{title}</span>
        <span class="whitespace-normal text-[11px] leading-4 text-neutral-500 dark:text-fg-faint">{description}</span>
    </span>
{/snippet}

<div class="grid min-w-[720px] grid-cols-[minmax(0,1fr)_7rem_7rem_9rem_9rem_2.5rem] items-center gap-3 px-4 min-h-14 border-b border-neutral-200 py-2.5 text-[12px] last:border-b-0 hover:bg-neutral-50 dark:border-white/[0.07] dark:hover:bg-white/[0.025]">
    <div class="flex min-w-0 items-center gap-3">
        <div class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.1] dark:bg-white/[0.035] dark:text-fg-dim">
            <Reicon name="servers" class="size-4" />
        </div>
        <div class="min-w-0">
            <div class="flex min-w-0 items-center gap-1.5">
                <a href={node.href} use:visit class="block truncate text-[13px] font-semibold text-black dark:text-fg">{node.name}</a>
                {#if node.architecture}
                    <span title="CPU architecture" class="inline-flex h-[18px] shrink-0 items-center rounded-full border border-neutral-200 px-1.5 font-mono text-[10.5px] leading-none text-neutral-500 dark:border-white/[0.1] dark:text-fg-faint">{node.architecture}</span>
                {/if}
            </div>
            {#if node.description}
                <p class="truncate text-[11px] text-neutral-500 dark:text-fg-faint">{node.description}</p>
            {/if}
        </div>
    </div>
    <div>
        <StatusBadge status={node.isUsable ? 'Ready' : 'Not ready'} type={node.isUsable ? 'success' : 'warning'} />
    </div>
    <div class="min-w-0">
        <StatusBadge {...networkBadge} />
        {#if node.networkState !== 'converged' && node.networkError}
            <p class="mt-1 truncate text-[11px] text-neutral-500 dark:text-fg-faint" title={node.networkError}>{node.networkError}</p>
        {/if}
    </div>
    <div class="min-w-0">
        <StatusBadge {...ingressBadge} />
        {#if node.servesTls}
            <p class="mt-1 truncate text-[11px] text-neutral-500 dark:text-fg-faint">HTTPS{node.isTlsIssuer ? ' · Certificate issuer' : ''}</p>
        {/if}
    </div>
    <div class="min-w-0">
        <StatusBadge {...buildBadge} />
        {#if node.buildState === 'error'}
            <p class="mt-1 truncate text-[11px] text-neutral-500 dark:text-fg-faint" title={node.buildError}>{node.buildError}</p>
        {/if}
    </div>
    <div class="flex justify-end">
        {#if canUpdate}
            {#if confirmsIngressOff}
                <div class="hidden" aria-hidden="true">
                    <ModalConfirmation title="Turn off ingress on {node.name}?" buttonTitle="Turn off ingress" bind:open={ingressOffOpen}
                        actions={[
                            `${routedWorkloadsCount} ${routedWorkloadsCount === 1 ? 'application' : 'applications'} with domains run in this cluster.`,
                            ...(ingressNodesCount > 1
                                ? ['This server stops serving their public traffic. The other ingress servers keep serving it.', 'Point DNS records that you manage yourself away from this server.']
                                : ['This is the only ingress server. All domains of the cluster stop working until you turn on ingress on another server.']),
                        ]}
                        confirmWithText={false} confirmWithPassword={false} step2ButtonText="Turn off ingress"
                        warningMessage={ingressNodesCount > 1 ? 'Visitors reach these applications only through the other ingress servers.' : 'The applications keep running, but visitors cannot reach them.'}
                        onsubmit={async () => { await onaction('ingress', { enabled: false }); return true; }}>
                        {#snippet trigger()}
                            <button id="cluster-node-{node.uuid}-ingress-off-trigger" type="button">Turn off ingress</button>
                        {/snippet}
                    </ModalConfirmation>
                </div>
            {/if}
            <RowActions label="Server actions" panelClass="w-72!">
                <RowAction class="items-start! gap-2.5! py-2!" onclick={toggleIngress}>
                    {@render action('globe', node.isIngress ? 'Turn off ingress' : 'Turn on ingress',
                        node.isIngress ? 'Stop serving public traffic on this server.' : 'Serve public traffic for cluster applications on ports 80 and 443 of this server.')}
                </RowAction>
                {#if node.servesTls && !node.isTlsIssuer}
                    <RowAction class="items-start! gap-2.5! py-2!" onclick={() => onaction('tls-issuer')}>
                        {@render action('keys', 'Make certificate issuer', 'Order HTTPS certificates from this server. It keeps the role until it goes offline.')}
                    </RowAction>
                {/if}
                <RowAction class="items-start! gap-2.5! py-2!" onclick={() => onaction('builder', { enabled: !node.isBuilder })}>
                    {@render action('layers', node.isBuilder ? 'Turn off builds' : 'Turn on builds',
                        node.isBuilder ? 'Stop building images on this server and remove its build cache.' : 'Build images of Git applications on this server.')}
                </RowAction>
            </RowActions>
        {/if}
    </div>
</div>
