<script lang="ts" module>
    import type { EnvironmentProject, ResourceWithAccess } from './EnvironmentAccessPicker.svelte';

    export type IntegrationTokenData = {
        uuid: string;
        name: string;
        provider: string;
        providerName: string;
        isDnsProvider: boolean;
        capabilities: string[];
        metadata: { base_url?: string; client_id?: string; namespace?: string; timeout?: string | number };
        automaticDns: boolean;
        proxiedDns: boolean;
        dnsZonesCount: number;
        zones: { id: number; name: string; accountName: string | null; managedRecordsCount: number }[];
        zonesSyncedAgo: string | null;
        /** The UUIDs of the environments that can use a secret manager token; null means all team environments. */
        environmentAccess: string[] | null;
        resourcesWithAccess: ResourceWithAccess[];
        canUpdate: boolean;
        urls: { update: string; zones: string; delete: string };
    };
</script>

<script lang="ts">
    // livewire/security/integration-token-editor.blade.php (Livewire\Security\IntegrationTokenEditor): the edit dialog
    // of a row of the list. The controller answers with the list; a saved token keeps the dialog open, like Livewire.
    import { router, useForm } from '@inertiajs/svelte';
    import { tick } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import DnsProviderTokenHelp from './DnsProviderTokenHelp.svelte';
    import EnvironmentAccessPicker, { accessOf, selectionOf } from './EnvironmentAccessPicker.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import type { ConfirmationPayload } from '@/lib/confirmation';
    import { postAction } from './api';

    let { token, cloudflareTemplateUrls, environmentProjects, ondeleted }: {
        token: IntegrationTokenData;
        cloudflareTemplateUrls: { dns: string; tunnel: string };
        environmentProjects: EnvironmentProject[];
        ondeleted?: () => void;
    } = $props();

    type Metadata = { base_url?: string; client_id?: string; namespace?: string; timeout?: string };
    const metadataOf = (data: IntegrationTokenData): Metadata =>
        Object.fromEntries(Object.entries(data.metadata).map(([key, value]) => [key, String(value)]));

    // svelte-ignore state_referenced_locally
    const form = useForm({
        name: token.name,
        newToken: '',
        capabilities: [...token.capabilities],
        metadata: metadataOf(token),
        automaticDns: token.automaticDns,
        proxiedDns: token.proxiedDns,
        environmentAccess: selectionOf(token.environmentAccess),
    });
    // The access that the form was opened with. `token` can change while the form is open, for example when another
    // token is saved, and the server must know which access the user saw.
    // svelte-ignore state_referenced_locally
    let loadedEnvironmentAccess = token.environmentAccess;
    const errors = $derived(form.errors as Record<string, string | undefined>);
    let refreshing = $state(false);

    const zoneCount = $derived(token.zones.length);
    const plural = (count: number, word: string): string => (count === 1 ? word : `${word}s`);

    // Livewire updatedCapabilities(): Tunnel also selects DNS.
    function toggleCapability(capability: string, checked: boolean): void {
        const next = checked ? [...form.capabilities.filter((value) => value !== capability), capability] : form.capabilities.filter((value) => value !== capability);
        if (next.includes('tunnel') && !next.includes('dns')) {
            next.push('dns');
        }
        form.capabilities = next;
    }

    function setMetadata(key: keyof Metadata, value: string): void {
        form.metadata = { ...form.metadata, [key]: value };
    }

    // Livewire loadEnvironmentAccess(): the form shows the stored access after a save and after a conflict.
    async function loadEnvironmentAccess(): Promise<void> {
        await tick();
        loadedEnvironmentAccess = token.environmentAccess;
        form.environmentAccess = selectionOf(token.environmentAccess);
    }

    function submit(event: SubmitEvent): void {
        event.preventDefault();
        form.transform((data) => ({ ...data, environmentAccess: accessOf(data.environmentAccess), loadedEnvironmentAccess })).post(token.urls.update, {
            preserveScroll: true,
            preserveState: true,
            only: ['tokens', 'environmentProjects', 'errors'],
            onSuccess: async (page) => {
                if ((page as { flash?: Record<string, unknown> }).flash?.integrationTokenSaved === token.uuid) {
                    form.newToken = '';
                    await loadEnvironmentAccess();
                }
            },
            onError: async (submitErrors) => {
                if (submitErrors.environmentAccess) {
                    await loadEnvironmentAccess();
                }
            },
        });
    }

    function refreshZones(): void {
        refreshing = true;
        router.post(token.urls.zones, {}, {
            preserveScroll: true,
            preserveState: true,
            only: ['tokens'],
            onFinish: () => (refreshing = false),
        });
    }

    async function remove(payload: ConfirmationPayload): Promise<true> {
        const body = await postAction(token.urls.delete, {}, payload);
        if (body.deleted) {
            ondeleted?.();
            router.reload({ only: ['tokens'] });
        }

        return true;
    }
</script>

