<script lang="ts">
    // livewire/security/private-key/index.blade.php (Livewire\Security\PrivateKey\Index): the key list, the "New
    // private key" menu (generate, or livewire/security/private-key/create.blade.php in a dialog), "Delete unused
    // keys", and the "Edit Private Key" dialog (components/security/PrivateKeyEditor.svelte).
    import { router } from '@inertiajs/svelte';
    import { postAction } from '@/components/security/api';
    import NewKeyMenu, { type GeneratedKeyType } from '@/components/security/NewKeyMenu.svelte';
    import PrivateKeyCreateForm, { type PrivateKeyCreateProps } from '@/components/security/PrivateKeyCreateForm.svelte';
    import PrivateKeyEditor from '@/components/security/PrivateKeyEditor.svelte';
    import SecurityLayout, { type SecurityLayoutData } from '@/components/security/SecurityLayout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import type { ConfirmationPayload } from '@/lib/confirmation';

    type PrivateKeyRow = { uuid: string; name: string; description: string | null; canView: boolean; isWeak: boolean; isOnlyGithubAppKey: boolean; isInUse: boolean; editorUrl: string };

    let { securityLayout, privateKeys, create }: {
        securityLayout: SecurityLayoutData;
        privateKeys: PrivateKeyRow[];
        create: PrivateKeyCreateProps | null;
    } = $props();

    let manualOpen = $state(false);
    let editing = $state<PrivateKeyRow | null>(null);
    let editorOpen = $state(false);

    function generate(type: GeneratedKeyType): void {
        if (create) {
            router.post(create.generateUrl, { type }, { preserveScroll: true, preserveState: true, only: ['privateKeys'] });
        }
    }

    async function cleanup(payload: ConfirmationPayload): Promise<true> {
        if (create) {
            await postAction(create.cleanupUrl, {}, payload);
            router.reload({ only: ['privateKeys'] });
        }

        return true;
    }

    function openEditor(key: PrivateKeyRow): void {
        editing = key;
        editorOpen = true;
    }
</script>

