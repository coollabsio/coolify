<script lang="ts">
    // livewire/node/partials/containers.blade.php (the `containers` section of Livewire\Node\Show).
    import NodeLayout from '@/components/cluster/NodeLayout.svelte';
    import type { NodeLayoutData } from '@/components/cluster/types';
    import { nodeAction } from '@/components/node/action';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

    let { nodeLayout, containers, orphanVolumes, refreshUrl }: {
        nodeLayout: NodeLayoutData;
        containers: {
            uuid: string; name: string; runtimeId: string; image: string | null;
            state: string; stateType: StatusBadgeType; ownership: string; ownershipType: StatusBadgeType;
        }[];
        orphanVolumes: string[];
        refreshUrl: string;
    } = $props();

    const columns = 'grid min-w-[680px] grid-cols-[minmax(0,1fr)_minmax(0,1.3fr)_7rem_8rem] border-b border-neutral-200 px-4 py-2.5';
    let refreshing = $state(false);

    async function refresh(): Promise<void> {
        refreshing = true;
        await nodeAction(refreshUrl, {}, ['containers', 'orphanVolumes']);
        refreshing = false;
    }
</script>

<NodeLayout {nodeLayout} activeMenu="containers">
    <SettingsSection id="node-containers-section" title="Containers" flush
        helper="Read-only Podman inventory that Sentinel reports. Managed containers belong to Coolify workloads; external containers were started outside Coolify.">
        {#snippet actions()}
            <Button title="Refresh container inventory" loading={refreshing} onclick={refresh}>
                <Reicon name="refresh" class="size-3.5" />
                Refresh
            </Button>
        {/snippet}

        {#if containers.length === 0}
            <div class="p-4">
                <Empty size="sm" title="No containers found" description="Refresh the inventory to read containers from Podman." iconName="grid" />
            </div>
        {:else}
            <div class="overflow-x-auto">
                <div class="{columns} text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:text-fg-faint">
                    <div>Container</div>
                    <div>Image</div>
                    <div>State</div>
                    <div>Ownership</div>
                </div>
                {#each containers as container (container.uuid)}
                    <div class="{columns} min-h-12 items-center text-[12px] last:border-b-0 dark:border-white/[0.07]">
                        <div class="min-w-0">
                            <p class="truncate font-medium text-black dark:text-fg">{container.name}</p>
                            <p class="truncate font-mono text-[10px] text-neutral-500 dark:text-fg-faint">{container.runtimeId}</p>
                        </div>
                        <p class="truncate font-mono text-[11px] text-neutral-600 dark:text-fg-dim">{container.image}</p>
                        <div class="justify-self-start"><StatusBadge status={container.state} type={container.stateType} /></div>
                        <div class="justify-self-start"><StatusBadge status={container.ownership} type={container.ownershipType} /></div>
                    </div>
                {/each}
            </div>
        {/if}
    </SettingsSection>

    {#if orphanVolumes.length > 0}
        <SettingsSection id="node-orphan-volumes-section" title="Orphan volumes" class="mt-6"
            helper="Coolify volumes on this server that no application uses, for example after an application was deleted with its volumes kept. Coolify never deletes them automatically.">
            <ul class="flex flex-col divide-y divide-neutral-200 dark:divide-white/[0.07]">
                {#each orphanVolumes as volume (volume)}
                    <li class="py-2 font-mono text-[12px] text-neutral-600 first:pt-0 last:pb-0 dark:text-fg-dim">{volume}</li>
                {/each}
            </ul>
        </SettingsSection>
    {/if}
</NodeLayout>
