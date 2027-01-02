<script lang="ts">
    // livewire/security/integration-token-form.blade.php (Livewire\Security\IntegrationTokenForm) in the "New token"
    // dialog. The controller answers with the list: field errors show below their fields, a rejected token is an
    // error toast, and an added token closes the dialog (`integrationTokenAdded` flash).
    import { useForm } from '@inertiajs/svelte';
    import Button from '@/components/ui/Button.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import DnsProviderTokenHelp, { DNS_PROVIDER_NAMES, isDnsProvider } from './DnsProviderTokenHelp.svelte';
    import EnvironmentAccessPicker, { accessOf, selectionOf, type EnvironmentProject } from './EnvironmentAccessPicker.svelte';
    import ExternalLink from '@/components/ui/ExternalLink.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';

    let { url, teamId, cloudflareTemplateUrls, environmentProjects, onadded, capabilities: initialCapabilities = ['dns'] }: {
        url: string;
        teamId: number | null;
        cloudflareTemplateUrls: { dns: string; tunnel: string };
        /** The environments of the team. Without them, the form offers no secret manager providers (Cloudflare Tunnel page). */
        environmentProjects?: EnvironmentProject[];
        onadded?: () => void;
        /** The capabilities checked first (Livewire :capabilities, e.g. ['dns', 'tunnel'] on the Cloudflare Tunnel page). */
        capabilities?: string[];
    } = $props();

    type Metadata = { base_url?: string; client_id?: string; namespace?: string; timeout?: string };

    const form = useForm({
        provider: 'cloudflare',
        name: '',
        token: '',
        // svelte-ignore state_referenced_locally
        capabilities: [...initialCapabilities] as string[],
        metadata: {} as Metadata,
        automaticDns: true,
        proxiedDns: false,
        environmentAccess: selectionOf(null),
    });
    const errors = $derived(form.errors as Record<string, string | undefined>);

    // Livewire updatedProvider().
    function providerChanged(): void {
        form.environmentAccess = selectionOf(null);
        if (isDnsProvider(form.provider)) {
            form.capabilities = ['dns'];
            form.metadata = {};
            form.automaticDns = true;
            form.proxiedDns = false;
        } else {
            form.capabilities = ['secrets'];
            form.metadata = form.provider === 'infisical' ? { base_url: 'https://app.infisical.com' } : {};
        }
    }

    // wire:model.live on the capabilities with Livewire updatedCapabilities(): Tunnel also selects DNS.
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

    function submit(event: SubmitEvent): void {
        event.preventDefault();
        form.transform((data) => ({ ...data, environmentAccess: accessOf(data.environmentAccess), teamId })).post(url, {
            preserveScroll: true,
            preserveState: true,
            only: ['tokens', 'environmentProjects', 'errors'],
            onSuccess: (page) => {
                if ((page as { flash?: Record<string, unknown> }).flash?.integrationTokenAdded) {
                    // Livewire reset() of the name, the token, and the environment access, and close-modal.
                    form.name = '';
                    form.token = '';
                    form.environmentAccess = selectionOf(null);
                    form.clearErrors();
                    onadded?.();
                }
            },
        });
    }
</script>

