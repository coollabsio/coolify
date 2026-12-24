<script lang="ts" module>
    export type AdvancedSettingsForm = {
        is_registration_enabled: boolean;
        disable_registration_when_oauth_enabled: boolean;
        do_not_track: boolean;
        is_dns_validation_enabled: boolean;
        custom_dns_servers: string | null;
        is_api_enabled: boolean;
        allowed_ips: string | null;
        trusted_proxies: string | null;
        is_sponsorship_popup_enabled: boolean;
        disable_two_step_confirmation: boolean;
        is_passkey_enabled: boolean;
        is_mcp_server_enabled: boolean;
        is_terminal_api_enabled: boolean;
        webhook_allowed_internal_hosts: string | null;
        webhook_allow_localhost: boolean;
        domain_connect_private_key: string | null;
        avatar_storage: string;
        image_cdn_url: string | null;
        file_download_storage: string;
        upload_storage: string;
        server_validation_rate_limit_seconds: string | null;
        server_validation_max_failures_per_ip: string | null;
        server_validation_max_failures_per_team: string | null;
    };

    type BooleanField = { [K in keyof AdvancedSettingsForm]: AdvancedSettingsForm[K] extends boolean ? K : never }[keyof AdvancedSettingsForm];

    /** The fields that only the Save button saves (the `targets` of the Blade <x-unsaved-bar>). */
    const unsavedBarFields = ['custom_dns_servers', 'allowed_ips', 'trusted_proxies', 'webhook_allowed_internal_hosts', 'webhook_allow_localhost', 'domain_connect_private_key', 'image_cdn_url'] as const;
</script>

