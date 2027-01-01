<script lang="ts">
    // livewire/node/partials/workloads.blade.php (the `workloads` section of Livewire\Node\Show).
    import NodeLayout from '@/components/cluster/NodeLayout.svelte';
    import type { NodeLayoutData } from '@/components/cluster/types';
    import RefreshButton from '@/components/node/RefreshButton.svelte';
    import WorkloadRow, { type NodeWorkload } from '@/components/node/WorkloadRow.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { toast } from '@/lib/toast';

    let { nodeLayout, workloads, actionUrl }: { nodeLayout: NodeLayoutData; workloads: NodeWorkload[]; actionUrl: string } = $props();
</script>

<NodeLayout {nodeLayout} activeMenu="workloads">
    <SettingsSection id="node-workloads-section" title="Applications" flush
        helper="Applications that Coolify schedules on this server. Actions here apply to this server only.">
        {#snippet actions()}
            <RefreshButton title="Refresh application state" only={['workloads']} ondone={() => toast('info', 'Info', 'Application state refreshed.')} />
        {/snippet}

        {#if workloads.length === 0}
            <div class="p-4">
                <Empty size="sm" title="No applications on this server" description="Applications appear here after they are deployed to this cluster." iconName="layers" />
            </div>
        {:else}
            <div class="divide-y divide-neutral-200 dark:divide-white/[0.07]">
                {#each workloads as workload (workload.uuid)}
                    <WorkloadRow {workload} serverName={nodeLayout.name} {actionUrl} />
                {/each}
            </div>
        {/if}
    </SettingsSection>
</NodeLayout>
