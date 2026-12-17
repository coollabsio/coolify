<script lang="ts" module>
    export type ProviderToken = { uuid: string; name: string | null; description: string | null; url: string };
</script>

<script lang="ts">
    // components/server/provider-token-picker.blade.php and the affiliate line under it (step 1 of the cloud
    // provider forms). "Add token" opens livewire/security/cloud-provider-token-form.blade.php; a saved token
    // opens its server form (ByX::handleTokenAdded()).
    import CreateForm, { type CloudProvider } from '@/components/cloud-provider-token/CreateForm.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';

    let { provider, providerLabel, tokens, teamId, tokenStoreUrl }: {
        provider: CloudProvider;
        providerLabel: string;
        tokens: ProviderToken[];
        teamId: number | null;
        tokenStoreUrl: string;
    } = $props();

    let addOpen = $state(false);

    const affiliate = $derived(
        {
            hetzner: { url: 'https://coolify.io/hetzner', kind: 'affiliate link', rel: undefined },
            vultr: { url: 'https://coolify.io/vultr', kind: 'affiliate link', rel: undefined },
            digitalocean: { url: 'https://coolify.io/digitalocean', kind: 'referral link', rel: undefined },
            hostinger: { url: 'https://www.hostinger.com/vps/coolify-hosting?ref=coolify.io', kind: 'affiliate link', rel: 'noopener noreferrer' },
        }[provider],
    );
</script>

<div class="flex flex-col gap-6">
    <SettingsSection title="{providerLabel} account"
        description="Choose the cloud credential Coolify should use for this server." flush>
        {#if tokens.length === 0}
            <Empty title={`No ${providerLabel} tokens`}
                description="Add an API token to continue provisioning." iconName="keys" size="sm">
                <Modal title="Add {providerLabel} Token" bind:open={addOpen}>
                    {#snippet trigger()}
                        <button type="button"
                            class="button button-highlighted">
                            <Reicon name="plus" class="size-3.5" />
                            Add token
                        </button>
                    {/snippet}
                    <CreateForm url={tokenStoreUrl} {teamId} {provider} onadded={() => (addOpen = false)} />
                </Modal>
            </Empty>
        {:else}
            <div class="grid grid-cols-1 gap-3 p-3 sm:grid-cols-2 lg:grid-cols-4">
                {#each tokens as token (token.uuid)}
                    <AppLink
                        class="group flex min-h-28 min-w-0 flex-col rounded-xl border border-neutral-200 bg-white p-3 shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:no-underline hover:shadow-md dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]"
                        href={token.url}>
                        <div class="flex items-start gap-3">
                            <span
                                class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim">
                                <Reicon name="keys" class="size-4" />
                            </span>
                            <div class="min-w-0 flex-1">
                                <h3 class="truncate text-[13px]! font-semibold! text-black dark:text-fg">
                                    {token.name ?? `${providerLabel} token`}
                                </h3>
                                <p class="mt-1 line-clamp-2 text-[11px] leading-4 text-neutral-500 dark:text-fg-faint">
                                    {token.description || 'Use this token to provision the server.'}
                                </p>
                            </div>
                        </div>
                    </AppLink>
                {/each}
            </div>
        {/if}
    </SettingsSection>
    <p class="text-[11px] text-neutral-500 dark:text-fg-faint">
        New to {providerLabel}?
        <a href={affiliate.url} target="_blank" rel={affiliate.rel}
            class="font-medium text-coollabs hover:underline dark:text-brand-light">Create an account</a>
        through Coolify's {affiliate.kind}.
    </p>
</div>
