<script lang="ts">
    // livewire/server/delete.blade.php: the "Delete server" card with the danger zone and its confirmation.
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';
    import DangerZone from '@/components/ui/DangerZone.svelte';
    import ModalConfirmation, { type ConfirmationCheckbox } from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { submitConfirmation } from '@/lib/confirmation';

    let { serverLayout, server, resourcesToDelete, detachedApplications, deleteConfirmation, urls }: {
        serverLayout: ServerLayoutData;
        server: { name: string; isCoolifyHost: boolean; isTransferredAway: boolean; isReachable: boolean; isHostinger: boolean };
        resourcesToDelete: string[];
        detachedApplications: { name: string; serverName: string }[];
        deleteConfirmation: { checkboxes: ConfirmationCheckbox[]; actions: string[] };
        urls: { delete: string };
    } = $props();
</script>

{#snippet transferredAwayWarning()}
    <strong>This removes the option to undo the transfer.</strong><br>This archive is the copy that "Transfer back" and "Take back" use. Delete it only when the transfer works and you do not need to undo it.
{/snippet}

{#snippet hostingerWarning()}
    <strong>Hostinger deletes a VPS only at the end of its paid period.</strong><br>If you select to delete the VPS from Hostinger, Coolify turns off its auto-renewal. The VPS keeps running until the paid period ends. Then Hostinger deletes it with all its data. To delete it now or to request a refund, <a class="underline font-semibold" href="https://hpanel.hostinger.com/" target="_blank" rel="noopener noreferrer">cancel the VPS in hPanel</a>.
{/snippet}

<ServerLayout {serverLayout} activeMenu="danger">
    <div class="application-settings-form w-full">
        {#if !server.isCoolifyHost}
            <SettingsSection id="server-danger-section" title="Delete server" helper="Permanently remove this server and its configuration from Coolify." class="server-danger-section">
                <DangerZone title="This action cannot be undone">
                    <p>
                        The server will be removed from Coolify.
                        {#if server.isTransferredAway}
                            This server was transferred to another Coolify instance. Only the records on this instance
                            are deleted, also the records of its resources. The server, its containers, and its data
                            stay as they are.
                        {:else if resourcesToDelete.length > 0}
                            It currently contains managed resources. Enable force deletion in the confirmation only
                            if those resources should also be removed.
                        {/if}
                    </p>
                    {#if !server.isTransferredAway && resourcesToDelete.length > 0}
                        <div>
                            <p>Deleted with "Delete all resources":</p>
                            <ul class="list-disc pl-5">
                                {#each resourcesToDelete as resource, index (index)}
                                    <li>{resource}</li>
                                {/each}
                            </ul>
                        </div>
                    {/if}
                    {#if detachedApplications.length > 0}
                        <div>
                            <p>Removed only from this server (not deleted):</p>
                            <ul class="list-disc pl-5">
                                {#each detachedApplications as application, index (index)}
                                    <li>{application.name} will keep running on {application.serverName}</li>
                                {/each}
                            </ul>
                        </div>
                    {/if}
                    {#if server.isHostinger && !server.isTransferredAway}
                        <p>
                            Hostinger deletes the VPS only at the end of its paid period, and only if you select this in the confirmation dialog.
                            <a class="underline" href="https://hpanel.hostinger.com/" target="_blank" rel="noopener noreferrer">Manage the VPS and billing in hPanel.</a>
                        </p>
                    {/if}
                    {#if !server.isTransferredAway && !server.isReachable}
                        <p>
                            The server is not reachable, so Coolify cannot remove the SSH key from
                            ~/.ssh/authorized_keys on it. If the server comes back, remove the key by hand.
                        </p>
                    {/if}
                    <p>Type the server name in the confirmation dialog to continue.</p>
                    {#snippet action()}
                        <ModalConfirmation
                            title="Confirm Server Deletion?"
                            isErrorButton
                            buttonTitle="Delete server"
                            actions={deleteConfirmation.actions}
                            warningMessage={server.isTransferredAway ? transferredAwayWarning : server.isHostinger ? hostingerWarning : null}
                            checkboxes={deleteConfirmation.checkboxes}
                            confirmationText={server.name}
                            confirmationLabel="Please confirm by entering the Server Name below"
                            shortConfirmationLabel="Server Name"
                            onsubmit={(payload) => submitConfirmation(urls.delete, payload, { method: 'DELETE' })} />
                    {/snippet}
                </DangerZone>
            </SettingsSection>
        {/if}
    </div>
</ServerLayout>
