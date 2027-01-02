<script lang="ts">
    // livewire/security/integration-tokens.blade.php (Livewire\Security\IntegrationTokens): the list, the "New token"
    // dialog (integration-token-form.blade.php), and the edit dialog of each row (integration-token-editor.blade.php).
    import type { EnvironmentProject } from '@/components/security/EnvironmentAccessPicker.svelte';
    import IntegrationTokenCreateForm from '@/components/security/IntegrationTokenCreateForm.svelte';
    import IntegrationTokenEditor, { type IntegrationTokenData } from '@/components/security/IntegrationTokenEditor.svelte';
    import SecurityLayout, { type SecurityLayoutData } from '@/components/security/SecurityLayout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';

    let { securityLayout, tokens, environmentProjects, create, cloudflareTemplateUrls }: {
        securityLayout: SecurityLayoutData;
        tokens: IntegrationTokenData[];
        environmentProjects: EnvironmentProject[];
        create: { teamId: number | null; url: string } | null;
        cloudflareTemplateUrls: { dns: string; tunnel: string };
    } = $props();

    let createOpen = $state(false);
    let openUuid = $state<string | null>(null);
</script>

<SecurityLayout {securityLayout}>
    <div class="application-settings-form">
        <SettingsSection title="Integration tokens"
            description="Credentials used by third-party integrations such as DNS providers and secret managers." flush>
            {#snippet actions()}
                {#if create}
                    <Modal title="New Integration Token" bind:open={createOpen}>
                        {#snippet trigger()}
                            <button type="button" class="button button-highlighted">
                                <Reicon name="plus" class="size-3.5" />
                                New token
                            </button>
                        {/snippet}
                        <IntegrationTokenCreateForm url={create.url} teamId={create.teamId} {cloudflareTemplateUrls} {environmentProjects}
                            onadded={() => (createOpen = false)} />
                    </Modal>
                {/if}
            {/snippet}

            {#if tokens.length === 0}
                <Empty title="No integration tokens"
                    description="Add a provider token to connect a third-party integration."
                    iconName="keys" size="sm" />
            {:else}
                <div class="divide-y divide-neutral-200 dark:divide-white/[0.07]">
                    {#each tokens as savedToken (savedToken.uuid)}
                        <div>
                            <div class="border-b border-neutral-200 last:border-b-0 dark:border-white/[0.07]">
                                <Modal title="Edit Integration Token" isFullWidth triggerClicks={false}
                                    bind:open={() => openUuid === savedToken.uuid, (value) => (openUuid = value ? savedToken.uuid : null)}>
                                    {#snippet trigger()}
                                        <div class="grid min-h-14 w-full grid-cols-[minmax(0,1fr)_8rem_minmax(0,1fr)_2rem] items-center gap-3 px-4 py-2.5 text-left transition-colors hover:bg-neutral-50 dark:hover:bg-white/[0.025]">
                                            <div class="min-w-0">
                                                <h3 class="truncate text-[13px]! font-semibold! text-black dark:text-fg">
                                                    <span>{savedToken.name}</span>
                                                </h3>
                                            </div>
                                            <div class="text-center text-[12px] text-neutral-500 dark:text-fg-dim">
                                                {savedToken.providerName}
                                                {#if savedToken.environmentAccess !== null}
                                                    <span> · Restricted environments</span>
                                                {/if}
                                            </div>
                                            <div class="flex flex-wrap gap-1">
                                                {#each savedToken.capabilities as capability (capability)}
                                                    <span
                                                        class="rounded-full bg-neutral-100 px-2 py-0.5 text-[10px] font-medium uppercase text-neutral-600 dark:bg-white/[0.06] dark:text-fg-dim">{capability}</span>
                                                {/each}
                                                {#if savedToken.isDnsProvider}
                                                    {#if savedToken.automaticDns}
                                                        <span class="rounded-full bg-green-100 px-2 py-0.5 text-[10px] font-medium uppercase text-green-700 dark:bg-green-500/10 dark:text-green-400">
                                                            Auto DNS
                                                        </span>
                                                    {/if}
                                                    <span class="text-[11px] text-neutral-500 dark:text-fg-dim">
                                                        {savedToken.dnsZonesCount} {savedToken.dnsZonesCount === 1 ? 'zone' : 'zones'}
                                                    </span>
                                                {/if}
                                            </div>
                                            <div class="flex justify-end">
                                                <button type="button" class="icon-button" title="Edit integration token"
                                                    aria-label={`Edit ${savedToken.name}`} onclick={() => (openUuid = savedToken.uuid)}>
                                                    <Reicon name="settings" class="size-3.5" />
                                                </button>
                                            </div>
                                        </div>
                                    {/snippet}
                                    <IntegrationTokenEditor token={savedToken} {cloudflareTemplateUrls} {environmentProjects} ondeleted={() => (openUuid = null)} />
                                </Modal>
                            </div>
                        </div>
                    {/each}
                </div>
            {/if}
        </SettingsSection>
    </div>
</SecurityLayout>
