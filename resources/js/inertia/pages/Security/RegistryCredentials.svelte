<script lang="ts">
    // livewire/security/registry-credentials.blade.php (Livewire\Security\RegistryCredentials): the list, the "New
    // credential" dialog, and the edit dialog and delete confirmation of each row.
    import { router } from '@inertiajs/svelte';
    import RegistryCredentialForm, { type RegistryCredentialData } from '@/components/security/RegistryCredentialForm.svelte';
    import SecurityLayout, { type SecurityLayoutData } from '@/components/security/SecurityLayout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { submitConfirmation } from '@/lib/confirmation';

    let { securityLayout, credentials, defaultRegistry, storeUrl }: {
        securityLayout: SecurityLayoutData;
        credentials: RegistryCredentialData[];
        defaultRegistry: string;
        /** Null when the user may not create one. */
        storeUrl: string | null;
    } = $props();

    let createOpen = $state(false);
    let editUuid = $state<string | null>(null);

    function saved(): void {
        createOpen = false;
        editUuid = null;
        router.reload({ only: ['credentials'] });
    }
</script>

<SecurityLayout {securityLayout}>
    <div class="application-settings-form">
        <SettingsSection title="Registry credentials"
            description="Logins for container registries. Cluster applications pull private images and push built images with them."
            flush>
            {#snippet actions()}
                {#if storeUrl}
                    <Modal title="New Registry Credential" bind:open={createOpen}>
                        {#snippet trigger()}
                            <button type="button" class="button button-highlighted">
                                <Reicon name="plus" class="size-3.5" />
                                New credential
                            </button>
                        {/snippet}
                        <RegistryCredentialForm url={storeUrl} {defaultRegistry} onsaved={saved} />
                    </Modal>
                {/if}
            {/snippet}

            {#if credentials.length === 0}
                <Empty title="No registry credentials"
                    description="Add a login to deploy a private image or push built images to your registry."
                    iconName="keys" size="sm" />
            {:else}
                <div class="divide-y divide-neutral-200 dark:divide-white/[0.07]">
                    {#each credentials as credential (credential.uuid)}
                        <div class="grid min-h-14 w-full grid-cols-[minmax(0,1fr)_minmax(0,1fr)_8rem_4.5rem] items-center gap-3 px-4 py-2.5">
                            <div class="min-w-0">
                                <h3 class="truncate text-[13px]! font-semibold! text-black dark:text-fg">{credential.name}</h3>
                                <p class="truncate text-[12px] text-neutral-500 dark:text-fg-dim">{credential.username}</p>
                            </div>
                            <div class="truncate font-mono text-[12px] text-neutral-600 dark:text-fg-dim">{credential.registry}</div>
                            <div class="text-[12px] text-neutral-500 dark:text-fg-dim">
                                {credential.workloadsCount} {credential.workloadsCount === 1 ? 'application' : 'applications'}
                            </div>
                            <div class="flex justify-end gap-1">
                                {#if credential.updateUrl}
                                    <Modal title="Edit Registry Credential" focusFirstField={false}
                                        bind:open={() => editUuid === credential.uuid, (open) => (editUuid = open ? credential.uuid : null)}>
                                        {#snippet trigger()}
                                            <button type="button" class="icon-button" title="Edit registry credential"
                                                aria-label="Edit {credential.name}">
                                                <Reicon name="settings" class="size-3.5" />
                                            </button>
                                        {/snippet}
                                        <RegistryCredentialForm {credential} url={credential.updateUrl} {defaultRegistry} onsaved={saved} />
                                    </Modal>
                                {/if}
                                {#if credential.deleteUrl}
                                    {@const deleteUrl = credential.deleteUrl}
                                    <ModalConfirmation title="Delete registry credential?"
                                        actions={['This registry credential will be permanently deleted.']}
                                        confirmationText={credential.name} confirmWithPassword={false}
                                        step2ButtonText="Delete credential"
                                        onsubmit={(payload) => submitConfirmation(deleteUrl, payload, { method: 'DELETE', only: ['credentials'] })}>
                                        {#snippet trigger()}
                                            <button type="button"
                                                class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                                title="Delete registry credential" aria-label="Delete {credential.name}">
                                                <Reicon name="trash" class="size-3.5" />
                                            </button>
                                        {/snippet}
                                    </ModalConfirmation>
                                {/if}
                            </div>
                        </div>
                    {/each}
                </div>
            {/if}
        </SettingsSection>
    </div>
</SecurityLayout>