<script lang="ts">
    // livewire/settings/advanced.blade.php (Livewire\Settings\Advanced). Save posts the whole form
    // (submit()); a listbox with onChange="instantSave" posts it at once (instantSave()). The server answers
    // with the page, whose `form` prop is the form after the request, like the Livewire properties.
    import { router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import SettingsLayout from '@/components/settings/SettingsLayout.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import { postAction } from '@/components/security/api';
    import Callout from '@/components/ui/Callout.svelte';
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import ExperimentalBadge from '@/components/ui/ExperimentalBadge.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SettingsSubsection from '@/components/ui/SettingsSubsection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import InstanceCustomTheme, { type InstanceCustomThemeProps } from '@/components/settings/InstanceCustomTheme.svelte';

    let { form: serverForm, fieldErrors, canUpdate, storageOptions, isCloud, isDev, mcpUrl, baseUrl, apiTokensUrl, domainConnect, urls, customTheme, nodes, flux }: {
        form: Partial<AdvancedSettingsForm>;
        fieldErrors: Partial<Record<keyof AdvancedSettingsForm, string>>;
        canUpdate: boolean;
        storageOptions: ListboxOption[];
        isCloud: boolean;
        isDev: boolean;
        mcpUrl: string;
        baseUrl: string;
        apiTokensUrl: string;
        domainConnect: { keyConfigured: boolean; envKeyConfigured: boolean } | null;
        urls: { submit: string; instantSave: string; clearDomainConnectPrivateKey: string; nodes: string; fluxUrl: string };
        customTheme: InstanceCustomThemeProps;
        nodes: { enabled: boolean };
        flux: { host: string | null; port: string | null; defaultPort: string; fluxUrl: string | null; fluxDefaultHost: string | null; fluxUrlFromEnvironment: boolean };
    } = $props();

    // svelte-ignore state_referenced_locally
    let form = $state<AdvancedSettingsForm>({ ...(serverForm as AdvancedSettingsForm) });
    // The form as the server last saw it (the Livewire snapshot that wire:dirty compares with).
    // svelte-ignore state_referenced_locally
    let snapshot = $state<AdvancedSettingsForm>({ ...(serverForm as AdvancedSettingsForm) });
    let saving = $state(false);

    // Each response carries the form after the request. A typed Domain Connect key is not sent back, so the
    // field keeps it until a save clears it.
    $effect.pre(() => {
        const next = serverForm;
        untrack(() => {
            form = { ...form, ...next };
            snapshot = { ...snapshot, ...next };
        });
    });

    const isDirty = (field: keyof AdvancedSettingsForm): boolean => (form[field] ?? '') !== (snapshot[field] ?? '');
    const formDirty = $derived(unsavedBarFields.some((field) => isDirty(field)));

    // The callouts follow the last request, like the Blade @if blocks that render on the server.
    const isOpenToEverySource = $derived(
        snapshot.is_api_enabled && (!snapshot.allowed_ips || snapshot.allowed_ips.split(',').map((ip) => ip.trim()).includes('0.0.0.0')),
    );
    const fileDownloadOptions = $derived<ListboxOption[]>([
        { value: 'stream', label: 'Stream through Coolify' },
        ...storageOptions.filter((option) => option.value !== 'local'),
    ]);
    const uploadStorageOptions = $derived<ListboxOption[]>([
        { value: 'local', label: 'Upload to Coolify' },
        ...storageOptions.filter((option) => option.value !== 'local'),
    ]);

    function post(url: string): Promise<void> {
        const sent = { ...form };
        snapshot = sent;
        saving = true;

        return new Promise((resolve) => {
            router.post(url, sent, {
                preserveScroll: true,
                preserveState: true,
                // The shell props (navigation) of a POST would describe the POST route, so they stay as they are.
                // `confirmation` carries the two-step setting to the confirmation dialogs.
                only: ['form', 'fieldErrors', 'domainConnect', 'storageOptions', 'confirmation'],
                onFinish: () => {
                    saving = false;
                    resolve();
                },
            });
        });
    }

    const submit = (): Promise<void> => post(urls.submit);
    const instantSave = (): Promise<void> => post(urls.instantSave);

    // svelte-ignore state_referenced_locally
    let nodesEnabled = $state(nodes.enabled ? '1' : '0');
    // svelte-ignore state_referenced_locally
    let fluxHost = $state(flux.host);
    // svelte-ignore state_referenced_locally
    let fluxPort = $state(flux.port);
    // svelte-ignore state_referenced_locally
    let fluxSnapshot = $state({ host: flux.host, port: flux.port });
    let savingFlux = $state(false);
    const fluxUrlPort = $derived(flux.fluxUrl ? (flux.fluxUrl.match(/:(\d+)\/?$/)?.[1] ?? '') : '');

    /** Livewire saveNodesEnabled(): the answer loads the page again, so the navigation follows the setting. */
    const saveNodesEnabled = (): void => router.post(urls.nodes, { enabled: nodesEnabled === '1' }, { preserveScroll: true, preserveState: true });

    async function saveFluxUrl(): Promise<void> {
        savingFlux = true;
        const sent = { host: fluxHost, port: fluxPort === null || fluxPort === '' ? null : String(fluxPort) };
        fluxSnapshot = sent;
        try {
            const body = await postAction(urls.fluxUrl, sent);
            fluxHost = body.host as string | null;
            fluxSnapshot = { ...sent, host: fluxHost };
            router.reload({ only: ['flux'] });
        } catch {
            // postAction() showed the error toast.
        } finally {
            savingFlux = false;
        }
    }

    /** A Blade listbox with boolean option values, bound to a boolean field. */
    function booleanOptions(options: [boolean, string][]): ListboxOption[] {
        return options.map(([value, label]) => ({ value: value ? '1' : '0', label }));
    }

    const registrationOptions = booleanOptions([[true, 'Anyone can register'], [false, 'Registration disabled']]);
    const oauthRegistrationOptions = booleanOptions([[false, 'Allow password registration'], [true, 'Disable when OAuth is enabled']]);
    const twoStepOptions = booleanOptions([[false, 'Require two-step confirmation'], [true, 'Skip two-step confirmation']]);
    const enabledOptions = booleanOptions([[true, 'Enabled'], [false, 'Disabled']]);
    const localhostOptions = booleanOptions([[true, 'Allowed'], [false, 'Blocked']]);
    const telemetryOptions = booleanOptions([[false, 'Enabled'], [true, 'Disabled']]);
</script>

{#snippet booleanListbox(field: BooleanField, label: string, helper: string, options: ListboxOption[], instant = true, disabled = false)}
    <Listbox id={field} {label} {helper} {options} {disabled}
        bind:value={() => (form[field] ? '1' : '0'), (value) => (form[field] = value === '1')}
        onchange={instant ? instantSave : undefined} />
{/snippet}

<SettingsLayout>
    <form onsubmit={(event) => { event.preventDefault(); submit(); }} class="application-settings-form flex min-w-0 flex-col gap-6">
        <UnsavedBar dirty={formDirty} {saving} onsave={submit} />

        <SettingsSection id="access-section" title="Access and API">
            <div class="grid gap-4 lg:grid-cols-2">
                {@render booleanListbox('is_registration_enabled', 'Registration', 'Allow users to create their own account. When disabled, only administrators can create accounts.', registrationOptions)}
                {@render booleanListbox('disable_registration_when_oauth_enabled', 'Password registration with OAuth', 'Hide password registration whenever at least one OAuth provider is enabled.', oauthRegistrationOptions, true, !canUpdate)}
                {@render booleanListbox('disable_two_step_confirmation', 'Destructive action confirmation', 'Choose whether destructive actions require password and text confirmation.', twoStepOptions)}
                {@render booleanListbox('is_passkey_enabled', 'Passkeys', 'Let users sign in with a passkey. Passkeys need an HTTPS instance URL. Stored passkeys are kept when this is disabled.', enabledOptions, true, !canUpdate)}
            </div>
            <SettingsSubsection id="api-section" title="API and MCP">
                <div class="grid gap-4 lg:grid-cols-2">
                    {@render booleanListbox('is_api_enabled', 'API access', 'Allow authenticated requests to the Coolify REST API. This setting does not control the MCP server.', enabledOptions)}
                    {@render booleanListbox('is_mcp_server_enabled', 'MCP server', 'Expose the authenticated Streamable HTTP endpoint at /mcp. MCP can read and change resources while API access is disabled. Disable this to remove MCP access.', enabledOptions)}
                    {@render booleanListbox('is_terminal_api_enabled', 'Terminal API', 'Allows API tokens with the terminal permission to run commands on servers and in application containers. Each team must also enable it.', enabledOptions)}
                    <div class="lg:col-span-2">
                        <Input id="allowed_ips" label="Allowed IPs" bind:value={form.allowed_ips} dirty={isDirty('allowed_ips')} error={fieldErrors.allowed_ips}
                            helper="Applies to the REST API and the MCP endpoint. Comma-separated IPs or CIDR ranges. Empty or 0.0.0.0 allows all sources."
                            placeholder="192.168.1.100, 10.0.0.0/8" />
                    </div>
                    <div class="lg:col-span-2">
                        <Input id="trusted_proxies" label="Trusted proxies" bind:value={form.trusted_proxies} dirty={isDirty('trusted_proxies')} error={fieldErrors.trusted_proxies}
                            helper="Reverse proxies whose X-Forwarded-For header gives the client IP for Allowed IPs, login rate limits, and audit logs. Comma-separated IPs, CIDR ranges, or container names. Empty trusts every proxy on the Docker networks of Coolify and on this host. Set it to coolify-proxy (and your other proxies) so that other containers cannot set their client IP."
                            placeholder="coolify-proxy, 172.18.0.1" />
                    </div>
                </div>
                {#if isOpenToEverySource}
                    <Callout type="warning" title="API access is open to every source" class="mt-4">
                        Restrict the allowlist before using API access on a public production instance.
                    </Callout>
                {/if}
                {#if snapshot.is_mcp_server_enabled}
                    <Callout type="info" title="MCP endpoint" class="mt-4">
                        <div class="flex items-center gap-1">
                            <code>{mcpUrl}</code>
                            <CopyButton value={mcpUrl} label="Copy MCP endpoint" />
                        </div>
                        Authenticate with a bearer token from
                        <AppLink href={apiTokensUrl} class="font-medium underline">Keys & Tokens → API Tokens</AppLink>.
                    </Callout>
                {/if}
            </SettingsSubsection>
        </SettingsSection>

        <SettingsSection id="network-section" title="Network" helper="Domain validation and the internal targets that outbound requests may reach.">
            <SettingsSubsection first id="dns-section" title="DNS validation">
                <div class="grid gap-4 lg:grid-cols-2">
                    {@render booleanListbox('is_dns_validation_enabled', 'DNS validation', 'Validate custom domains before deployment.', enabledOptions)}
                    <Input id="custom_dns_servers" label="Custom DNS servers" bind:value={form.custom_dns_servers} dirty={isDirty('custom_dns_servers')}
                        helper="Comma-separated resolvers. Leave empty to use system defaults." placeholder="1.1.1.1, 8.8.8.8" />
                </div>
            </SettingsSubsection>
            {#if isCloud && domainConnect}
                <SettingsSubsection id="domain-connect-section" title="Domain Connect"
                    helper="Optional RSA private key used to sign Cloudflare Domain Connect apply URLs on Coolify Cloud. Leave blank to keep the existing key.">
                    <div class="grid gap-4">
                        <Input id="domain_connect_private_key" type="password" allowToPeak label="Domain Connect private key (PEM)"
                            bind:value={form.domain_connect_private_key} dirty={isDirty('domain_connect_private_key')}
                            helper="Paste a PEM private key to set or rotate. Public key must be published at domainconnect.coolify.io. Env DOMAIN_CONNECT_PRIVATE_KEY is used as a fallback when this is empty."
                            placeholder="-----BEGIN PRIVATE KEY-----" />
                        {#if domainConnect.keyConfigured}
                            <div class="flex flex-wrap items-center gap-2">
                                <StatusBadge status="Key configured" type="success" />
                                <Button type="button" isError onclick={() => post(urls.clearDomainConnectPrivateKey)}>Remove key</Button>
                            </div>
                        {:else if domainConnect.envKeyConfigured}
                            <StatusBadge status="Using DOMAIN_CONNECT_PRIVATE_KEY from environment" type="neutral" />
                        {:else}
                            <Callout type="info" title="Not configured">
                                Automated Cloudflare DNS (Domain Connect) stays hidden until a private key is set.
                            </Callout>
                        {/if}
                    </div>
                </SettingsSubsection>
                <SettingsSubsection id="server-validation-section" title="Server validation"
                    helper="Limits failed SSH validations, so users cannot make Coolify Cloud try logins on hosts that they do not own. Successful connections do not count.">
                    <div class="grid gap-4 lg:grid-cols-3">
                        <Input id="server_validation_rate_limit_seconds" type="number" min="60" max="86400" label="Rate limit window (seconds)"
                            bind:value={form.server_validation_rate_limit_seconds} dirty={isDirty('server_validation_rate_limit_seconds')}
                            helper="The period in which Coolify counts failed validations. From 60 to 86400 seconds." />
                        <Input id="server_validation_max_failures_per_ip" type="number" min="1" max="1000" label="Max failed validations per IP"
                            bind:value={form.server_validation_max_failures_per_ip} dirty={isDirty('server_validation_max_failures_per_ip')}
                            helper="For one target IP, from all teams together, in the window. From 1 to 1000." />
                        <Input id="server_validation_max_failures_per_team" type="number" min="1" max="10000" label="Max failed validations per team"
                            bind:value={form.server_validation_max_failures_per_team} dirty={isDirty('server_validation_max_failures_per_team')}
                            helper="For one team, to all IPs together, in the window. From 1 to 10000." />
                    </div>
                </SettingsSubsection>
            {/if}
            <SettingsSubsection id="endpoint-section" title="Outbound endpoints">
                <div class="flex flex-col gap-4">
                    <Textarea id="webhook_allowed_internal_hosts" rows={4} label="Allowed internal targets"
                        bind:value={form.webhook_allowed_internal_hosts} dirty={isDirty('webhook_allowed_internal_hosts')}
                        helper="Hostnames, IPs, or CIDR ranges separated by commas or new lines." placeholder="hooks.company.local, 10.50.0.0/16" />
                    <div class="max-w-md">
                        {@render booleanListbox('webhook_allow_localhost', 'Localhost targets', 'Loopback targets must also be present in the allowlist.', localhostOptions, false)}
                    </div>
                </div>
            </SettingsSubsection>
        </SettingsSection>

        <SettingsSection id="nodes-section" title="Nodes and clusters">
            {#snippet badges()}
                <ExperimentalBadge />
            {/snippet}
            <div class="grid gap-4 lg:grid-cols-2">
                <Listbox id="is_nodes_enabled" label="Nodes" options={enabledOptions} disabled={!canUpdate}
                    helper="Show cluster servers and clusters to all teams. Only instance admins can change this setting. If you disable Nodes, existing Nodes stay connected and their applications continue to run, but users cannot open or change them."
                    bind:value={nodesEnabled} onchange={saveNodesEnabled} />
                <div class="flex flex-col gap-4 lg:col-span-2">
                    <div class="grid gap-4 lg:grid-cols-2">
                        <Input id="flux_host" label="Flux host" bind:value={fluxHost} disabled={!canUpdate} dirty={(fluxHost ?? '') !== (fluxSnapshot.host ?? '')}
                            helper="The DNS name or IP address of this server that Nodes use to reach Flux. Empty uses the instance domain, else the public IP address."
                            placeholder={flux.fluxDefaultHost ?? 'flux.example.com'} />
                        <Input id="flux_port" type="number" min="1" max="65535" label="Flux port" bind:value={fluxPort} disabled={!canUpdate}
                            dirty={String(fluxPort ?? '') !== (fluxSnapshot.port ?? '')}
                            helper="The TCP port that Nodes connect to. Coolify publishes Flux on host port {flux.defaultPort} (FLUX_PORT)."
                            placeholder={flux.defaultPort} />
                    </div>
                    <div class="flex flex-wrap items-center gap-3">
                        <Button type="button" disabled={!canUpdate} loading={savingFlux} onclick={saveFluxUrl}>Save Flux URL</Button>
                    </div>
                    {#if flux.fluxUrlFromEnvironment}
                        <StatusBadge status="Using FLUX_PUBLIC_URL from environment" type="neutral" />
                    {/if}
                    {#if flux.fluxUrl}
                        <Callout type="info" title="Open the Flux port">
                            Nodes connect to <span class="font-mono">{flux.fluxUrl}</span>. Allow inbound TCP port
                            {fluxUrlPort} from every Node to this server in its firewall.
                            Node onboarding checks this connection before it installs Sentinel.
                        </Callout>
                    {:else}
                        <Callout type="warning" title="No Flux URL">
                            Set the Flux host, or set the instance domain or public IP address, before you add a Node.
                        </Callout>
                    {/if}
                </div>
                {#if nodesEnabled !== '1'}
                    <div class="lg:col-span-2">
                        <Callout type="warning" title="Cluster applications continue to run">
                            Coolify hides the cluster pages and blocks new clusters, cluster servers, and cluster
                            applications. Existing Nodes stay connected and their applications continue to run.
                            Webhooks and the API can still deploy existing cluster applications.
                            To stop a cluster application, enable Nodes and stop the application first.
                        </Callout>
                    </div>
                {/if}
            </div>
        </SettingsSection>

        <SettingsSection id="interface-section" title="Interface and telemetry">
            <div class="grid gap-4 lg:grid-cols-2">
                {@render booleanListbox('do_not_track', 'Anonymous telemetry', 'Control installation counting and error reports.', telemetryOptions)}
                <div class="flex flex-col gap-2">
                    {@render booleanListbox('is_sponsorship_popup_enabled', 'Sponsorship reminders', 'Show the monthly project sponsorship reminder.', enabledOptions)}
                    {#if isDev}
                        <Button type="button" onclick={() => window.dispatchEvent(new CustomEvent('show-sponsorship-reminder'))}>
                            Show sponsorship reminder
                        </Button>
                    {/if}
                </div>
            </div>
        </SettingsSection>

        <SettingsSection id="storage-section" title="Storage" helper="Where Coolify stores uploaded images and how users download files.">
            <SettingsSubsection first id="avatar-storage-section" title="Image storage"
                helper="Choose where compressed profile pictures and project icons are stored. Use S3 for multi-instance or cloud deployments so every application replica can access the same files.">
                <div class="flex max-w-md flex-col gap-4">
                    <Listbox id="avatar_storage" label="Storage destination" options={storageOptions} bind:value={form.avatar_storage} onchange={instantSave} />
                    <Input id="image_cdn_url" label="Image CDN URL" bind:value={form.image_cdn_url} dirty={isDirty('image_cdn_url')}
                        helper="Optional public URL (for example a CDN or public bucket domain) that serves profile pictures and project icons stored on S3. Leave empty to serve them through Coolify."
                        placeholder="https://images.example.com" />
                </div>
                {#if storageOptions.length === 1}
                    <Callout type="info" title="No usable S3 storage configured" class="mt-4">
                        Add and test an S3-compatible storage under Storages before selecting it here.
                    </Callout>
                {/if}
            </SettingsSubsection>
            <SettingsSubsection id="file-download-storage-section" title="File downloads"
                helper="Choose how files from the container file browser and backups are downloaded. Streaming sends each file through this Coolify instance (file browser: up to 1 GB). With S3, the server uploads the file to the bucket and the browser downloads it from S3, up to 5 GB; larger backups are streamed. S3 download links expire after 15 minutes, and the files are deleted after 6 hours.">
                <div class="flex max-w-md flex-col gap-4">
                    <Listbox id="file_download_storage" label="Download method" options={fileDownloadOptions} bind:value={form.file_download_storage} onchange={instantSave} />
                </div>
                <Callout type="info" title="Bucket auto-delete rule" class="mt-4">
                    When you select an S3 storage, Coolify adds a lifecycle rule that deletes objects under
                    <span class="font-mono">coolify-file-downloads/</span> after 1 day, as a safety net. The selected
                    storage must be reachable from your servers, and the S3 provider must support lifecycle rules.
                </Callout>
            </SettingsSubsection>
            <SettingsSubsection id="upload-storage-section" title="Uploads"
                helper="Choose where files go that users upload in the browser (database imports and static site archives). With S3, the browser uploads each file straight to the bucket, so it does not use disk space on this instance, and the servers download it from S3. Coolify deletes each file when it no longer needs it. Database imports through the API still go to this instance. Static site archives through the API use POST /api/v1/applications/archive/uploads/s3.">
                <div class="flex max-w-md flex-col gap-4">
                    <Listbox id="upload_storage" label="Upload storage" options={uploadStorageOptions} bind:value={form.upload_storage} onchange={instantSave} />
                </div>
                <Callout type="info" title="Bucket rules" class="mt-4">
                    When you select an S3 storage, Coolify adds a CORS rule that allows <span class="font-mono">PUT</span>
                    from <span class="font-mono">{baseUrl}</span>, and a lifecycle rule that deletes objects under
                    <span class="font-mono">coolify-uploads/</span> after 1 day, as a safety net. If your S3 provider does not
                    accept these API calls, add the CORS rule yourself. The bucket must be reachable from the browsers of your users
                    and from your servers.
                </Callout>
            </SettingsSubsection>
        </SettingsSection>
    </form>
    <div class="mt-6">
        <InstanceCustomTheme {...customTheme} />
    </div>
</SettingsLayout>
