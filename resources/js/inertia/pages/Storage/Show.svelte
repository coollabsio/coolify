<script lang="ts">
    // livewire/storage/show.blade.php (Livewire\Storage\Show): the storage settings menu with "General"
    // (Livewire\Storage\Form), "Resources" (Livewire\Storage\Resources), and "Danger Zone".
    import SettingsLayout, { type SettingsLayoutData } from '@/components/destination/SettingsLayout.svelte';
    import BackupSchedules, { type StorageResources } from '@/components/storage/BackupSchedules.svelte';
    import SettingsForm, { type HostKey, type PrivateKeyOption, type StorageForm, type StorageInfo } from '@/components/storage/SettingsForm.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import DangerZone from '@/components/ui/DangerZone.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { submitConfirmation } from '@/lib/confirmation';

    let { section, layout, storage, can, urls, form, hostKey, privateKeys = [], virtualHostedStyleHostSuffixes = [], resources, backupCount = 0 }: {
        section: 'general' | 'resources' | 'danger';
        layout: SettingsLayoutData;
        storage: StorageInfo;
        can: { update: boolean; delete: boolean; validateConnection: boolean };
        urls: { update: string; testConnection: string; resetHostKey: string; moveBackup: string; removeBackup: string; delete: string };
        form?: StorageForm;
        hostKey?: HostKey;
        privateKeys?: PrivateKeyOption[];
        virtualHostedStyleHostSuffixes?: string[];
        resources?: StorageResources;
        backupCount?: number;
    } = $props();

    // The saved name: the heading and the menu show it after a save (Livewire refreshes the model).
    // svelte-ignore state_referenced_locally
    let name = $state(storage.name);
</script>

<SettingsLayout layout={{ ...layout, name }} menuLabel="S3 storage settings">
    {#if section === 'general' && form && hostKey}
        <SettingsForm {storage} {form} {hostKey} {privateKeys} {virtualHostedStyleHostSuffixes} {can} {urls}
            onsaved={(savedName) => { name = savedName ?? ''; }} />
    {:else if section === 'resources' && resources}
        <BackupSchedules {resources} {urls} />
    {:else if section === 'danger'}
        <div class="application-settings-form">
            <SettingsSection id="storage-danger-section" title="Danger zone" helper="Destructive actions for this S3 storage destination cannot be undone.">
                <DangerZone title="Delete storage">
                    <p>
                        Permanently delete
                        <strong class="font-semibold text-black dark:text-fg">{name}</strong>
                        from Coolify. Existing objects in the bucket are not deleted.
                    </p>
                    <ul class="space-y-1 text-xs">
                        <li>• Backup schedules pointing at this storage will stop writing to S3.</li>
                        {#if backupCount > 0}
                            <li>• {backupCount} backup schedule(s) currently use this destination.</li>
                        {/if}
                        <li>• Bucket contents on the provider are left untouched.</li>
                        <li>• This storage destination cannot be restored from Coolify after deletion.</li>
                    </ul>
                    {#snippet action()}
                        {#if can.delete}
                            <ModalConfirmation title="Confirm Storage Deletion?" isErrorButton buttonTitle="Delete"
                                actions={[
                                    'The selected storage location will be permanently deleted from Coolify.',
                                    ...(backupCount > 0 ? [`${backupCount} backup schedule(s) will stop saving to S3. Existing objects in this storage will not be deleted.`] : []),
                                ]}
                                confirmationText={name}
                                confirmationLabel="Please confirm the execution of the actions by entering the Storage Name below"
                                shortConfirmationLabel="Storage Name" confirmWithPassword={false}
                                step2ButtonText="Permanently Delete"
                                onsubmit={(payload) => submitConfirmation(urls.delete, payload, { method: 'DELETE' })} />
                        {:else}
                            <Button isError disabled tooltip="You do not have permission to delete this storage.">Delete</Button>
                        {/if}
                    {/snippet}
                </DangerZone>

                {#if !can.delete}
                    <div class="mt-4">
                        <Callout type="danger" title="Insufficient permissions">
                            Contact a team administrator if this storage must be deleted.
                        </Callout>
                    </div>
                {/if}
            </SettingsSection>
        </div>
    {/if}
</SettingsLayout>
