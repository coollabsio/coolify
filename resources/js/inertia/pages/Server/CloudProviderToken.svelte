<script lang="ts">
    // livewire/server/cloud-provider-token/show.blade.php: the cloud provider tokens of the team for the provider
    // of the server, the active one, and the "+ Add" form.
    import { router } from '@inertiajs/svelte';
    import CreateForm, { type CloudProvider } from '@/components/cloud-provider-token/CreateForm.svelte';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';

    type Token = { id: number; name: string; description: string; active: boolean };

    let { serverLayout, hasProvider, provider, providerName, tokens, canUpdate, create, urls }: {
        serverLayout: ServerLayoutData;
        hasProvider: boolean;
        provider: CloudProvider;
        providerName: string;
        tokens: Token[];
        canUpdate: boolean;
        create: { teamId: number | null } | null;
        urls: { validate: string; use: string; store: string };
    } = $props();

    let addOpen = $state(false);
    // wire:loading of the wire:click target.
    let running = $state<string | null>(null);

    function post(target: string, url: string, data: Record<string, number> = {}): void {
        running = target;
        router.post(url, data, { preserveScroll: true, preserveState: true, onFinish: () => (running = null) });
    }
</script>

<ServerLayout {serverLayout} activeMenu="cloud-provider-token">
    <div class="application-settings-form w-full">
        {#if hasProvider}
            <SettingsSection id="server-cloud-token-section" title="{providerName} token" helper="Choose the cloud credential used to manage this server." flush>
                {#snippet actions()}
                    <div class="flex items-center gap-2">
                        <Button authDisabled={!canUpdate} disabled={!canUpdate} loading={running === 'validate'} onclick={() => post('validate', urls.validate)}>
                            <Reicon name="refresh" class="size-3.5" />
                            Validate token
                        </Button>
                        {#if create}
                            <ModalInput buttonTitle="+ Add" title="Add {providerName} Token" bind:open={addOpen}>
                                <CreateForm url={urls.store} teamId={create.teamId} {provider} onadded={() => (addOpen = false)} />
                            </ModalInput>
                        {/if}
                    </div>
                {/snippet}

                {#each tokens as token (token.id)}
                    <div class="flex items-center gap-4 border-b border-neutral-200 px-4 py-3 last:border-b-0 dark:border-white/[0.08]">
                        <div class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 dark:bg-white/[0.06] dark:text-fg-dim">
                            <Reicon name="keys" class="size-4" />
                        </div>
                        <div class="min-w-0 flex-1">
                            <div class="flex flex-wrap items-center gap-2">
                                <p class="truncate text-sm font-medium text-neutral-950 dark:text-fg">
                                    {token.name}
                                </p>
                                {#if token.active}
                                    <StatusBadge status="Active" type="success" />
                                {/if}
                            </div>
                            <p class="mt-0.5 text-xs text-neutral-500 dark:text-fg-dim">
                                {token.description}
                            </p>
                        </div>
                        {#if !token.active}
                            <Button authDisabled={!canUpdate} disabled={!canUpdate} loading={running === `use-${token.id}`}
                                onclick={() => post(`use-${token.id}`, urls.use, { tokenId: token.id })}>
                                Use this token
                            </Button>
                        {/if}
                    </div>
                {:else}
                    <Empty size="sm" title="No {providerName} tokens" description="Add a token to manage this server through {providerName}." iconName="keys" />
                {/each}
            </SettingsSection>
        {:else}
            <SettingsSection title="Cloud token" helper="Cloud credentials are available for servers created through a supported provider.">
                <Empty size="sm" title="No cloud provider integration"
                    description="This server was not created through a supported cloud provider, so it does not require a managed cloud token."
                    iconName="keys" />
            </SettingsSection>
        {/if}
    </div>
</ServerLayout>
