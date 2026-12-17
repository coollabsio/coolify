<script lang="ts">
    // livewire/security/cloud-tokens.blade.php with livewire/security/cloud-provider-tokens.blade.php
    // (Livewire\Security\CloudProviderTokens): the list, the "New token" dialog (cloud-provider-token-form.blade.php),
    // and the edit dialog of each row (cloud-provider-token/show.blade.php in modal mode).
    import CreateForm from '@/components/cloud-provider-token/CreateForm.svelte';
    import CloudTokenEditor, { type CloudTokenData } from '@/components/security/CloudTokenEditor.svelte';
    import SecurityLayout, { type SecurityLayoutData } from '@/components/security/SecurityLayout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';

    let { securityLayout, tokens, create }: {
        securityLayout: SecurityLayoutData;
        tokens: CloudTokenData[];
        create: { teamId: number | null; url: string } | null;
    } = $props();

    let createOpen = $state(false);
    let openUuid = $state<string | null>(null);
</script>

<SecurityLayout {securityLayout}>
    <div class="application-settings-form">
        <SettingsSection title="Cloud tokens" description="Provider credentials used to provision cloud servers." flush>
            {#snippet actions()}
                {#if create}
                    <Modal title="New Cloud Token" bind:open={createOpen}>
                        {#snippet trigger()}
                            <button type="button"
                                class="button button-highlighted">
                                <Reicon name="plus" class="size-3.5" />
                                New token
                            </button>
                        {/snippet}
                        <CreateForm url={create.url} teamId={create.teamId} provider="hetzner" providerLocked={false}
                            onadded={() => (createOpen = false)} />
                    </Modal>
                {/if}
            {/snippet}
            {#if tokens.length === 0}
                <Empty title="No cloud tokens"
                    description="Add a provider token to provision new cloud servers." iconName="keys" size="sm" />
            {:else}
                <div>
                    <div class="grid grid-cols-[minmax(0,1fr)_8rem_4.5rem] items-center gap-3 border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[13px] font-medium text-neutral-500 sm:grid-cols-[minmax(0,1fr)_8rem_minmax(0,1fr)_4.5rem] dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                        <div class="pl-11">Token</div>
                        <div class="text-center">Provider</div>
                        <div class="hidden sm:block">Description</div>
                        <div class="text-right">Actions</div>
                    </div>
                    {#each tokens as savedToken (savedToken.uuid)}
                        <div class="border-b border-neutral-200 last:border-b-0 dark:border-white/[0.07]">
                            <Modal title="Edit Cloud Token" isFullWidth triggerClicks={false}
                                bind:open={() => openUuid === savedToken.uuid, (value) => (openUuid = value ? savedToken.uuid : null)}>
                                {#snippet trigger()}
                                    <div
                                        class="grid min-h-14 w-full grid-cols-[minmax(0,1fr)_8rem_4.5rem] items-center gap-3 px-4 py-2.5 text-left transition-colors hover:bg-neutral-50 sm:grid-cols-[minmax(0,1fr)_8rem_minmax(0,1fr)_4.5rem] dark:hover:bg-white/[0.025]"
                                    >
                                        <div class="flex min-w-0 items-center gap-3">
                                            <div
                                                class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim">
                                                <Reicon name="keys" class="size-4" />
                                            </div>
                                            <div class="min-w-0 flex-1">
                                                <h3 class="truncate text-[13px]! leading-4! font-semibold! text-black dark:text-fg">
                                                    {savedToken.name}
                                                </h3>
                                            </div>
                                        </div>
                                        <div class="flex justify-center">
                                            <span
                                                class="inline-flex rounded-full bg-neutral-100 px-2 py-0.5 text-[10px] font-medium text-neutral-600 dark:bg-white/[0.06] dark:text-fg-dim">
                                                {savedToken.providerLabel}
                                            </span>
                                        </div>
                                        <p class="hidden truncate text-[12px] text-neutral-500 sm:block dark:text-fg-dim">{savedToken.description || '-'}</p>
                                        <div class="flex justify-end">
                                            <button type="button" class="icon-button" title="Edit cloud token"
                                                aria-label={`Edit ${savedToken.name}`} onclick={() => (openUuid = savedToken.uuid)}>
                                                <Reicon name="settings" class="size-3.5" />
                                            </button>
                                        </div>
                                    </div>
                                {/snippet}
                                <CloudTokenEditor token={savedToken} ondeleted={() => (openUuid = null)} />
                            </Modal>
                        </div>
                    {/each}
                </div>
            {/if}
        </SettingsSection>
    </div>
</SecurityLayout>