<div class="w-full">
    <form class="application-settings-form flex w-full flex-col gap-4" onsubmit={submit}>
        <div class="grid gap-4 lg:grid-cols-2">
            <Input required id="name" label="Token name" bind:value={form.name} error={errors.name} />
            <Input readonly label="Provider" value={token.providerName} />
            <div class="lg:col-span-2">
                <Input type="password" id="newToken"
                    label={token.provider === 'infisical' ? 'New client secret' : 'New API token'}
                    placeholder="Leave blank to keep the current token"
                    helper={token.provider === 'infisical'
                        ? 'Paste a replacement client secret to rotate this credential. Required when you change the base URL or the client ID.'
                        : token.provider === 'vault'
                            ? 'Paste a replacement token to rotate this credential. Required when you change the base URL or the namespace.'
                            : 'Paste a replacement token to rotate this credential.'}
                    bind:value={form.newToken} error={errors.newToken} />
            </div>
        </div>

        {#if token.provider === 'infisical'}
            <div class="grid gap-4 lg:grid-cols-2">
                <Input required id="metadata.base_url" label="Base URL" placeholder="https://app.infisical.com"
                    value={form.metadata.base_url ?? ''} oninput={(event) => setMetadata('base_url', event.currentTarget.value)} error={errors['metadata.base_url']} />
                <Input required id="metadata.client_id" label="Client ID"
                    value={form.metadata.client_id ?? ''} oninput={(event) => setMetadata('client_id', event.currentTarget.value)} error={errors['metadata.client_id']} />
                <Input type="number" min="1" max="300" id="metadata.timeout" label="Request timeout (optional)" placeholder="10"
                    helper="Seconds to wait for each request. Increase it if your instance responds slowly."
                    value={form.metadata.timeout ?? ''} oninput={(event) => setMetadata('timeout', event.currentTarget.value)} error={errors['metadata.timeout']} />
            </div>
        {:else if token.provider === 'vault'}
            <div class="grid gap-4 lg:grid-cols-2">
                <Input required id="metadata.base_url" label="Base URL" placeholder="https://vault.example.com:8200"
                    value={form.metadata.base_url ?? ''} oninput={(event) => setMetadata('base_url', event.currentTarget.value)} error={errors['metadata.base_url']} />
                <Input id="metadata.namespace" label="Namespace (optional)"
                    value={form.metadata.namespace ?? ''} oninput={(event) => setMetadata('namespace', event.currentTarget.value)} error={errors['metadata.namespace']} />
                <Input type="number" min="1" max="300" id="metadata.timeout" label="Request timeout (optional)" placeholder="10"
                    helper="Seconds to wait for each request. Increase it if your instance responds slowly."
                    value={form.metadata.timeout ?? ''} oninput={(event) => setMetadata('timeout', event.currentTarget.value)} error={errors['metadata.timeout']} />
            </div>
        {/if}

        {#if token.provider === 'cloudflare'}
            <fieldset>
                <legend class="text-sm font-medium text-black dark:text-fg">Capabilities</legend>
                <div class="mt-3 rounded-lg border border-neutral-200 p-1 dark:border-white/[0.08]">
                    <Checkbox id="edit-dns-capability" label="DNS" domValue="dns" fullWidth disabled={form.capabilities.includes('tunnel')}
                        checked={form.capabilities.includes('dns')} onchange={(checked) => toggleCapability('dns', checked)} />
                    <p class="px-2.5 pb-2 text-[11px] text-neutral-500 dark:text-fg-dim">
                        Manage Cloudflare DNS records.
                    </p>
                    <Checkbox id="edit-tunnel-capability" label="Cloudflare Tunnel" domValue="tunnel" fullWidth
                        checked={form.capabilities.includes('tunnel')} onchange={(checked) => toggleCapability('tunnel', checked)} />
                    <p class="px-2.5 pb-2 text-[11px] text-neutral-500 dark:text-fg-dim">
                        Create and manage tunnels for server SSH. Needs DNS.
                    </p>
                </div>
                {#if errors.capabilities}
                    <span class="text-xs text-red-500">{errors.capabilities}</span>
                {/if}
            </fieldset>
        {:else if token.isDnsProvider}
            <div class="rounded-lg border border-neutral-200 bg-neutral-50 p-3 text-[11px] leading-5 text-neutral-600 dark:border-white/[0.08] dark:bg-white/[0.025] dark:text-fg-dim">
                <div class="font-medium text-black dark:text-fg">Capability: DNS</div>
                <p>Manage {token.providerName} records.</p>
            </div>
        {/if}

        {#if token.isDnsProvider}
            <div class="rounded-lg border border-neutral-200 p-1 dark:border-white/[0.08]">
                <Checkbox id="edit-automatic-dns" label="Automatically configure DNS" fullWidth disabled={!token.canUpdate}
                    bind:checked={form.automaticDns} />
                <p class="px-2.5 pb-2 text-[11px] text-neutral-500 dark:text-fg-dim">
                    Create DNS records automatically when a new domain has one unambiguous matching credential.
                </p>
            </div>
            {#if token.provider === 'cloudflare'}
                <div class="rounded-lg border border-neutral-200 p-1 dark:border-white/[0.08]">
                    <Checkbox id="edit-proxied-dns" label="Proxy DNS records through Cloudflare" fullWidth disabled={!token.canUpdate}
                        bind:checked={form.proxiedDns} />
                    <p class="px-2.5 pb-2 text-[11px] text-neutral-500 dark:text-fg-dim">
                        Create new DNS records with the Cloudflare proxy on (orange cloud), so the server IP is not public. Existing records keep their proxy status.
                    </p>
                </div>
            {/if}
        {:else}
            <div class="rounded-lg border border-neutral-200 bg-neutral-50 p-3 text-[11px] leading-5 text-neutral-600 dark:border-white/[0.08] dark:bg-white/[0.025] dark:text-fg-dim">
                <div class="font-medium text-black dark:text-fg">Capability: Secrets (read-only)</div>
                <p>Coolify reads secrets from this provider at deployment time. Secret values are never stored in
                    the Coolify database.</p>
            </div>
        {/if}

        {#if token.provider === 'cloudflare' && form.capabilities.includes('dns')}
            <div class="rounded-lg border border-neutral-200 bg-neutral-50 p-3 text-[11px] leading-5 text-neutral-600 dark:border-white/[0.08] dark:bg-white/[0.025] dark:text-fg-dim">
                <div class="font-medium text-black dark:text-fg">Required Cloudflare permissions</div>
                <ul class="list-inside list-disc">
                    <li>Zone - DNS - Edit</li>
                    <li>Zone - Zone - Read</li>
                    {#if form.capabilities.includes('tunnel')}
                        <li>Account - Cloudflare Tunnel - Edit</li>
                    {/if}
                </ul>
                <a href={form.capabilities.includes('tunnel') ? cloudflareTemplateUrls.tunnel : cloudflareTemplateUrls.dns}
                    target="_blank" rel="noopener noreferrer"
                    class="font-medium text-coollabs hover:underline dark:text-brand-light">
                    Create a replacement token in Cloudflare
                </a>
            </div>
        {:else if token.isDnsProvider}
            <DnsProviderTokenHelp provider={token.provider} />
        {/if}

        {#if token.isDnsProvider && form.capabilities.includes('dns')}
            <div class="rounded-lg border border-neutral-200 dark:border-white/[0.08]">
                <div class="flex items-center justify-between gap-3 p-3">
                    <div class="text-xs text-neutral-600 dark:text-fg-dim">
                        <div class="font-medium text-black dark:text-fg">Domains this token can manage</div>
                        <div>{zoneCount} accessible {plural(zoneCount, 'zone')}</div>
                        {#if token.zonesSyncedAgo}
                            <div>Last refreshed {token.zonesSyncedAgo}</div>
                        {/if}
                    </div>
                    <Button type="button" loading={refreshing} onclick={refreshZones}
                        disabled={!token.canUpdate} authDisabled={!token.canUpdate}>Refresh zones</Button>
                </div>
                {#if token.zones.length > 0}
                    <div class="max-h-48 overflow-y-auto border-t border-neutral-200 dark:border-white/[0.08]">
                        {#each token.zones as zone (zone.id)}
                            <div class="flex items-center justify-between gap-3 border-b border-neutral-200 px-3 py-2.5 last:border-b-0 dark:border-white/[0.08]">
                                <div class="min-w-0">
                                    <div class="truncate text-sm font-medium text-black dark:text-fg">{zone.name}</div>
                                    {#if zone.accountName}
                                        <div class="truncate text-[11px] text-neutral-500 dark:text-fg-dim">{zone.accountName}</div>
                                    {/if}
                                </div>
                                {#if zone.managedRecordsCount > 0}
                                    <div class="shrink-0 text-[11px] text-neutral-500 dark:text-fg-dim">
                                        {zone.managedRecordsCount} managed {plural(zone.managedRecordsCount, 'record')}
                                    </div>
                                {/if}
                            </div>
                        {/each}
                    </div>
                {/if}
            </div>
        {/if}

        {#if !token.isDnsProvider}
            <EnvironmentAccessPicker id="edit-environment-access-{token.uuid}" projects={environmentProjects} resourcesWithAccess={token.resourcesWithAccess}
                bind:selection={form.environmentAccess} error={errors.environmentAccess} />
        {/if}

        <div class="flex items-center justify-between gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
            <ModalConfirmation title="Delete integration token?" isErrorButton buttonTitle="Delete"
                actions={['This integration token will be permanently deleted.']}
                confirmationText={token.name} confirmWithPassword={false}
                step2ButtonText="Delete token" onsubmit={remove} />
            <Button type="submit" isHighlighted loading={form.processing}>
                Validate and save
            </Button>
        </div>
    </form>
</div>
