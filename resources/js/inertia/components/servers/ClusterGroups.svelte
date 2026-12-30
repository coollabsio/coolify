<script lang="ts" module>
    import type { StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

    type Badge = { status: string; type: StatusBadgeType };
    /** Web\ServerController::nodeRow(). */
    export type ClusterServerRow = {
        uuid: string;
        name: string;
        description: string | null;
        /** Null when the server has no page. */
        href: string | null;
        architecture: string | null;
        ingress: Badge;
        sentinelVersion: string | null;
        needsSentinelUpgrade: boolean;
        status: Badge;
    };
    /** Web\ServerController::clusterGroups(). */
    export type ClusterGroupsData = {
        reconciling: boolean;
        clusters: { uuid: string; name: string; description: string | null; href: string | null; networkBadge: Badge | null; nodes: ClusterServerRow[] }[];
        unassigned: ClusterServerRow[];
    };
</script>

<script lang="ts">
    // livewire/node-cluster/index.blade.php (Livewire\NodeCluster\Index): the clusters of the team with their servers,
    // the servers without a cluster, and the "New cluster" dialog (opened from the Add menu of the Servers page).
    import { router, useForm } from '@inertiajs/svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ExperimentalIcon from '@/components/ui/ExperimentalIcon.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SectionHeading from '@/components/ui/SectionHeading.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';

    let { groups, canCreate, storeUrl, newClusterOpen = $bindable(false) }: {
        groups: ClusterGroupsData;
        canCreate: boolean;
        storeUrl: string;
        newClusterOpen?: boolean;
    } = $props();

    // wire:poll.5s while the network of a cluster syncs.
    const reconciling = $derived(groups.reconciling);
    $effect(() => {
        if (!reconciling) {
            return;
        }
        const timer = setInterval(() => {
            if (document.visibilityState === 'visible') {
                router.reload({ only: ['clusterGroups'] });
            }
        }, 5000);
        return () => clearInterval(timer);
    });

    const form = useForm({ name: '', description: '', cidr: '' });
    const errors = $derived(form.errors as Record<string, string | undefined>);

    function createCluster(event: SubmitEvent): void {
        event.preventDefault();
        form.post(storeUrl, {
            preserveScroll: true,
            preserveState: true,
            only: ['clusterGroups', 'errors'],
            onSuccess: (page) => {
                if ((page as { flash?: Record<string, unknown> }).flash?.clusterCreated) {
                    form.reset();
                    form.clearErrors();
                    newClusterOpen = false;
                }
            },
        });
    }

    const plural = (count: number): string => `${count} ${count === 1 ? 'server' : 'servers'}`;
    const card = 'overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]';
    // Below sm the table fits the screen without the Sentinel column, so the name stays visible.
    const serverGrid = 'grid grid-cols-[minmax(0,1fr)_5.5rem_6.5rem] gap-3 px-4 sm:min-w-[620px] sm:grid-cols-[minmax(0,1fr)_6.5rem_10rem_9.5rem]';
</script>

<!-- livewire/node-cluster/partials/server-table.blade.php -->
{#snippet serverTable(nodes: ClusterServerRow[])}
    <div class="overflow-x-auto">
        <div
            class="{serverGrid} border-b border-neutral-200 bg-neutral-50 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
            <div>Server</div>
            <div>Ingress</div>
            <div class="hidden sm:block">Sentinel</div>
            <div>Status</div>
        </div>
        {#each nodes as node (node.uuid)}
            <AppLink href={node.href}
                class={[serverGrid, 'min-h-14 items-center border-b border-neutral-200 py-2.5 text-[12px] transition-colors last:border-b-0 hover:no-underline dark:border-white/[0.07]',
                    node.href && 'hover:bg-neutral-50 dark:hover:bg-white/[0.025]']}>
                <div class="flex min-w-0 items-center gap-3">
                    <!-- Below sm, the icon and the architecture give their room to the name. -->
                    <div
                        class="hidden size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 sm:flex dark:border-white/[0.1] dark:bg-white/[0.035] dark:text-fg-dim">
                        <Reicon name="servers" />
                    </div>
                    <div class="min-w-0">
                        <div class="flex min-w-0 items-center gap-1.5">
                            <p class="truncate text-[13px] font-semibold text-black dark:text-fg" title={node.name}>{node.name}</p>
                            <span class="hidden sm:inline-flex">
                                {#if node.architecture}
                                    <!-- components/node/architecture.blade.php -->
                                    <span title="CPU architecture"
                                        class="inline-flex h-[18px] shrink-0 items-center rounded-full border border-neutral-200 px-1.5 font-mono text-[10.5px] leading-none text-neutral-500 dark:border-white/[0.1] dark:text-fg-faint">{node.architecture}</span>
                                {/if}
                            </span>
                        </div>
                        <p class="truncate text-[11px] text-neutral-500 dark:text-fg-faint">{node.description ?? ''}</p>
                    </div>
                </div>
                <div>
                    <StatusBadge status={node.ingress.status} type={node.ingress.type} />
                </div>
                <div class="hidden min-w-0 flex-col items-start gap-1 sm:flex">
                    <span class="truncate font-mono text-[11px] text-neutral-600 dark:text-fg-dim">{node.sentinelVersion ?? '-'}</span>
                    {#if node.needsSentinelUpgrade}
                        <StatusBadge status="Upgrade available" type="warning" />
                    {/if}
                </div>
                <div>
                    <StatusBadge status={node.status.status} type={node.status.type} />
                </div>
            </AppLink>
        {/each}
    </div>
{/snippet}

<section data-testid="server-index-clusters" class="w-full">
    <div class="mb-3 flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <SectionHeading class="mb-0!" title="Clusters" subtitle="Cluster servers share a private, encrypted network and run cluster applications.">
            {#snippet titleAction()}<ExperimentalIcon />{/snippet}
        </SectionHeading>
        <div class="flex w-fit shrink-0 flex-wrap items-center gap-2">
            {#if canCreate}
                <Modal title="New cluster" bind:open={newClusterOpen}>
                    <form onsubmit={createCluster} class="flex flex-col gap-4">
                        <Input id="name" label="Name" required bind:value={form.name} readonly={form.processing} error={errors.name} />
                        <Input id="description" label="Description" bind:value={form.description} readonly={form.processing} error={errors.description} />
                        <Input id="cidr" label="Private CIDR" placeholder="10.240.0.0/24" bind:value={form.cidr} readonly={form.processing} error={errors.cidr}
                            helper="Leave empty to let Coolify pick an unused private /24 network." />
                        <div class="flex justify-end">
                            <Button type="submit" isHighlighted loading={form.processing}>Create cluster</Button>
                        </div>
                    </form>
                </Modal>
            {/if}
        </div>
    </div>

    {#if groups.clusters.length === 0 && groups.unassigned.length === 0}
        <Empty title="No clusters yet" description="Create a cluster, then add cluster servers to it." iconName="cluster" />
    {/if}

    <div class="flex flex-col gap-4">
        {#each groups.clusters as cluster (cluster.uuid)}
            <div data-testid="cluster-group" class={card}>
                <div class="flex flex-col gap-3 border-b border-neutral-200 px-4 py-3 sm:flex-row sm:items-center sm:justify-between dark:border-white/[0.08]">
                    <div class="flex min-w-0 items-center gap-3">
                        <div
                            class="resource-glyph flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500">
                            <Reicon name="cluster" />
                        </div>
                        <div class="min-w-0">
                            <div class="flex min-w-0 flex-wrap items-center gap-2">
                                <AppLink href={cluster.href}
                                    class={['truncate text-[13px] font-semibold text-black dark:text-fg', cluster.href && 'hover:underline']}>{cluster.name}</AppLink>
                                {#if cluster.networkBadge}
                                    <StatusBadge status={cluster.networkBadge.status} type={cluster.networkBadge.type} />
                                {/if}
                            </div>
                            <p class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint">
                                {plural(cluster.nodes.length)}
                                {#if cluster.description}
                                    &middot; {cluster.description}
                                {/if}
                            </p>
                        </div>
                    </div>
                </div>
                {#if cluster.nodes.length === 0}
                    <div class="px-4 py-4 text-[12px] text-neutral-500 dark:text-fg-dim">
                        No servers in this cluster yet.
                    </div>
                {:else}
                    {@render serverTable(cluster.nodes)}
                {/if}
            </div>
        {/each}

        {#if groups.unassigned.length > 0}
            <div data-testid="cluster-group-unassigned" class={card}>
                <div class="border-b border-neutral-200 px-4 py-3 dark:border-white/[0.08]">
                    <p class="text-[13px] font-semibold text-black dark:text-fg">Not in a cluster</p>
                    <p class="mt-0.5 text-[11px] text-neutral-500 dark:text-fg-faint">
                        {plural(groups.unassigned.length)}
                        &middot; Add them to a cluster from its settings to run cluster applications.
                    </p>
                </div>
                {@render serverTable(groups.unassigned)}
            </div>
        {/if}
    </div>
</section>
