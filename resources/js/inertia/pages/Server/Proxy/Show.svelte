<script lang="ts" module>
    /** UpdateProxySettings::rules() fields (the Livewire properties of Livewire\Server\Proxy). */
    export type ProxyForm = {
        generateExactLabels: boolean;
        redirectEnabled: boolean;
        redirectUrl: string | null;
        certificateResolver: string | null;
        customErrorPage: string | null;
    };

    /** GetProxyVersionWarnings::handle(). */
    export type ProxyWarnings = {
        traefikVersionForWarning: string | null;
        latestTraefikVersion: string | null;
        isTraefikOutdated: boolean;
        newerTraefikBranchAvailable: string | null;
        latestNewerTraefikVersion: string | null;
        outdatedCaddyImage: string | null;
    };
</script>

<script lang="ts">
    // livewire/server/proxy/show.blade.php with livewire/server/proxy.blade.php (Livewire\Server\Proxy): the proxy
    // choice, the routing settings (instant saves), and the proxy compose file in Monaco (Save / Reset). The
    // start, stop, and restart buttons are in ServerLayout.
    import { router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import { postAction, succeeded } from '@/components/server-proxy/action';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption } from '@/components/ui/Listbox.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import Skeleton from '@/components/ui/Skeleton.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { onTeamEvent } from '@/lib/realtime';
    import { toast } from '@/lib/toast';

    type Proxy = {
        type: string | null;
        status: string;
        statusLabel: string;
        isTraefik: boolean;
        isCaddy: boolean;
        isSwarm: boolean;
        changed: boolean;
        pending: boolean;
        configurationFilePath: string;
        warnings: ProxyWarnings;
        recommendedCaddyImage: string;
        /** Server::$detected_traefik_version is set. */
        hasDetectedVersion: boolean;
    };

    let { serverLayout, isFunctional, canUpdate, proxy, form: serverForm, errorPageMaxKb, serverName, urls }: {
        serverLayout: ServerLayoutData;
        isFunctional: boolean;
        canUpdate: boolean;
        proxy: Proxy;
        form: ProxyForm;
        errorPageMaxKb: number;
        serverName: string;
        urls: Record<'select' | 'switch' | 'settings' | 'redirect' | 'resetErrorPage' | 'save' | 'configuration' | 'resetConfiguration', string>;
    } = $props();

    // svelte-ignore state_referenced_locally
    let form = $state<ProxyForm>({ ...serverForm });
    // The values as the server last saw them (the Livewire snapshot that wire:dirty compares with).
    // svelte-ignore state_referenced_locally
    let snapshot = $state<ProxyForm>({ ...serverForm });
    let proxySettings = $state<string | null>(null);
    let savedProxySettings = $state<string | null>(null);
    let loadedWarnings = $state<ProxyWarnings | null>(null);
    let loadingConfiguration = $state(false);
    let saving = $state(false);

    $effect.pre(() => {
        const next = serverForm;
        untrack(() => {
            form = { ...next };
            snapshot = { ...next };
        });
    });

    const warnings = $derived(loadedWarnings ?? proxy.warnings);
    const hasConfigurationFile = $derived(proxy.isTraefik || proxy.isCaddy);
    const isDirty = (field: keyof ProxyForm): boolean => String(form[field] ?? '') !== String(snapshot[field] ?? '');
    const formDirty = $derived((Object.keys(form) as (keyof ProxyForm)[]).some(isDirty) || proxySettings !== savedProxySettings);

    // Livewire: ProxyStatusChangedUI => $refresh.
    onTeamEvent('ProxyStatusChangedUI', ['proxy']);

    /** x-init="$wire.loadProxyConfiguration()" of the configuration section. */
    async function loadConfiguration(): Promise<void> {
        loadingConfiguration = true;
        const answer = await postAction<{ configuration: string | null; warnings: ProxyWarnings }>(urls.configuration);
        loadingConfiguration = false;
        if (answer) {
            proxySettings = answer.configuration;
            savedProxySettings = answer.configuration;
            loadedWarnings = answer.warnings;
        }
    }

    // Loads once per proxy type, like x-init when the section renders.
    let loadedFor: string | null = null;
    $effect(() => {
        const key = isFunctional && proxy.type && proxy.type !== 'NONE' && hasConfigurationFile ? proxy.type : null;
        if (key !== loadedFor) {
            loadedFor = key;
            if (key) {
                untrack(() => loadConfiguration());
            }
        }
    });

    const booleanOptions = (falseLabel: string, trueLabel: string): ListboxOption[] => [
        { value: 'false', label: falseLabel },
        { value: 'true', label: trueLabel },
    ];

    function formData(): Record<string, unknown> {
        return { ...form, redirectUrl: form.redirectUrl ?? '', certificateResolver: form.certificateResolver ?? '', customErrorPage: form.customErrorPage ?? '' };
    }

    /** onChange="instantSave": saves the labels and the certificate resolver; every field is validated. */
    async function instantSave(): Promise<void> {
        const sent = { ...form };
        const answer = await postAction(urls.settings, formData());
        if (succeeded(answer)) {
            snapshot = { ...snapshot, generateExactLabels: sent.generateExactLabels, certificateResolver: sent.certificateResolver };
        } else {
            snapshot = { ...snapshot, generateExactLabels: sent.generateExactLabels };
        }
    }

    /** onChange="instantSaveRedirect". */
    async function instantSaveRedirect(): Promise<void> {
        const sent = form.redirectEnabled;
        await postAction(urls.redirect, { redirectEnabled: sent });
        snapshot = { ...snapshot, redirectEnabled: sent };
    }

    async function resetCustomErrorPage(): Promise<void> {
        const answer = await postAction(urls.resetErrorPage);
        if (succeeded(answer)) {
            form.customErrorPage = null;
            snapshot = { ...snapshot, customErrorPage: null };
        }
    }

    /** wire:submit="submit". */
    async function submit(): Promise<void> {
        if (saving) {
            return;
        }
        const sent = { ...form };
        const sentSettings = proxySettings;
        saving = true;
        const answer = await postAction<{ warnings?: ProxyWarnings }>(urls.save, { ...formData(), proxySettings: sentSettings });
        saving = false;
        if (succeeded(answer)) {
            snapshot = sent;
            savedProxySettings = sentSettings;
            // Livewire recomputes the version callouts on each render.
            loadedWarnings = answer?.warnings ?? loadedWarnings;
            // dispatch('refreshServerShow'): the navbar shows the changed configuration.
            router.reload({ only: ['proxy', 'serverLayout'] });
        }
    }

    async function resetConfiguration(): Promise<true> {
        saving = true;
        const answer = await postAction<{ configuration?: string; warnings?: ProxyWarnings }>(urls.resetConfiguration);
        saving = false;
        if (succeeded(answer) && answer?.configuration !== undefined) {
            proxySettings = answer.configuration;
            savedProxySettings = answer.configuration;
            loadedWarnings = answer.warnings ?? null;
            router.reload({ only: ['proxy', 'serverLayout'] });
        }
        return true;
    }

    /** selectProxy() and changeProxy() end with reloadWindow. */
    async function reloadingAction(url: string, data: Record<string, unknown> = {}): Promise<true> {
        const answer = await postAction<{ reload?: boolean }>(url, data);
        if (answer?.reload) {
            router.reload();
        }
        return true;
    }

    const proxyOptions = [
        { value: 'NONE', title: 'Custom', description: 'Manage the proxy outside Coolify.' },
        { value: 'TRAEFIK', title: 'Traefik', description: 'Use the default Coolify proxy.' },
        { value: 'CADDY', title: 'Caddy', description: 'Use the Coolify Caddy integration.' },
    ];