<SecurityLayout {securityLayout}>
    <SettingsSection title="Private keys" description="SSH keys used to connect servers and private repositories." flush>
        {#snippet actions()}
            {#if create}
                <ModalConfirmation title="Confirm unused SSH Key Deletion?" isErrorButton
                    actions={['All unused SSH keys (marked with unused) are permanently deleted.']}
                    confirmWithText={false} confirmWithPassword={false} onsubmit={cleanup}>
                    {#snippet trigger()}
                        <button type="button"
                            class="button button-error whitespace-nowrap">
                            <span class="max-sm:hidden">Delete unused keys</span>
                            <span class="sm:hidden">Delete unused</span>
                        </button>
                    {/snippet}
                </ModalConfirmation>

                <NewKeyMenu ongenerate={generate} onmanual={() => (manualOpen = true)}>
                    {#snippet trigger(open, toggle)}
                        <button type="button" onclick={toggle}
                            class="button whitespace-nowrap button-highlighted"
                            aria-haspopup="menu" aria-expanded={open}>
                            <Reicon name="plus" class="size-3.5" />
                            <span class="max-sm:hidden">New private key</span>
                            <span class="sm:hidden">New key</span>
                            <Reicon name="chevron-down" class="size-3 opacity-55" />
                        </button>
                    {/snippet}
                </NewKeyMenu>
            {/if}
        {/snippet}

        {#if privateKeys.length === 0}
            <Empty title="No private keys yet"
                description="Generate or add an SSH key to connect Coolify to servers and private repositories."
                iconName="keys" />
        {:else}
            <div>
                <div class="grid grid-cols-[minmax(0,1fr)_7rem_4.5rem] items-center gap-3 border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[13px] font-medium text-neutral-500 sm:grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_7rem_4.5rem] dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                    <div class="pl-11">Private key</div>
                    <div class="hidden sm:block">Description</div>
                    <div class="text-center">Status</div>
                    <div class="text-right">Actions</div>
                </div>
                {#each privateKeys as key (key.uuid)}
                    {#if key.canView}
                        <div class="border-b border-neutral-200 last:border-b-0 dark:border-white/[0.07]">
                            <div
                                class="grid min-h-14 w-full grid-cols-[minmax(0,1fr)_7rem_4.5rem] items-center gap-3 px-4 py-2.5 text-left transition-colors hover:bg-neutral-50 sm:grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_7rem_4.5rem] dark:hover:bg-white/[0.025]"
                            >
                                <div class="flex min-w-0 items-center gap-3">
                                    <div
                                        class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim">
                                        <Reicon name="keys" />
                                    </div>
                                    <div class="flex min-w-0 flex-1 items-center gap-2">
                                        <h3 class="truncate text-[13px]! leading-4! font-semibold! text-black dark:text-fg">
                                            {key.name}
                                        </h3>
                                        {#if key.isWeak}
                                            <button type="button" class="shrink-0"
                                                title={key.isOnlyGithubAppKey
                                                    ? 'Weak key. GitHub makes GitHub App keys only as RSA 2048 keys. This causes no problem at the moment: Coolify uses this key only to sign GitHub API tokens, not for SSH.'
                                                    : 'Weak key. Open it and rotate it to a new Ed25519 key.'}
                                                onclick={() => openEditor(key)}>
                                                <StatusBadge size="sm" label="Weak key" type="warning" />
                                            </button>
                                        {/if}
                                    </div>
                                </div>
                                <p class="hidden truncate text-[12px] text-neutral-500 sm:block dark:text-fg-dim">
                                    {key.description || '-'}
                                </p>
                                <div class="flex justify-center">
                                    {#if key.isInUse}
                                        <StatusBadge label="In use" type="success" />
                                    {:else}
                                        <StatusBadge label="Unused" type="warning" />
                                    {/if}
                                </div>
                                <div class="flex justify-end">
                                    <button type="button" class="icon-button" title="Edit private key"
                                        aria-label={`Edit ${key.name}`} onclick={() => openEditor(key)}>
                                        <Reicon name="settings" class="size-3.5" />
                                    </button>
                                </div>
                            </div>
                        </div>
                    {:else}
                        <div class="grid min-h-14 cursor-not-allowed grid-cols-[minmax(0,1fr)_7rem_4.5rem] items-center gap-3 border-b border-neutral-200 px-4 py-2.5 opacity-65 last:border-b-0 sm:grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)_7rem_4.5rem] dark:border-white/[0.07]"
                            title="You do not have permission to view this private key">
                            <div class="flex items-start gap-3">
                                <div
                                    class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-white text-neutral-400 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                                    <Reicon name="keys" />
                                </div>
                                <div class="min-w-0 flex-1">
                                    <h3 class="truncate text-[13px]! leading-4! font-semibold! text-black dark:text-fg">
                                        {key.name}
                                    </h3>
                                </div>
                            </div>
                            <p class="hidden truncate text-[12px] text-neutral-500 sm:block dark:text-fg-dim">{key.description || '-'}</p>
                            <div class="flex flex-wrap justify-center gap-2">
                                <StatusBadge label="View only" type="neutral" />
                                {#if !key.isInUse}
                                    <StatusBadge label="Unused" type="warning" />
                                {/if}
                            </div>
                            <span class="size-7"></span>
                        </div>
                    {/if}
                {/each}
            </div>
        {/if}

        <Modal title="Edit Private Key" bind:open={editorOpen} triggerClicks={false}>
            {#snippet trigger()}<span class="hidden" aria-hidden="true"></span>{/snippet}
            {#if editorOpen && editing}
                {#key editing.uuid}
                    <PrivateKeyEditor editorUrl={editing.editorUrl} name={editing.name} description={editing.description ?? ''}
                        onclose={() => (editorOpen = false)} />
                {/key}
            {/if}
        </Modal>
    </SettingsSection>
</SecurityLayout>

{#if create}
    <Modal title="Add Private Key Manually" bind:open={manualOpen}>
        <PrivateKeyCreateForm {create} oncreated={() => (manualOpen = false)} />
    </Modal>
{/if}
