<script lang="ts">
    // livewire/node-cluster/sections/danger.blade.php.
    import ClusterLayout from '@/components/cluster/ClusterLayout.svelte';
    import type { ClusterPageProps } from '@/components/cluster/types';
    import DangerZone from '@/components/ui/DangerZone.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { submitConfirmation } from '@/lib/confirmation';

    let { clusterLayout, actionUrl, data }: ClusterPageProps & { data: { canDelete: boolean } } = $props();
</script>

<ClusterLayout {clusterLayout} activeMenu="danger">
    {#if data.canDelete}
        <SettingsSection id="node-cluster-danger-section" title="Delete cluster" helper="Permanently remove this cluster and its private network from Coolify.">
            <DangerZone title="This action cannot be undone">
                <p>
                    Every server is removed from the cluster and its private network configuration is cleaned up.
                    The servers stay connected to Coolify and can join another cluster.
                    Remove all applications from this cluster first.
                </p>
                <p>Type the cluster name in the confirmation dialog to continue.</p>
                {#snippet action()}
                    <ModalConfirmation title="Confirm Cluster Deletion?" isErrorButton buttonTitle="Delete cluster"
                        actions={['This cluster will be permanently deleted from Coolify.']}
                        confirmationText={clusterLayout.name}
                        confirmationLabel="Please confirm by entering the Cluster Name below"
                        shortConfirmationLabel="Cluster Name"
                        onsubmit={(payload) => submitConfirmation(`${actionUrl}/cluster`, payload, { method: 'DELETE' })} />
                {/snippet}
            </DangerZone>
        </SettingsSection>
    {:else}
        <Empty size="sm" title="No access" description="You do not have permission to delete this cluster." iconName="shield-alert" />
    {/if}
</ClusterLayout>