</script>

{#snippet proxyChoice()}
    <SettingsSection title="Proxy configuration" helper="Choose the reverse proxy implementation for this server.">
        {#if canUpdate}
            <div class="grid gap-3 lg:grid-cols-3">
                {#each proxyOptions as option (option.value)}
                    <button type="button" onclick={() => reloadingAction(urls.select, { proxy_type: option.value })}
                        class="rounded-lg p-4 text-left ring-1 ring-neutral-200 transition-colors hover:bg-neutral-50 dark:ring-white/[0.08] dark:hover:bg-white/[0.04]">
                        <p class="text-sm font-medium text-neutral-950 dark:text-fg">{option.title}</p>
                        <p class="mt-1 text-xs leading-5 text-neutral-500 dark:text-fg-dim">
                            {option.description}
                        </p>
                    </button>
                {/each}
            </div>
        {/if}
    </SettingsSection>
{/snippet}

<ServerLayout {serverLayout} activeMenu="proxy" activeSubMenu="configuration">
    {#if isFunctional}
        <div class="w-full">
            <div class="application-settings-form flex w-full flex-col gap-6">
                {#if !proxy.type}
                    {@render proxyChoice()}
                {:else if proxy.type === 'NONE'}
                    <SettingsSection title="Custom proxy" helper="Coolify will not manage a reverse proxy for this server.">
                        {#snippet actions()}
                            {#if canUpdate}
                                <Button onclick={() => reloadingAction(urls.switch)}>Switch proxy</Button>
                            {/if}
                        {/snippet}
                        <Callout type="info" title="Custom proxy selected">
                            Configure and operate the proxy outside Coolify.
                        </Callout>
                    </SettingsSection>
                {:else}
                    <form onsubmit={(event) => { event.preventDefault(); submit(); }} class="contents">
                        <UnsavedBar dirty={formDirty} {saving} onsave={submit} />

                        <fieldset class="contents" disabled={saving}>
                            <SettingsSection id="server-proxy-overview-section" title="Proxy configuration"
                                helper="Configure the reverse proxy and request handling for this server.">
                                {#snippet actions()}
                                    <div class="flex items-center gap-2">
                                        <StatusBadge status={proxy.statusLabel} type={proxy.status.includes('running') ? 'success' : 'neutral'} />
                                        {#if proxy.status === 'exited' || proxy.status === 'removing'}
                                            {#if canUpdate}
                                                <ModalConfirmation title="Confirm Proxy Switching?" buttonTitle="Switch proxy"
                                                    actions={['Custom proxy configurations may be reset to their default settings.']}
                                                    warningMessage="Review the proxy switching guide before continuing."
                                                    step2ButtonText="Switch Proxy" confirmWithText={false} confirmWithPassword={false}
                                                    onsubmit={() => reloadingAction(urls.switch)} />
                                            {/if}
                                        {:else}
                                            <Button authDisabled={!canUpdate} disabled={!canUpdate}
                                                onclick={() => toast('error', 'Error', 'The running proxy must be stopped before switching.')}>
                                                Switch proxy
                                            </Button>
                                        {/if}
                                    </div>
                                {/snippet}

                                {#if proxy.changed}
                                    <Callout type="warning" title="Your configuration changed, please restart the proxy." />
                                {:else if proxy.pending}
                                    <Callout type="warning" title="Restart required">
                                        Restart the proxy to apply TLS certificate changes.
                                    </Callout>
                                {:else}
                                    <div class="flex items-start gap-3">
                                        <div
                                            class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 dark:bg-white/[0.06] dark:text-fg-dim">
                                            <Reicon name="servers" />
                                        </div>
                                        <div>
                                            <p class="text-sm font-medium text-neutral-950 dark:text-fg">
                                                {proxy.type.charAt(0).toUpperCase() + proxy.type.slice(1).toLowerCase()}
                                            </p>
                                            <p class="mt-1 text-xs text-neutral-500 dark:text-fg-dim">
                                                Saved and running configuration are synchronized.
                                            </p>
                                        </div>
                                    </div>
                                {/if}
                            </SettingsSection>

                            <SettingsSection id="server-proxy-routing-section" title="Routing behavior"
                                helper="Control generated labels and requests that do not match a running resource.">
                                <div class="grid gap-4 lg:grid-cols-2">
                                    <Listbox id="generateExactLabels" label="Generated labels"
                                        options={booleanOptions('Labels for all supported proxies', 'Labels for the active proxy only')}
                                        bind:value={() => String(form.generateExactLabels), (value) => (form.generateExactLabels = value === 'true')}
                                        onchange={instantSave}>
                                        {#snippet helper()}
                                            <ul class="list-disc space-y-1 pl-4"><li><span class="font-semibold">All supported proxies:</span> Traefik and Caddy labels are both generated, so switching the proxy keeps routing working.</li><li><span class="font-semibold">Active proxy only:</span> generates fewer labels, but all resources must be redeployed to become accessible again after each proxy switch.</li></ul>
                                        {/snippet}
                                    </Listbox>
                                    <Listbox id="redirectEnabled" label="Unknown requests"
                                        helper="Control the 503 response for unknown hosts and stopped services. Custom request handling shows an error page or redirects to a URL."
                                        options={booleanOptions('Return the default 503 response', 'Use custom request handling')}
                                        bind:value={() => String(form.redirectEnabled), (value) => (form.redirectEnabled = value === 'true')}
                                        onchange={instantSaveRedirect} />
                                    {#if form.redirectEnabled}
                                        <Input id="redirectUrl" label="Redirect URL" placeholder="https://app.coolify.io" disabled={!canUpdate}
                                            helper="Leave empty to return a 503 response instead of redirecting."
                                            bind:value={form.redirectUrl} dirty={isDirty('redirectUrl')} />
                                    {/if}
                                    {#if proxy.isTraefik}
                                        <Input id="certificateResolver" label="Certificate resolver" placeholder="letsencrypt" disabled={!canUpdate}
                                            helper="Traefik certificate resolver for generated HTTPS routes. Leave empty if Traefik uses your own certificates (for example Cloudflare Origin CA certificates in a dynamic configuration). Redeploy resources to apply the change."
                                            bind:value={form.certificateResolver} dirty={isDirty('certificateResolver')} />
                                    {/if}
                                </div>
                                {#if form.redirectEnabled && !proxy.isSwarm}
                                    <div class="mt-4 flex flex-col gap-2">
                                        <Textarea id="customErrorPage" rows={10} monospace label="Custom error page (HTML)" disabled={!canUpdate}
                                            placeholder="Leave empty to use the Coolify default error page."
                                            helper="One self-contained HTML file (max {errorPageMaxKb} KB) with inline CSS and images. Visitors see it with a 503 status for unknown domains and for stopped, deploying or unhealthy resources. A Redirect URL takes priority over this page."
                                            bind:value={form.customErrorPage} dirty={isDirty('customErrorPage')} />
                                        {#if canUpdate}
                                            <div class="flex gap-2">
                                                <Button type="button" onclick={resetCustomErrorPage}>Reset to default</Button>
                                            </div>
                                        {/if}
                                    </div>
                                {/if}
                            </SettingsSection>

                            {#if hasConfigurationFile}
                                <SettingsSection id="server-proxy-file-section" title={proxy.isTraefik ? 'Traefik configuration' : 'Caddy configuration'}
                                    helper="Edit the generated proxy compose configuration used on this server.">
                                    {#snippet actions()}
                                        {#if canUpdate && proxySettings}
                                            <ModalConfirmation title="Reset Proxy Configuration?" buttonTitle="Reset configuration"
                                                actions={['Reset the proxy configuration to Coolify defaults.', 'Remove custom ports, entrypoints, and other manual changes.']}
                                                confirmationText={serverName} confirmationLabel="Confirm by entering the server name"
                                                shortConfirmationLabel="Server Name" step2ButtonText="Reset Configuration"
                                                confirmWithPassword={false} confirmWithText={true}
                                                onsubmit={resetConfiguration} />
                                        {/if}
                                    {/snippet}

                                    {#if proxy.isTraefik}
                                        {#if warnings.traefikVersionForWarning === 'latest'}
                                            <Callout type="warning" title="Unpinned Traefik version">
                                                The proxy uses the <span class="font-mono">latest</span> tag. Pin
                                                <span class="font-mono">traefik:{warnings.latestTraefikVersion}</span>
                                                for predictable updates.
                                            </Callout>
                                        {/if}
                                        {#if warnings.isTraefikOutdated}
                                            <Callout type="warning" title="Traefik patch update available">
                                                {proxy.hasDetectedVersion ? 'Running version' : 'Configured image'}
                                                v{(warnings.traefikVersionForWarning ?? '').replace(/^v+/, '')}. The latest patch
                                                for this branch is {warnings.latestTraefikVersion}. Test the update before applying it
                                                to production servers.
                                                <a class="font-medium underline" href="https://coolify.io/docs/core/networking/proxy/traefik/update"
                                                    target="_blank">Learn how to update Traefik.</a>
                                            </Callout>
                                        {/if}
                                        {#if warnings.newerTraefikBranchAvailable}
                                            <Callout type="info" title="New Traefik minor version available">
                                                {warnings.newerTraefikBranchAvailable} is available (latest patch:
                                                {warnings.latestNewerTraefikVersion}). Review the Traefik changelog for breaking
                                                changes before upgrading.
                                                <a class="font-medium underline" href="https://coolify.io/docs/core/networking/proxy/traefik/update"
                                                    target="_blank">Learn how to update Traefik.</a>
                                            </Callout>
                                        {/if}
                                    {:else if warnings.outdatedCaddyImage}
                                        <Callout type="warning" title="Caddy proxy image is outdated">
                                            The proxy configuration uses <span class="font-mono">{warnings.outdatedCaddyImage}</span>. Per-resource traffic analytics and
                                            current Caddy features need version 2.9 or newer. To fix this, change the image in the proxy configuration to
                                            <span class="font-mono">{proxy.recommendedCaddyImage}</span>, then restart the proxy.
                                        </Callout>
                                    {/if}

                                    {#if loadingConfiguration}
                                        <div role="status" class="mt-4 flex flex-col gap-2">
                                            <span class="sr-only">Loading proxy configuration</span>
                                            <Skeleton class="h-2.5 w-56 rounded-full" />
                                            <Skeleton class="h-96 w-full rounded-lg" />
                                        </div>
                                    {/if}

                                    {#if proxySettings}
                                        <div class={['relative mt-4', saving && 'pointer-events-none opacity-50']} aria-live="polite">
                                            {#if saving}
                                                <div class="absolute inset-0 z-20 flex items-center justify-center rounded-lg bg-white/75 backdrop-blur-[1px] dark:bg-black/55">
                                                    <div
                                                        class="flex items-center gap-2 rounded-lg bg-white px-3 py-2 text-xs font-medium text-neutral-700 shadow-sm ring-1 ring-neutral-200 dark:bg-coolgray-100 dark:text-fg dark:ring-white/10">
                                                        <Loading />
                                                        Updating proxy configuration…
                                                    </div>
                                                </div>
                                            {/if}
                                            <Textarea id="proxySettings" name="proxySettings" useMonacoEditor monacoEditorLanguage="yaml" rows={30}
                                                disabled={!canUpdate} label="Configuration file · {proxy.configurationFilePath}"
                                                bind:value={proxySettings} />
                                        </div>
                                    {/if}
                                </SettingsSection>
                            {/if}
                        </fieldset>
                    </form>
                {/if}
            </div>
        </div>
    {:else}
        <div class="application-settings-form w-full">
            <SettingsSection title="Proxy" helper="Configure the reverse proxy for this server.">
                <Empty size="sm" title="Server validation required" description="Validate this server before configuring its proxy." iconName="servers" />
            </SettingsSection>
        </div>
    {/if}
</ServerLayout>