<div class="w-full">
    <form class="application-settings-form flex w-full flex-col gap-4" onsubmit={submit}>
        <Listbox required id="provider" label="Provider" bind:value={form.provider} onchange={providerChanged} options={[
            { value: 'cloudflare', label: 'Cloudflare' },
            { value: 'hetzner', label: 'Hetzner DNS' },
            { value: 'digitalocean', label: 'DigitalOcean DNS' },
            ...(environmentProjects ? [
                { value: 'doppler', label: 'Doppler' },
                { value: 'infisical', label: 'Infisical' },
                { value: 'vault', label: 'HashiCorp Vault' },
            ] : []),
        ]} error={errors.provider} />

        {#if form.provider === 'infisical'}
            <div class="grid gap-4 lg:grid-cols-2">
                <Input required id="name" label="Token name" placeholder="Production secrets" bind:value={form.name} error={errors.name} />
                <Input required id="metadata.client_id" label="Client ID" placeholder="Machine identity client ID"
                    value={form.metadata.client_id ?? ''} oninput={(event) => setMetadata('client_id', event.currentTarget.value)} error={errors['metadata.client_id']} />
                <Input required type="password" id="token" label="Client secret" placeholder="Paste the machine identity client secret"
                    bind:value={form.token} error={errors.token} />
                <Input required id="metadata.base_url" label="Base URL" placeholder="https://app.infisical.com"
                    helper="Use the URL of your self-hosted Infisical instance, or the Infisical cloud URL."
                    value={form.metadata.base_url ?? ''} oninput={(event) => setMetadata('base_url', event.currentTarget.value)} error={errors['metadata.base_url']} />
                <Input type="number" min="1" max="300" id="metadata.timeout" label="Request timeout (optional)" placeholder="10"
                    helper="Seconds to wait for each request. Increase it if your instance responds slowly."
                    value={form.metadata.timeout ?? ''} oninput={(event) => setMetadata('timeout', event.currentTarget.value)} error={errors['metadata.timeout']} />
            </div>
        {:else}
            <div class="grid gap-4 lg:grid-cols-2">
                <Input required id="name" label="Token name" placeholder={isDnsProvider(form.provider) ? 'Production DNS' : 'Production secrets'}
                    bind:value={form.name} error={errors.name} />
                <Input required type="password" id="token" label={form.provider === 'vault' ? 'Vault token' : 'API token'}
                    placeholder="Paste the provider token" bind:value={form.token} error={errors.token} />
            </div>
        {/if}

        {#if form.provider === 'vault'}
            <div class="grid gap-4 lg:grid-cols-2">
                <Input required id="metadata.base_url" label="Base URL" placeholder="https://vault.example.com:8200"
                    value={form.metadata.base_url ?? ''} oninput={(event) => setMetadata('base_url', event.currentTarget.value)} error={errors['metadata.base_url']} />
                <Input id="metadata.namespace" label="Namespace (optional)" placeholder="admin/team-a" helper="Only for Vault Enterprise / HCP Vault."
                    value={form.metadata.namespace ?? ''} oninput={(event) => setMetadata('namespace', event.currentTarget.value)} error={errors['metadata.namespace']} />
                <Input type="number" min="1" max="300" id="metadata.timeout" label="Request timeout (optional)" placeholder="10"
                    helper="Seconds to wait for each request. Increase it if your instance responds slowly."
                    value={form.metadata.timeout ?? ''} oninput={(event) => setMetadata('timeout', event.currentTarget.value)} error={errors['metadata.timeout']} />
            </div>
        {/if}

        {#if form.provider === 'cloudflare'}
            <fieldset>
                <legend class="text-sm font-medium text-black dark:text-fg">Capabilities</legend>
                <div class="mt-3 rounded-lg border border-neutral-200 p-1 dark:border-white/[0.08]">
                    <Checkbox id="dns-capability" label="DNS" domValue="dns" fullWidth disabled={form.capabilities.includes('tunnel')}
                        checked={form.capabilities.includes('dns')} onchange={(checked) => toggleCapability('dns', checked)} />
                    <p class="px-2.5 pb-2 text-[11px] text-neutral-500 dark:text-fg-dim">
                        Manage Cloudflare DNS records.
                    </p>
                    <Checkbox id="tunnel-capability" label="Cloudflare Tunnel" domValue="tunnel" fullWidth
                        checked={form.capabilities.includes('tunnel')} onchange={(checked) => toggleCapability('tunnel', checked)} />
                    <p class="px-2.5 pb-2 text-[11px] text-neutral-500 dark:text-fg-dim">
                        Create and manage tunnels for server SSH. Needs DNS.
                    </p>
                </div>
                {#if errors.capabilities}
                    <span class="text-xs text-red-500">{errors.capabilities}</span>
                {/if}
            </fieldset>
        {:else if isDnsProvider(form.provider)}
            <div class="rounded-lg border border-neutral-200 bg-neutral-50 p-3 text-[11px] leading-5 text-neutral-600 dark:border-white/[0.08] dark:bg-white/[0.025] dark:text-fg-dim">
                <div class="font-medium text-black dark:text-fg">Capability: DNS</div>
                <p>Manage {DNS_PROVIDER_NAMES[form.provider]} records.</p>
            </div>
        {/if}

        {#if isDnsProvider(form.provider)}
            <div class="rounded-lg border border-neutral-200 p-1 dark:border-white/[0.08]">
                <Checkbox id="automatic-dns" label="Automatically configure DNS" fullWidth bind:checked={form.automaticDns} />
                <p class="px-2.5 pb-2 text-[11px] text-neutral-500 dark:text-fg-dim">
                    Create DNS records automatically when a new domain has one unambiguous matching credential.
                </p>
            </div>
            {#if form.provider === 'cloudflare'}
                <div class="rounded-lg border border-neutral-200 p-1 dark:border-white/[0.08]">
                    <Checkbox id="proxied-dns" label="Proxy DNS records through Cloudflare" fullWidth bind:checked={form.proxiedDns} />
                    <p class="px-2.5 pb-2 text-[11px] text-neutral-500 dark:text-fg-dim">
                        Create new DNS records with the Cloudflare proxy on (orange cloud), so the server IP is not public. Existing records keep their proxy status.
                    </p>
                </div>
            {/if}
        {:else}
            <div class="rounded-lg border border-neutral-200 bg-neutral-50 p-3 text-[11px] leading-5 text-neutral-600 dark:border-white/[0.08] dark:bg-white/[0.025] dark:text-fg-dim">
                <div class="font-medium text-black dark:text-fg">Capability: Secrets (read-only)</div>
                <p>Coolify reads secrets from this provider at deployment time and writes them into the generated
                    <code>.env</code> file. Secret values are never stored in the Coolify database.</p>
            </div>
        {/if}

        {#if environmentProjects && !isDnsProvider(form.provider)}
            <EnvironmentAccessPicker id="environment-access" projects={environmentProjects} bind:selection={form.environmentAccess} error={errors.environmentAccess} />
        {/if}

        {#if form.provider === 'cloudflare' && form.capabilities.includes('dns')}
            <div class="rounded-lg border border-neutral-200 bg-neutral-50 p-3 text-[11px] leading-5 text-neutral-600 dark:border-white/[0.08] dark:bg-white/[0.025] dark:text-fg-dim">
                <div class="font-medium text-black dark:text-fg">Required Cloudflare permissions</div>
                <ul class="list-inside list-disc">
                    <li>Zone - DNS - Edit</li>
                    <li>Zone - Zone - Read</li>
                    {#if form.capabilities.includes('tunnel')}
                        <li>Account - Cloudflare Tunnel - Edit</li>
                    {/if}
                </ul>
                <p>Limit zone resources to the zones Coolify should manage.</p>
                <a href={form.capabilities.includes('tunnel') ? cloudflareTemplateUrls.tunnel : cloudflareTemplateUrls.dns}
                    target="_blank" rel="noopener noreferrer"
                    class="button mt-2">
                    Create token at Cloudflare
                    <ExternalLink />
                </a>
            </div>
        {:else if isDnsProvider(form.provider)}
            <DnsProviderTokenHelp provider={form.provider} button />
        {:else if form.provider === 'doppler'}
            <div class="rounded-lg border border-neutral-200 bg-neutral-50 p-3 text-[11px] leading-5 text-neutral-600 dark:border-white/[0.08] dark:bg-white/[0.025] dark:text-fg-dim">
                <div class="font-medium text-black dark:text-fg">Recommended Doppler token</div>
                <p>Use a read-only <span class="font-medium">Service Token</span> (dp.st.*). It is pinned to one
                    project and config. Create it in Doppler under Project &gt; Config &gt; Access.</p>
                <a href="https://dashboard.doppler.com?ref=coolify.io" target="_blank" rel="noopener noreferrer" class="button mt-2">
                    Open Doppler dashboard
                    <ExternalLink />
                </a>
            </div>
        {:else if form.provider === 'infisical'}
            <div class="rounded-lg border border-neutral-200 bg-neutral-50 p-3 text-[11px] leading-5 text-neutral-600 dark:border-white/[0.08] dark:bg-white/[0.025] dark:text-fg-dim">
                <div class="font-medium text-black dark:text-fg">Infisical machine identity</div>
                <p>Create a machine identity with Universal Auth and read access to your project. Paste the client
                    ID above and the client secret in the secret field.</p>
                <a href="https://app.infisical.com?ref=coolify.io" target="_blank" rel="noopener noreferrer" class="button mt-2">
                    Open Infisical Cloud
                    <ExternalLink />
                </a>
            </div>
        {:else if form.provider === 'vault'}
            <div class="rounded-lg border border-neutral-200 bg-neutral-50 p-3 text-[11px] leading-5 text-neutral-600 dark:border-white/[0.08] dark:bg-white/[0.025] dark:text-fg-dim">
                <div class="font-medium text-black dark:text-fg">Vault token</div>
                <p>Use a token with read access to your KV v2 secrets. Prefer a periodic or long-lived token —
                    deployments fail when the token expires.</p>
                <a href="https://portal.cloud.hashicorp.com?ref=coolify.io" target="_blank" rel="noopener noreferrer" class="button mt-2">
                    Open HCP Vault
                    <ExternalLink />
                </a>
            </div>
        {/if}

        <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
            <Button type="submit" isHighlighted loading={form.processing}>
                Validate and add
            </Button>
        </div>
    </form>
</div>
