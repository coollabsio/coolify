<script lang="ts">
    // livewire/node/partials/danger.blade.php (the `danger` section of Livewire\Node\Show).
    import NodeLayout from '@/components/cluster/NodeLayout.svelte';
    import type { NodeLayoutData } from '@/components/cluster/types';
    import Callout from '@/components/ui/Callout.svelte';
    import DangerZone from '@/components/ui/DangerZone.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { submitConfirmation } from '@/lib/confirmation';

    let { nodeLayout, canDelete, volumeData, deleteUrl }: {
        nodeLayout: NodeLayoutData;
        canDelete: boolean;
        volumeData: { volumes: number; copies: number };
        deleteUrl: string;
    } = $props();

    const holdsVolumeData = $derived(volumeData.volumes + volumeData.copies > 0);
    const volumeSummary = $derived(`${volumeData.volumes} ${volumeData.volumes === 1 ? 'volume' : 'volumes'} and ${volumeData.copies} volume ${volumeData.copies === 1 ? 'copy' : 'copies'}`);
    const deleteActions = ['This server will be permanently deleted from Coolify.', 'Its Sentinel token is revoked.'];
    const confirmation = $derived({
        isErrorButton: true,
        confirmationText: nodeLayout.name,
        confirmationLabel: 'Please confirm by entering the Server Name below',
        shortConfirmationLabel: 'Server Name',
    });
</script>

<NodeLayout {nodeLayout} activeMenu="danger">
    {#if canDelete}
        <SettingsSection id="node-danger-section" title="Danger zone" helper="Permanently remove this server from Coolify and revoke its Sentinel token.">
            <DangerZone title="This action cannot be undone">
                <p>
                    Only servers that are not in a cluster and run no applications can be deleted.
                    Sentinel stays installed on the host but can no longer connect to Coolify.
                </p>
                {#if holdsVolumeData}
                    <Callout type="warning" title="This server still holds volume data">
                        {volumeSummary} are on this server.
                        Move or delete them first. If the server is gone for good, use the forced delete:
                        the data then stays on the server, and Coolify cannot remove it.
                    </Callout>
                {/if}
                <p>Type the server name in the confirmation dialog to continue.</p>
                {#snippet action()}
                    <div class="flex flex-wrap gap-2">
                        <ModalConfirmation {...confirmation} title="Confirm Server Deletion?" buttonTitle="Delete server" actions={deleteActions}
                            onsubmit={(payload) => submitConfirmation(deleteUrl, payload, { method: 'DELETE' })} />
                        {#if holdsVolumeData}
                            <ModalConfirmation {...confirmation} title="Force Server Deletion?" buttonTitle="Force delete server"
                                actions={[...deleteActions, `${volumeSummary} stay on the server. Coolify cannot remove them after the delete.`]}
                                onsubmit={(payload) => submitConfirmation(deleteUrl, payload, { method: 'DELETE', data: { force: true } })} />
                        {/if}
                    </div>
                {/snippet}
            </DangerZone>
        </SettingsSection>
    {/if}
</NodeLayout>
