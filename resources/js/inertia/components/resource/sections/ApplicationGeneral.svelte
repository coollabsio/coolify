<script lang="ts">
    // livewire/project/application/general.blade.php (Livewire Project\Application\General) with
    // livewire/project/application/internal-access.blade.php (Sections\ApplicationGeneralSection). Every save answers
    // with the form values that the Livewire properties would hold afterwards (`form`); the props then reload.
    import { router } from '@inertiajs/svelte';
    import { onMount, untrack } from 'svelte';
    import ManagedLabelsDialog from '@/components/application-general/ManagedLabelsDialog.svelte';
    import Recommendations, { type RecommendationsProps } from '@/components/application-general/Recommendations.svelte';
    import RepositoryPaths from '@/components/application-general/RepositoryPaths.svelte';
    import SiteArchiveUpload, { type SiteArchiveUploadProps } from '@/components/static-archive/SiteArchiveUpload.svelte';
    import DomainConflictModal, { type DomainConflict } from '@/components/shared/DomainConflictModal.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import CopyInput from '@/components/ui/CopyInput.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Helper from '@/components/ui/Helper.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SettingsSubsection from '@/components/ui/SettingsSubsection.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import type { ConfirmationPayload } from '@/lib/confirmation';
    import { toast, type ToastType } from '@/lib/toast';
    import { sectionRequest, type SectionResource } from '../section';
    import { scrollToSettingsSection } from '../../../../page-globals.js';
    import { formState } from '@/lib/formState.svelte';
    import { sendJson } from '@/lib/http';
    import { onPropReload } from '@/lib/propReload';

    type Form = {
        name: string;
        description: string | null;
        installCommand: string | null;
        buildCommand: string | null;
        startCommand: string | null;
        buildPack: string;
        staticImage: string;
        baseDirectory: string;
        publishDirectory: string | null;
        portsExposes: string | null;
        portsMappings: string | null;
        customNetworkAliases: string | null;
        dockerfile: string | null;
        dockerfileLocation: string | null;
        dockerfileTargetBuild: string | null;
        dockerRegistryImageName: string | null;
        dockerRegistryImageTag: string | null;
        dockerComposeLocation: string | null;
        dockerComposeCustomStartCommand: string | null;
        dockerComposeCustomBuildCommand: string | null;
        customLabels: string | null;
        customDockerRunOptions: string | null;
        customDockerBuildOptions: string | null;
        preDeploymentCommand: string | null;
        preDeploymentCommandContainer: string | null;
        postDeploymentCommand: string | null;
        postDeploymentCommandContainer: string | null;
        customNginxConfiguration: string | null;
        httpBasicAuthUsername: string | null;
        httpBasicAuthPassword: string | null;
        httpBasicAuthHashAlgorithm: string;
        ipAllowlist: string | null;
        watchPaths: string | null;
        isHttpBasicAuthEnabled: boolean;
        isStatic: boolean;
        isSpa: boolean;
        isBuildServerEnabled: boolean;
        isPreserveRepositoryEnabled: boolean;
        isContainerLabelEscapeEnabled: boolean;
        isContainerLabelReadonlyEnabled: boolean;
        httpBasicAuthBcryptCost: number;
        httpBasicAuthArgon2idMemoryCost: number;
        httpBasicAuthArgon2idTimeCost: number;
        /** Display only. */
        siteType: 'dynamic' | 'static' | 'spa';
        dockerComposeRaw: string | null;
        dockerCompose?: string | null;
    };

    type Props = {
        canUpdate: boolean;
        mountToasts: { type: ToastType; title: string; description: string }[];
        form: Form;
        application: {
            id: number;
            fqdn: string | null;
            buildPack: string;
            hasDockerfile: boolean;
            couldSetBuildCommands: boolean;
            isStatic: boolean;
            isSpa: boolean;
            isContainerLabelReadonlyEnabled: boolean;
            isBuildServerEnabled: boolean;
            isRawComposeDeploymentEnabled: boolean;
            composeParsingVersion3: boolean;
            supportsWatchPaths: boolean;
            hasAdditionalServers: boolean;
            network: string;
            isArchiveSource: boolean;
            archiveVersion: string | null;
        };
        archiveUpload: SiteArchiveUploadProps | null;
        configFile: { readonly: boolean; readonlyBranch: string | null; configUrl: string | null; unlinkedHint: boolean };
        recommendations: RecommendationsProps;
        dockerBuildOptions: { options: string; placeholders: string };
        server: { isSwarm: boolean; canBuildApplications: boolean; supportsArgon2id: boolean; argon2idDescription: string };
        usesArgon2id: boolean;
        hasBuildServers: boolean;
        buildServerFallbackPolicy: string;
        publicAccess: { primaryDomain: string | null; domainCount: number };
        detectedPortInfo: { port: string | number; matches: boolean; isEmpty: boolean } | null;
        composeBuildCommandPreview: string;
        composeStartCommandPreview: string;
        urls: { domains: string; save: string; instantSave: string; buildPack: string; nginx: string; resetLabels: string; loadCompose: string; internalHostname: string; recommendationApply: string; recommendationDismiss: string; recommendationRestore: string };
    };

    type Answer = {
        form?: Form;
        fieldErrors?: Record<string, string>;
        domainConflicts?: DomainConflict[] | null;
        labelHostsLostOnManagedLabels?: string[];
        networkingSaved?: boolean;
    };

    let { sectionProps }: { resource: SectionResource; sectionProps: Props } = $props();

    /** The fields of the unsaved bar (x-unsaved-bar targets). */
    const dirtyFields: (keyof Form)[] = [
        'name', 'description', 'buildPack', 'staticImage', 'baseDirectory', 'dockerComposeLocation', 'dockerComposeCustomBuildCommand',
        'dockerComposeCustomStartCommand', 'watchPaths', 'dockerfileLocation', 'dockerfileTargetBuild', 'publishDirectory', 'installCommand',
        'buildCommand', 'startCommand', 'customNginxConfiguration', 'dockerfile', 'dockerRegistryImageName', 'dockerRegistryImageTag',
        'portsExposes', 'portsMappings', 'customNetworkAliases', 'customDockerRunOptions', 'customDockerBuildOptions', 'httpBasicAuthUsername', 'httpBasicAuthPassword',
        'ipAllowlist', 'preDeploymentCommand', 'preDeploymentCommandContainer', 'postDeploymentCommand', 'postDeploymentCommandContainer',
        'isContainerLabelReadonlyEnabled', 'isContainerLabelEscapeEnabled', 'customLabels',
    ];

    const { form, snapshot, isDirty, isFormDirty, load, markSaved } = formState(() => sectionProps.form);
    /** The form of the last page load: a field with another value has input that is not saved, or that the server refused. */
    // svelte-ignore state_referenced_locally
    let loaded: Form = { ...sectionProps.form };
    let errors = $state<Record<string, string>>({});
    let saving = $state(false);
    let loadingCompose = $state(false);
    let networkingOpen = $state(false);
    let conflicts = $state<DomainConflict[]>([]);
    let conflictOpen = $state(false);
    let lostHosts = $state<string[]>([]);
    let showRaw = $state(true);
    let internalHostname = $state<string | null>(null);
    let internalHostnameLoaded = $state(false);
    let internalHostnameRequest = 0;

    /** Shows the values of the server, except in the fields where `keeps` finds newer input. */
    function show(next: Form, keeps: (field: keyof Form) => boolean = isDirty): void {
        load(Object.fromEntries(Object.entries(next).filter(([field]) => !keeps(field as keyof Form))) as Partial<Form>);
    }

    onPropReload('sectionProps', () => {
        show(sectionProps.form, (field) => isDirty(field) || (form[field] ?? '') !== (loaded[field] ?? ''));
        loaded = { ...sectionProps.form };
    });

    const p = $derived(sectionProps);
    const canUpdate = $derived(p.canUpdate);
    // shouldDisable() of the Blade view.
    const disabled = $derived(loadingCompose || !canUpdate);
    const isCompose = $derived(form.buildPack === 'dockercompose');
    // A raw Compose deployment and an old Compose parser version do not get the proxy labels of these settings.
    const showsAuthentication = $derived(!isCompose || (p.application.composeParsingVersion3 && !p.application.isRawComposeDeploymentEnabled));
    const dirty = $derived(isFormDirty(dirtyFields));
    const showStatic = $derived(form.isStatic || form.buildPack === 'static');

    onMount(() => {
        for (const item of untrack(() => sectionProps.mountToasts)) {
            toast(item.type, item.title, item.description);
        }
    });

    // The InternalAccess component mounts (wire:init) each time the build pack leaves Docker Compose.
    $effect(() => {
        if (!isCompose) {
            untrack(() => void loadInternalHostname());
        }
    });

    // ResourceLayout.svelte sends this when the status or the container of this application changed.
    $effect(() => {
        const refresh = (): void => {
            if (!untrack(() => isCompose)) {
                void loadInternalHostname();
            }
        };
        window.addEventListener('resource-container-changed', refresh);
        return () => window.removeEventListener('resource-container-changed', refresh);
    });

    async function loadInternalHostname(): Promise<void> {
        const request = ++internalHostnameRequest;
        const { ok, body } = await sendJson<{ hostname?: string | null }>(sectionProps.urls.internalHostname, { method: 'POST' });
        if (request !== internalHostnameRequest) {
            return;
        }
        internalHostname = ok ? (body?.hostname ?? null) : null;
        internalHostnameLoaded = true;
    }

    /** Sends the form to a General endpoint and applies the answer like the Livewire round trip. */
    async function send(url: string, extra: Record<string, unknown> = {}): Promise<Answer | null> {
        saving = true;
        const payload = { ...form };
        const saved = { ...snapshot };
        markSaved();
        const result = await sectionRequest<Answer>(url, { form: payload, ...extra }, { reload: [] });
        saving = false;
        const body = result.body;
        if (!result.ok) {
            if (!result.body) {
                // No answer: the server did not save the form.
                markSaved(saved);
            }
            if (Object.keys(result.errors).length) {
                errors = Object.fromEntries(Object.entries(result.errors).map(([field, message]) => [field.replace(/^form\./, ''), message]));
            }
            return null;
        }
        if (body?.form) {
            show(body.form);
        }
        errors = body?.fieldErrors ?? {};
        lostHosts = body?.labelHostsLostOnManagedLabels ?? [];
        if (body?.domainConflicts?.length) {
            conflicts = body.domainConflicts;
            conflictOpen = true;
        }
        if (body?.networkingSaved) {
            networkingOpen = false;
        }
        router.reload({ only: ['sectionProps', 'layout'] });

        return body;
    }

    function submit(forceSaveDomains = false): void {
        void send(sectionProps.urls.save, { forceSaveDomains });
    }

    function instantSave(): void {
        void send(sectionProps.urls.instantSave);
    }

    function setSiteType(value: ListboxValue): void {
        form.isStatic = value !== 'dynamic';
        form.isSpa = value === 'spa';
        instantSave();
    }

    function changeBuildPack(): void {
        void send(sectionProps.urls.buildPack);
    }

    async function reloadCompose(): Promise<void> {
        loadingCompose = true;
        await send(sectionProps.urls.loadCompose);
        loadingCompose = false;
    }

    async function generateNginx(payload: ConfirmationPayload): Promise<true | string> {
        saving = true;
        markSaved();
        const result = await sectionRequest<Answer>(sectionProps.urls.nginx, { form: { ...form }, type: sectionProps.application.isSpa ? 'spa' : 'static', password: payload.password }, { reload: [] });
        saving = false;
        if (result.errors.password) {
            return result.errors.password;
        }
        if (result.ok && result.body?.form) {
            show(result.body.form);
            router.reload({ only: ['sectionProps', 'layout'] });
        }
        return true;
    }

    async function resetLabels(): Promise<true> {
        await send(sectionProps.urls.resetLabels);
        return true;
    }

    function confirmManagedLabels(): void {
        lostHosts = [];
        form.isContainerLabelReadonlyEnabled = true;
        void send(sectionProps.urls.instantSave, { confirmManagedLabels: true });
    }

    const booleanOptions = (labelFalse: string, labelTrue: string) => [
        { value: 'false', label: labelFalse },
        { value: 'true', label: labelTrue },
    ];

    function booleanField(field: 'isHttpBasicAuthEnabled' | 'isBuildServerEnabled' | 'isContainerLabelReadonlyEnabled' | 'isContainerLabelEscapeEnabled') {
        return {
            get value(): string {
                return form[field] ? 'true' : 'false';
            },
            set(value: ListboxValue): void {
                form[field] = value === 'true';
                instantSave();
            },
        };
    }
    const httpBasicAuth = booleanField('isHttpBasicAuthEnabled');
    const buildServer = booleanField('isBuildServerEnabled');
    const labelReadonly = booleanField('isContainerLabelReadonlyEnabled');
    const labelEscape = booleanField('isContainerLabelEscapeEnabled');

    function numberField(field: 'httpBasicAuthBcryptCost' | 'httpBasicAuthArgon2idMemoryCost' | 'httpBasicAuthArgon2idTimeCost') {
        return (value: ListboxValue): void => {
            form[field] = Number(value);
            instantSave();
        };
    }

    const commandHelp = $derived(`If you modify this, you probably need to have a ${form.buildPack === 'railpack' ? 'railpack.json' : 'nixpacks.toml'}`);
    const domainsLabel = $derived(p.publicAccess.domainCount > 0 ? 'Manage application domains' : 'Add an application domain');
    const additionalDomainCount = $derived(Math.max(0, p.publicAccess.domainCount - 1));
    const watchPathsHelp = 'Order-based pattern matching to filter Git webhook deployments. Enter one pattern per line. Commas do not separate patterns. Supports wildcards (*, **, ?) and negation (!). Last matching pattern wins.';
    const dockerImageTagHelp = "Enter a tag (e.g., 'latest', 'v1.2.3') or SHA256 hash (e.g., 'sha256-59e02939b1bf39f16c93138a28727aec520bb916da021180ae502c61626b3cf0')";
    const containerNameHelp = 'The name of the container to execute within. You can leave it blank if your application only has one container.';
    const needsRegistry = $derived(p.server.isSwarm || p.application.hasAdditionalServers || p.application.isBuildServerEnabled || !p.server.canBuildApplications);
    const exposedPorts = $derived((p.form.portsExposes ?? '').split(',').map((port) => port.trim()).filter(Boolean).join(', '));
    const networkAliases = $derived((p.form.customNetworkAliases ?? '').split(',').map((alias) => alias.trim()).filter(Boolean).join(', '));

    function scrollToLabels(): void {
        scrollToSettingsSection('container-labels-section');
    }
</script>

<div>
    <Recommendations recommendations={p.recommendations} {canUpdate}
        urls={{ apply: p.urls.recommendationApply, dismiss: p.urls.recommendationDismiss, restore: p.urls.recommendationRestore }} />
    <form class="application-settings-form flex flex-col" onsubmit={(event) => { event.preventDefault(); submit(); }}>
        <UnsavedBar dirty={dirty && canUpdate} {saving} onsave={() => submit()} />
        <div class="application-settings-grid flex flex-col gap-6">
            {#if p.configFile.readonly}
                <p class="flex items-center gap-1.5 text-[12px] text-neutral-500 dark:text-fg-dim">
                    <Reicon name="file-content" class="size-3.5 shrink-0" />
                    Read-only: these settings come from coolify.json{p.configFile.readonlyBranch ? ` on ${p.configFile.readonlyBranch}` : ''}.
                    {#if p.configFile.configUrl}<AppLink href={p.configFile.configUrl} class="font-medium text-neutral-700 underline-offset-2 hover:underline dark:text-fg">Open Config as code</AppLink>{/if}
                </p>
            {/if}
            {#if p.configFile.unlinkedHint}
                <Callout type="info" title="coolify.json found, not linked">
                    The repository has a coolify.json file, but no link uses it. Export this environment and link it to manage these settings from the file.
                </Callout>
            {/if}
            <SettingsSection id="application-details-section" title="Application details" helper="Name the application and choose the build strategy Coolify should use to deploy it." class="application-details-card"
                actions={isCompose && form.dockerComposeRaw && canUpdate ? reloadComposeAction : undefined}>
                <div class="grid gap-4">
                    <Input id="name" label="Name" required bind:value={form.name} {disabled} error={errors.name} />
                    <Input id="description" label="Description" bind:value={form.description} {disabled} error={errors.description} />
                </div>
            </SettingsSection>

            <SettingsSection id="access-section" title="Access" helper="Manage how this application is reached publicly, who can access it, and how it is reached from the Docker network.">
                <section id="public-access-section" class={[showsAuthentication && 'border-b border-neutral-200 pb-5 dark:border-white/[0.07]']}>
                    <h3 class="mb-3 text-sm font-semibold text-black dark:text-fg">Public access</h3>
                    <div class="group relative flex items-center gap-3 rounded-lg border border-neutral-200 bg-neutral-50/60 px-4 py-3 transition-colors hover:bg-neutral-100 focus-within:ring-2 focus-within:ring-coollabs/40 dark:border-white/[0.07] dark:bg-white/[0.05] dark:hover:bg-white/[0.08] dark:focus-within:ring-brand-light/40">
                        <AppLink class="flex min-w-0 flex-1 items-center gap-3 after:absolute after:inset-0 after:content-[''] focus-visible:outline-none"
                            aria-label={domainsLabel} href={p.urls.domains}>
                            <div class="flex size-9 shrink-0 items-center justify-center rounded-md bg-neutral-200/70 text-neutral-600 dark:bg-white/[0.07] dark:text-fg-dim">
                                <Reicon name="globe" />
                            </div>
                            <div class="min-w-0">
                                <p class="text-sm font-medium text-black dark:text-fg">
                                    {#if p.publicAccess.primaryDomain}
                                        <span class="block truncate">{p.publicAccess.primaryDomain}</span>
                                    {:else}
                                        No public domain configured
                                    {/if}
                                </p>
                                <p class="text-xs text-neutral-500 dark:text-fg-dim">
                                    {#if additionalDomainCount > 0}
                                        +{additionalDomainCount} more {additionalDomainCount === 1 ? 'domain' : 'domains'}
                                    {:else if p.publicAccess.domainCount === 0}
                                        Make this application available from a URL
                                    {:else}
                                        Manage DNS checks and redirect settings
                                    {/if}
                                </p>
                            </div>
                        </AppLink>
                        <AppLink class="button relative z-10 ml-auto shrink-0" aria-label={domainsLabel} href={p.urls.domains}>
                            {p.publicAccess.domainCount > 0 ? 'Manage domains' : 'Add domain'}
                            <Reicon name="arrow-right" />
                        </AppLink>
                    </div>
                </section>

                {#if showsAuthentication}
                    <SettingsSubsection id="security-section" title="Authentication" first
                        class={['py-5', !isCompose && 'border-b border-neutral-200 dark:border-white/[0.07]']}>
                        {#if !isCompose && !p.application.isContainerLabelReadonlyEnabled}
                            <Empty size="sm" title="Access control is managed through labels"
                                description="Authentication and IP allowlists are managed via manual proxy labels. Switch label management back to Coolify to configure them here."
                                iconName="admin">
                                <button type="button" class="button" onclick={scrollToLabels}>Go to Container labels</button>
                            </Empty>
                        {:else}
                            <Listbox id="isHttpBasicAuthEnabled" label="Method" value={httpBasicAuth.value} onchange={httpBasicAuth.set}
                                helper="HTTP Basic Authentication adds the required authentication labels to the proxy. Coolify currently supports a single username and password."
                                options={booleanOptions('None', 'HTTP Basic Authentication')} disabled={!canUpdate} />
                            {#if form.isHttpBasicAuthEnabled}
                                <div class="mt-5 grid w-full gap-4 border-t border-neutral-200 pt-5 sm:grid-cols-2 dark:border-white/[0.07]">
                                    <Input id="httpBasicAuthUsername" label="Username" required bind:value={form.httpBasicAuthUsername} disabled={!canUpdate} error={errors.httpBasicAuthUsername} />
                                    <Input id="httpBasicAuthPassword" type="password" label="Password" required bind:value={form.httpBasicAuthPassword} disabled={!canUpdate} error={errors.httpBasicAuthPassword} />
                                </div>
                                <div class="mt-5 border-t border-neutral-200 pt-5 dark:border-white/[0.07]">
                                    <h3 class="mb-3 text-sm font-semibold text-black dark:text-fg">Password hashing</h3>
                                    <div class={['grid w-full gap-4', form.httpBasicAuthHashAlgorithm === 'argon2id' ? 'sm:grid-cols-3' : 'sm:grid-cols-2']}>
                                        <Listbox id="httpBasicAuthHashAlgorithm" label="Algorithm" bind:value={form.httpBasicAuthHashAlgorithm} onchange={instantSave}
                                            options={[
                                                { value: 'bcrypt', label: 'bcrypt', description: 'Works with every proxy' },
                                                { value: 'argon2id', label: 'Argon2id', disabled: !p.server.supportsArgon2id, description: p.server.argon2idDescription },
                                            ]} disabled={!canUpdate}>
                                            {#snippet helper()}
                                                Algorithm that hashes the password for the proxy labels.<br><br>Traefik supports only bcrypt. Argon2id needs the Caddy proxy, version 2.11 or newer. With Argon2id, labels generated for Traefik use bcrypt.
                                            {/snippet}
                                        </Listbox>
                                        {#if form.httpBasicAuthHashAlgorithm === 'argon2id'}
                                            <div class="min-w-0">
                                                <Listbox id="httpBasicAuthArgon2idMemoryCost" label="Memory" value={form.httpBasicAuthArgon2idMemoryCost} onchange={numberField('httpBasicAuthArgon2idMemoryCost')}
                                                    helper="Memory that the proxy needs to check a password. More memory makes the hash harder to crack, but every login attempt that the proxy has not seen before uses this much memory on the server."
                                                    options={[8, 16, 32, 64, 128, 256].map((mebibytes) => ({ value: mebibytes * 1024, label: `${mebibytes} MiB` }))} disabled={!canUpdate} />
                                            </div>
                                            <div class="min-w-0">
                                                <Listbox id="httpBasicAuthArgon2idTimeCost" label="Iterations" value={form.httpBasicAuthArgon2idTimeCost} onchange={numberField('httpBasicAuthArgon2idTimeCost')}
                                                    helper="Number of passes over the memory. More iterations make the hash harder to crack and a password check slower."
                                                    options={Array.from({ length: 12 }, (_, index) => ({ value: index + 1, label: String(index + 1) }))} disabled={!canUpdate} />
                                            </div>
                                        {:else}
                                            <div class="min-w-0">
                                                <Listbox id="httpBasicAuthBcryptCost" label="Cost factor" value={form.httpBasicAuthBcryptCost} onchange={numberField('httpBasicAuthBcryptCost')}
                                                    helper="Each step doubles the work to check or crack the password. Traefik checks the password on every request, so a higher cost makes every request slower."
                                                    options={Array.from({ length: 11 }, (_, index) => ({ value: index + 4, label: String(index + 4) }))} disabled={!canUpdate} />
                                            </div>
                                        {/if}
                                    </div>
                                </div>
                            {/if}
                            <div class="mt-5 border-t border-neutral-200 pt-5 dark:border-white/[0.07]">
                                <Input id="ipAllowlist" label="IP allowlist" placeholder="203.0.113.5, 10.0.0.0/8, 2001:db8::/32"
                                    bind:value={form.ipAllowlist} disabled={!canUpdate} error={errors.ipAllowlist}>
                                    {#snippet helper()}
                                        Only these IP addresses or CIDR ranges (IPv4 or IPv6, separated by commas or spaces) can reach the application. Other clients get HTTP 403. Leave empty to allow everyone. Redeploy to apply.<br><br>The proxy checks the IP that connects to it. If a CDN or another proxy (for example Cloudflare) is in front of Coolify, restrict access there instead.
                                    {/snippet}
                                </Input>
                            </div>
                        {/if}
                    </SettingsSubsection>
                {/if}

                {#if !isCompose}
                    <section id="internal-access-section" class="pt-5">
                        <h3 class="mb-4 text-sm font-semibold text-black dark:text-fg">Internal access</h3>
                        <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
                            {#if internalHostname}
                                <CopyInput label="Internal hostname" text={internalHostname} />
                            {:else}
                                <div class="w-full">
                                    <label for="internal-hostname" class="mb-1 flex items-center gap-1 text-sm font-medium text-black dark:text-white">Internal hostname</label>
                                    <input id="internal-hostname" type="text"
                                        value={internalHostnameLoaded ? 'No deployed container found' : 'Loading…'}
                                        class="input input-with-copy-button bg-white dark:bg-coolgray-100 dark:read-only:bg-coolgray-100 dark:read-only:text-white"
                                        readonly aria-live="polite">
                                </div>
                            {/if}
                            <CopyInput label="Docker network" text={p.application.network} />
                            <CopyInput label="Exposed ports" text={exposedPorts || 'None'} />
                            <CopyInput label="Network aliases" text={networkAliases || 'None'} />
                        </div>
                        <div class="mt-4 flex flex-col gap-3 border-t border-neutral-200 pt-4 sm:flex-row sm:items-center sm:justify-between dark:border-white/[0.07]">
                            <p class="text-sm text-neutral-500 dark:text-fg-dim">
                                Internal hostnames are only reachable by resources connected to this Docker network.
                            </p>
                            <button type="button" class="button shrink-0" onclick={() => (networkingOpen = true)}>
                                Edit networking
                            </button>
                        </div>
                    </section>
                {/if}
            </SettingsSection>

            <SettingsSection id="build-pipeline-section" title="Build & deploy" helper="How Coolify builds the application, where it pushes the image, and the commands it runs around each deployment.">
                {#if !p.application.hasDockerfile && p.application.buildPack !== 'dockerimage' && !p.application.isArchiveSource}
                    <div class="application-build-pack-options mb-5 border-b border-neutral-200 pb-5 dark:border-white/[0.07]">
                        <div class="grid gap-4 sm:grid-cols-2">
                            <Listbox id="buildPack" label="Build strategy" bind:value={form.buildPack} onchange={changeBuildPack} options={[
                                { value: 'railpack', label: 'Railpack' },
                                { value: 'nixpacks', label: 'Nixpacks (deprecated)' },
                                { value: 'static', label: 'Static' },
                                { value: 'dockerfile', label: 'Dockerfile' },
                                { value: 'dockercompose', label: 'Compose' },
                            ]} {disabled} />
                            {#if showStatic}
                                <Listbox id="staticImage" label="Web server" required bind:value={form.staticImage} options={[
                                    { value: 'nginx:alpine', label: 'nginx:alpine' },
                                    { value: 'apache:alpine', label: 'apache:alpine', disabled: true },
                                ]} disabled={!canUpdate} />
                            {/if}
                        </div>
                    </div>
                {/if}
                {#if p.application.couldSetBuildCommands || (form.isStatic && form.buildPack !== 'static')}
                    <div class="mb-5 w-full border-b border-neutral-200 pb-5 dark:border-white/[0.07]">
                        <div class="grid gap-4 sm:grid-cols-2">
                            <Listbox id="siteType" label="Site type" bind:value={form.siteType} onchange={setSiteType} options={[
                                { value: 'dynamic', label: 'Dynamic' },
                                { value: 'static', label: 'Static' },
                                { value: 'spa', label: 'SPA (single-page application)' },
                            ]}
                                helper="Static: the final build assets are served as a static site. SPA: a static site with single-page-app routing."
                                disabled={!canUpdate} />
                        </div>
                    </div>
                {/if}
                <div class="flex flex-col gap-5">
                    {#if p.application.buildPack === 'dockerimage'}
                        <p class="text-sm text-neutral-500 dark:text-fg-dim">Nothing to build. This application deploys a prebuilt Docker image.</p>
                    {:else if p.application.isArchiveSource}
                        <div id="site-archive-section" class="flex flex-col gap-4">
                            <div>
                                <h3 class="text-sm font-semibold text-black dark:text-fg">Site archive</h3>
                                <p class="mt-0.5 text-xs text-neutral-500 dark:text-fg-dim">
                                    {#if p.application.archiveVersion}
                                        Current version <span class="font-mono text-black dark:text-fg">{p.application.archiveVersion}</span>.
                                    {:else}
                                        No version yet. Upload an archive.
                                    {/if}
                                    Coolify serves the files of the archive with nginx. A redeploy runs the current version again without a build.
                                </p>
                            </div>
                            {#if p.archiveUpload}
                                <SiteArchiveUpload upload={p.archiveUpload} />
                            {/if}
                            <div class="flex w-full flex-col gap-1 sm:w-96">
                                <Checkbox id="isSpa" label="Single-page application"
                                    helper="Serve index.html for paths that do not match a file, for client-side routing."
                                    bind:checked={form.isSpa} onchange={instantSave} inputDisabled={!canUpdate} />
                                <p class="text-xs text-neutral-500 dark:text-fg-dim">Applies at the next upload.</p>
                            </div>
                        </div>
                    {:else}
                        <div class="flex flex-col gap-5">
                            {#if isCompose}
                                <div class="flex flex-col gap-2">
                                    <RepositoryPaths class="lg:grid-cols-2" bind:base={form.baseDirectory} bind:file={form.dockerComposeLocation} hasFile
                                        fileLabel="Docker compose location" compose defaultFile="/docker-compose.yaml" {disabled} />
                                    <div class="w-full sm:w-96">
                                        <Checkbox id="isPreserveRepositoryEnabled" label="Preserve repository during deployment"
                                            helper="Git repository (based on the base directory settings) will be copied to the deployment directory."
                                            bind:checked={form.isPreserveRepositoryEnabled} onchange={instantSave} inputDisabled={disabled} />
                                    </div>
                                    <div class="grid gap-4 pt-4">
                                        <div class="grid gap-4 lg:grid-cols-2">
                                            <Input {disabled} placeholder="docker compose build" id="dockerComposeCustomBuildCommand"
                                                helper={composeBuildCommandHelp} label="Custom build command"
                                                bind:value={form.dockerComposeCustomBuildCommand} error={errors.dockerComposeCustomBuildCommand} />
                                            <Input {disabled} placeholder="docker compose up -d" id="dockerComposeCustomStartCommand"
                                                helper={composeStartCommandHelp} label="Custom start command"
                                                bind:value={form.dockerComposeCustomStartCommand} error={errors.dockerComposeCustomStartCommand} />
                                        </div>
                                        {#if snapshot.dockerComposeCustomBuildCommand}
                                            <div>
                                                <Input readonly value={p.composeBuildCommandPreview} label="Final build command (preview)"
                                                    helper="This shows the actual command that will be executed with auto-injected flags." />
                                            </div>
                                        {/if}
                                        {#if snapshot.dockerComposeCustomStartCommand}
                                            <div>
                                                <Input readonly value={p.composeStartCommandPreview} label="Final start command (preview)"
                                                    helper="This shows the actual command that will be executed with auto-injected flags." />
                                            </div>
                                        {/if}
                                    </div>
                                    {#if p.application.supportsWatchPaths}
                                        <div class="pt-4">
                                            <Textarea helper={watchPathsHelp} placeholder="services/api/**" id="watchPaths" label="Watch paths"
                                                bind:value={form.watchPaths} {disabled} error={errors.watchPaths} />
                                        </div>
                                    {/if}
                                </div>
                            {:else}
                                <RepositoryPaths class="lg:grid-cols-2" bind:base={form.baseDirectory} bind:file={form.dockerfileLocation}
                                    hasFile={form.buildPack === 'dockerfile' && !p.application.hasDockerfile}
                                    fileLabel="Dockerfile location" defaultFile="/Dockerfile" disabled={!canUpdate}>
                                    {#if p.application.couldSetBuildCommands}
                                        <Input placeholder={p.application.isStatic ? '/dist' : '/'} id="publishDirectory" label="Publish directory"
                                            required={p.application.isStatic} bind:value={form.publishDirectory} disabled={!canUpdate} error={errors.publishDirectory} />
                                    {/if}
                                </RepositoryPaths>
                                {#if p.application.supportsWatchPaths}
                                    <div class="pb-4">
                                        <Textarea helper={watchPathsHelp} placeholder="src/pages/**" id="watchPaths" label="Watch paths"
                                            bind:value={form.watchPaths} disabled={!canUpdate} error={errors.watchPaths} />
                                    </div>
                                {/if}
                                {#if p.application.couldSetBuildCommands && (form.buildPack === 'nixpacks' || form.buildPack === 'railpack')}
                                    <div class="grid gap-4 lg:grid-cols-3">
                                        <Input helper={commandHelp} id="installCommand" label="Install command" bind:value={form.installCommand} disabled={!canUpdate} error={errors.installCommand} />
                                        <Input helper={commandHelp} id="buildCommand" label="Build command" bind:value={form.buildCommand} disabled={!canUpdate} error={errors.buildCommand} />
                                        <Input helper={commandHelp} id="startCommand" label="Start command" bind:value={form.startCommand} disabled={!canUpdate} error={errors.startCommand} />
                                    </div>
                                {/if}
                                <div class="grid gap-4 pt-2 sm:grid-cols-2">
                                    {#if form.buildPack === 'dockerfile'}
                                        <Input id="dockerfileTargetBuild" label="Docker build stage target" helper="Useful if you have multi-staged dockerfile."
                                            bind:value={form.dockerfileTargetBuild} disabled={!canUpdate} error={errors.dockerfileTargetBuild} />
                                    {/if}
                                    {#if ['dockerfile', 'nixpacks', 'railpack'].includes(form.buildPack)}
                                        <Input id="customDockerBuildOptions" label="Custom Docker build options"
                                            placeholder="--cache-from type=registry,ref=registry.example.com/app:cache --cache-to type=inline"
                                            bind:value={form.customDockerBuildOptions} disabled={!canUpdate} error={errors.customDockerBuildOptions}>
                                            {#snippet helper()}
                                                Options that Coolify adds to the <code>docker build</code> command of the application.<br><br>Supported options: {p.dockerBuildOptions.options}.<br><br>Placeholders: {p.dockerBuildOptions.placeholders}. They get the values of the Coolify variables with the same name.
                                            {/snippet}
                                        </Input>
                                    {/if}
                                    <Listbox id="isBuildServerEnabled" label="Builder selection" value={buildServer.value} onchange={buildServer.set}
                                        options={[
                                            { value: 'false', label: 'Deployment server' },
                                            p.hasBuildServers
                                                ? { value: 'true', label: 'Available build server (auto-select)' }
                                                : { value: 'true', label: 'No build servers connected', disabled: true },
                                        ]}
                                        disabled={!canUpdate}>
                                        {#snippet helper()}
                                            Build your application on a dedicated build server. Only servers with the role <strong>Builds only</strong> are used. Servers with the role <strong>Deployments and builds</strong> are not used. If several build servers are connected, Coolify picks an available one automatically. {p.buildServerFallbackPolicy} More info in the <a href="https://coolify.io/docs/knowledge-base/server/build-server" class="underline" target="_blank">documentation</a>.
                                        {/snippet}
                                    </Listbox>
                                </div>
                            {/if}
                        </div>
                    {/if}
                </div>
                {#if showStatic}
                    <div class="mt-5 border-t border-neutral-200 pt-5 dark:border-white/[0.07]">
                        <div class="mb-1.5 flex items-center justify-between gap-3">
                            <label class="flex w-fit items-center gap-1.5" style="margin-bottom: 0" for="customNginxConfiguration">
                                Custom Nginx configuration
                                <Helper helper="You can add custom Nginx configuration here." />
                            </label>
                            {#if canUpdate}
                                <ModalConfirmation title="Confirm Nginx Configuration Generation?" buttonTitle="Generate default"
                                    actions={[
                                        'This will overwrite your current custom Nginx configuration.',
                                        `The default configuration will be generated based on your application type (${p.application.isSpa ? 'SPA' : 'static'}).`,
                                    ]} onsubmit={generateNginx} />
                            {/if}
                        </div>
                        <Textarea id="customNginxConfiguration" placeholder="Empty means default configuration will be used." rows={10}
                            monacoEditorLanguage="nginx" useMonacoEditor bind:value={form.customNginxConfiguration} disabled={!canUpdate} />
                        {#if p.application.isArchiveSource}
                            <p class="mt-1.5 text-xs text-neutral-500 dark:text-fg-dim">Applies at the next upload.</p>
                        {/if}
                    </div>
                {/if}
                {#if isCompose}
                    <div class="mt-5">
                        {#if canUpdate}
                            <div class="mb-2 flex items-center justify-between gap-4">
                                <h3>Docker Compose</h3>
                                {#if !p.application.isRawComposeDeploymentEnabled}
                                    <Button onclick={(event: MouseEvent) => { event.preventDefault(); showRaw = !showRaw; }}>{showRaw ? 'Show deployable compose' : 'Show raw compose'}</Button>
                                {/if}
                            </div>
                            {#if p.application.isRawComposeDeploymentEnabled}
                                <Textarea rows={10} readonly id="dockerComposeRaw" label={`Docker compose content (applicationId: ${p.application.id})`}
                                    helper="You need to modify the docker compose file in the git repository." monacoEditorLanguage="yaml" useMonacoEditor value={form.dockerComposeRaw} />
                            {:else}
                                {#if p.application.composeParsingVersion3}
                                    <div style={showRaw ? undefined : 'display: none;'}>
                                        <Textarea rows={10} readonly id="dockerComposeRaw" label="Docker compose content (raw)"
                                            helper="You need to modify the docker compose file in the git repository." monacoEditorLanguage="yaml" useMonacoEditor value={form.dockerComposeRaw} />
                                    </div>
                                {/if}
                                <div style={showRaw === false ? undefined : 'display: none;'}>
                                    <Textarea rows={10} readonly id="dockerCompose" label="Docker compose content"
                                        helper="You need to modify the docker compose file in the git repository." monacoEditorLanguage="yaml" useMonacoEditor value={p.form.dockerCompose ?? null} />
                                </div>
                            {/if}
                        {:else}
                            <h3 class="mb-2">Docker Compose</h3>
                            <Callout type="info" title="Hidden (only admins can view)" class="mb-4">
                                The Docker Compose file can contain secrets.
                            </Callout>
                        {/if}
                        <div class="w-full sm:w-96">
                            <Checkbox id="isContainerLabelEscapeEnabled" label="Escape special characters in labels?"
                                bind:checked={form.isContainerLabelEscapeEnabled} onchange={instantSave} inputDisabled={!canUpdate}>
                                {#snippet helper()}
                                    By default, $ (and other chars) is escaped. So if you write $ in the labels, it will be saved as $$.<br><br>If you want to use env variables inside the labels, turn this off.
                                {/snippet}
                            </Checkbox>
                        </div>
                    </div>
                {/if}
                {#if p.application.hasDockerfile}
                    <div class="mt-6">
                        <Textarea label="Dockerfile" id="dockerfile" monacoEditorLanguage="dockerfile" useMonacoEditor rows={6}
                            bind:value={form.dockerfile} disabled={!canUpdate} />
                    </div>
                {/if}
                {#if !isCompose}
                    <SettingsSubsection id="container-image-section" title={p.application.buildPack === 'dockerimage' ? 'Image' : 'Image registry'}>
                        {#if p.server.isSwarm && p.application.buildPack !== 'dockerimage'}
                            <div>Docker Swarm requires the image to be available in a registry. More info <a
                                    class="underline" href="https://coolify.io/docs/knowledge-base/docker/registry"
                                    target="_blank">here</a>.</div>
                        {/if}
                        <div class="grid gap-4 lg:grid-cols-2">
                            {#if p.application.buildPack === 'dockerimage'}
                                <Input required={p.server.isSwarm} id="dockerRegistryImageName" label="Image" placeholder="nginx"
                                    bind:value={form.dockerRegistryImageName} disabled={!canUpdate} error={errors.dockerRegistryImageName} />
                                <Input id="dockerRegistryImageTag" label="Tag" placeholder="alpine" helper={dockerImageTagHelp}
                                    bind:value={form.dockerRegistryImageTag} disabled={!canUpdate} error={errors.dockerRegistryImageTag} />
                            {:else if needsRegistry}
                                <Input id="dockerRegistryImageName" required label="Image" placeholder="ghcr.io/your-org/your-app"
                                    bind:value={form.dockerRegistryImageName} disabled={!canUpdate} error={errors.dockerRegistryImageName} />
                                <Input id="dockerRegistryImageTag" helper={imageTagHelp} placeholder="latest" label="Tag"
                                    bind:value={form.dockerRegistryImageTag} disabled={!canUpdate} error={errors.dockerRegistryImageTag} />
                            {:else}
                                <Input id="dockerRegistryImageName"
                                    placeholder="ghcr.io/your-org/your-app" label="Image"
                                    bind:value={form.dockerRegistryImageName} disabled={!canUpdate} error={errors.dockerRegistryImageName}>
                                    {#snippet helper()}
                                        Empty means it won't push the image to a docker registry. Pre-tag the image with your registry url if you want to push it to a private registry (default: Dockerhub). <br><br>Example: ghcr.io/myimage
                                    {/snippet}
                                </Input>
                                <Input id="dockerRegistryImageTag" placeholder="latest" helper={imageTagHelp} label="Tag"
                                    bind:value={form.dockerRegistryImageTag} disabled={!canUpdate} error={errors.dockerRegistryImageTag} />
                            {/if}
                        </div>
                    </SettingsSubsection>
                {/if}
                {#if !p.application.isArchiveSource}
                <SettingsSubsection id="deployment-lifecycle-section" title="Deployment commands">
                    <div class="grid gap-4 sm:grid-cols-2">
                        <div class="flex flex-col gap-4">
                            <Input {disabled} placeholder="php artisan migrate" id="preDeploymentCommand" label="Pre-deployment"
                                bind:value={form.preDeploymentCommand} error={errors.preDeploymentCommand}>
                                {#snippet helper()}
                                    An optional script or command to execute in the existing container before the deployment begins.<br>It is always executed with 'sh -c', so you do not need add it manually.
                                {/snippet}
                            </Input>
                            {#if isCompose}
                                <Input {disabled} id="preDeploymentCommandContainer" label="Container name" helper={containerNameHelp}
                                    bind:value={form.preDeploymentCommandContainer} error={errors.preDeploymentCommandContainer} />
                            {/if}
                        </div>
                        <div class="flex flex-col gap-4">
                            <Input {disabled} placeholder="php artisan migrate" id="postDeploymentCommand" label="Post-deployment"
                                bind:value={form.postDeploymentCommand} error={errors.postDeploymentCommand}>
                                {#snippet helper()}
                                    An optional script or command to execute in the newly built container after the deployment completes.<br>It is always executed with 'sh -c', so you do not need add it manually.
                                {/snippet}
                            </Input>
                            {#if isCompose}
                                <Input {disabled} id="postDeploymentCommandContainer" label="Container name" helper={containerNameHelp}
                                    bind:value={form.postDeploymentCommandContainer} error={errors.postDeploymentCommandContainer} />
                            {/if}
                        </div>
                    </div>
                </SettingsSubsection>
                {/if}
            </SettingsSection>

            {#if !isCompose}
                <SettingsSection id="container-section" title="Container" helper="Options and labels applied to the container when it starts.">
                    {#if !p.application.isArchiveSource}
                    <Input
                        placeholder="--cap-add SYS_ADMIN --device=/dev/fuse --security-opt apparmor:unconfined --ulimit nofile=1024:1024 --tmpfs /run:rw,noexec,nosuid,size=65536k --hostname=myapp"
                        id="customDockerRunOptions" label="Custom Docker options" bind:value={form.customDockerRunOptions} disabled={!canUpdate} error={errors.customDockerRunOptions}>
                        {#snippet helper()}
                            You can add custom docker run options that will be used when your container is started.<br>Note: Not all options are supported, as they could mess up Coolify's automation and could cause bad experience for users.<br><br>Check the <a class="underline dark:text-white" href="https://coolify.io/docs/knowledge-base/docker/custom-commands">docs.</a>
                        {/snippet}
                    </Input>
                    {/if}
                    <SettingsSubsection id="container-labels-section" title="Labels">
                        <div class="grid w-full gap-4 sm:grid-cols-2">
                            <Listbox id="isContainerLabelReadonlyEnabled" label="Label management" value={labelReadonly.value} onchange={labelReadonly.set}
                                options={booleanOptions('Managed manually (edit labels yourself)', 'Managed by Coolify (auto-generated)').reverse()} disabled={!canUpdate}>
                                {#snippet helper()}
                                    When Coolify manages the labels, they are regenerated automatically and manual edits can be lost.<br><br>If you edit them yourself, be careful: a wrong label set can break the proxy configuration after a restart (you can always reset to the Coolify defaults).
                                {/snippet}
                            </Listbox>
                            <Listbox id="isContainerLabelEscapeEnabled" label="Special characters" value={labelEscape.value} onchange={labelEscape.set}
                                options={booleanOptions('Keep unescaped (allow env variables)', 'Escape special characters ($ becomes $$)').reverse()} disabled={!canUpdate}>
                                {#snippet helper()}
                                    By default, $ (and other special characters) are escaped: writing $ saves it as $$.<br><br>Keep them unescaped if you want to use environment variables inside the labels.
                                {/snippet}
                            </Listbox>
                        </div>
                        <div class="mt-5 border-t border-neutral-200 pt-5 dark:border-white/[0.07]">
                            <div class="mb-1.5 flex items-center justify-between gap-3">
                                <label class="flex w-fit items-center gap-1.5" style="margin-bottom: 0" for="customLabels">Active labels</label>
                                {#if canUpdate}
                                    <ModalConfirmation title="Confirm Labels Reset to Coolify Defaults?" buttonTitle="Reset to defaults"
                                        actions={[
                                            'All your custom proxy labels will be lost.',
                                            'Proxy labels (traefik, caddy, etc) will be reset to the coolify defaults.',
                                        ]} confirmationText={`${p.application.fqdn ?? ''}/`}
                                        confirmationLabel="Please confirm the execution of the actions by entering the Application URL below"
                                        shortConfirmationLabel="Application URL" confirmWithPassword={false}
                                        step2ButtonText="Permanently Reset Labels" onsubmit={resetLabels} />
                                {/if}
                            </div>
                            {#if p.application.isContainerLabelReadonlyEnabled}
                                <Textarea readonly disabled rows={15} id="customLabels" monacoEditorLanguage="ini" useMonacoEditor bind:value={form.customLabels} />
                            {:else}
                                <Textarea rows={15} id="customLabels" monacoEditorLanguage="ini" useMonacoEditor bind:value={form.customLabels} disabled={!canUpdate} />
                            {/if}
                        </div>
                    </SettingsSubsection>
                </SettingsSection>
            {/if}
        </div>
    </form>

    {#if !isCompose}
        <ModalInput title="Networking" subtitle="Ports the container exposes, host port mappings and internal network aliases." bind:open={networkingOpen} content={emptyTrigger}>
            <form class="flex flex-col" onsubmit={(event) => { event.preventDefault(); submit(); }}>
                {#if p.detectedPortInfo}
                    {#if p.detectedPortInfo.isEmpty}
                        <div class="flex items-start gap-2 p-4 mb-4 text-sm rounded-lg bg-warning-50 dark:bg-warning-900/20 text-warning-800 dark:text-warning-300 border border-warning-200 dark:border-warning-800">
                            <svg class="w-5 h-5 shrink-0 mt-0.5" fill="currentColor" viewBox="0 0 20 20">
                                <path fill-rule="evenodd" d="M8.485 2.495c.673-1.167 2.357-1.167 3.03 0l6.28 10.875c.673 1.167-.17 2.625-1.516 2.625H3.72c-1.347 0-2.189-1.458-1.515-2.625L8.485 2.495zM10 5a.75.75 0 01.75.75v3.5a.75.75 0 01-1.5 0v-3.5A.75.75 0 0110 5zm0 9a1 1 0 100-2 1 1 0 000 2z" clip-rule="evenodd" />
                            </svg>
                            <div>
                                <span class="font-semibold">PORT environment variable detected ({p.detectedPortInfo.port})</span>
                                <p class="mt-1">Your Ports Exposes field is empty. Consider setting it to <strong>{p.detectedPortInfo.port}</strong> to ensure the proxy routes traffic correctly.</p>
                            </div>
                        </div>
                    {:else if !p.detectedPortInfo.matches}
                        <div class="flex items-start gap-2 p-4 mb-4 text-sm rounded-lg bg-warning-50 dark:bg-warning-900/20 text-warning-800 dark:text-warning-300 border border-warning-200 dark:border-warning-800">
                            <svg class="w-5 h-5 shrink-0 mt-0.5" fill="currentColor" viewBox="0 0 20 20">
                                <path fill-rule="evenodd" d="M8.485 2.495c.673-1.167 2.357-1.167 3.03 0l6.28 10.875c.673 1.167-.17 2.625-1.516 2.625H3.72c-1.347 0-2.189-1.458-1.515-2.625L8.485 2.495zM10 5a.75.75 0 01.75.75v3.5a.75.75 0 01-1.5 0v-3.5A.75.75 0 0110 5zm0 9a1 1 0 100-2 1 1 0 000 2z" clip-rule="evenodd" />
                            </svg>
                            <div>
                                <span class="font-semibold">PORT mismatch detected</span>
                                <p class="mt-1">Your PORT environment variable is set to <strong>{p.detectedPortInfo.port}</strong>, but it's not in your Ports Exposes configuration. Ensure they match for proper proxy routing.</p>
                            </div>
                        </div>
                    {:else}
                        <div class="flex items-start gap-2 p-4 mb-4 text-sm rounded-lg bg-blue-50 dark:bg-blue-900/20 text-blue-800 dark:text-blue-300 border border-blue-200 dark:border-blue-800">
                            <svg class="w-5 h-5 shrink-0 mt-0.5" fill="currentColor" viewBox="0 0 20 20">
                                <path fill-rule="evenodd" d="M18 10a8 8 0 11-16 0 8 8 0 0116 0zm-7-4a1 1 0 11-2 0 1 1 0 012 0zM9 9a.75.75 0 000 1.5h.253a.25.25 0 01.244.304l-.459 2.066A1.75 1.75 0 0010.747 15H11a.75.75 0 000-1.5h-.253a.25.25 0 01-.244-.304l.459-2.066A1.75 1.75 0 009.253 9H9z" clip-rule="evenodd" />
                            </svg>
                            <div>
                                <span class="font-semibold">PORT environment variable configured</span>
                                <p class="mt-1">Your PORT environment variable ({p.detectedPortInfo.port}) matches your Ports Exposes configuration.</p>
                            </div>
                        </div>
                    {/if}
                {/if}
                {#if (!snapshot.portsExposes || snapshot.portsExposes === '0') && p.application.fqdn}
                    <Callout type="info" title="No ports exposed" class="mb-4">
                        This application does not expose any ports and will not be reachable through the proxy or your domains.
                        This behavior is normal for background workers, bots, or scheduled tasks.
                        If your application needs to handle HTTP traffic, please specify the port(s) it listens on.
                    </Callout>
                {/if}
                <div class="grid gap-4 lg:grid-cols-[14rem_16rem_minmax(0,1fr)]">
                    <div class="min-w-0">
                        {#if showStatic}
                            <Input id="portsExposes" label="Ports exposes" readonly helper={portsExposesDomainHint}
                                bind:value={form.portsExposes} disabled={!canUpdate} error={errors.portsExposes} />
                        {:else if !p.application.isContainerLabelReadonlyEnabled}
                            <Input placeholder="3000,3001" id="portsExposes" label="Ports exposes" readonly
                                bind:value={form.portsExposes} disabled={!canUpdate} error={errors.portsExposes}>
                                {#snippet helper()}
                                    Readonly labels are disabled. You can set the ports manually in the labels section.<br><br>{@render portsExposesDomainHint()}
                                {/snippet}
                            </Input>
                        {:else}
                            <Input placeholder="3000,3001" id="portsExposes" label="Ports exposes"
                                bind:value={form.portsExposes} disabled={!canUpdate} error={errors.portsExposes}>
                                {#snippet helper()}
                                    A comma separated list of ports your application uses. The first port will be used as default healthcheck port if nothing defined in the Healthcheck menu. Be sure to set this correctly.<br><br>{@render portsExposesDomainHint()}
                                {/snippet}
                            </Input>
                        {/if}
                        <p class="mt-1.5 text-xs text-neutral-500 dark:text-fg-dim">
                            You can also set an internal port per domain on
                            <AppLink class="underline dark:text-white" href={p.urls.domains}>Domains</AppLink>.
                        </p>
                    </div>
                    {#if !p.server.isSwarm}
                        <Input placeholder="3000:3000" id="portsMappings" label="Port mappings"
                            bind:value={form.portsMappings} disabled={!canUpdate} error={errors.portsMappings}>
                            {#snippet helper()}
                                A comma separated list of ports you would like to map to the host system. Useful when you do not want to use domains.<br><br><span class="inline-block font-bold dark:text-brand-light">Format:</span> host:container<br><br><span class="inline-block font-bold dark:text-brand-light">Example:</span> 3000:3000,3002:3002<br><br>Rolling update is not supported if you have a port mapped to the host.
                            {/snippet}
                        </Input>
                        <Input id="customNetworkAliases" label="Network aliases"
                            bind:value={form.customNetworkAliases} disabled={!canUpdate} error={errors.customNetworkAliases}>
                            {#snippet helper()}
                                A comma separated list of custom network aliases you would like to add for container in Docker network.<br><br><span class="inline-block font-bold dark:text-brand-light">Example:</span><br>api.internal,api.local
                            {/snippet}
                        </Input>
                    {/if}
                </div>
                <div class="mt-5 flex justify-end gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.07]">
                    <Button onclick={() => (networkingOpen = false)}>Close</Button>
                    <Button type="submit" isHighlighted authDisabled={!canUpdate}>Save</Button>
                </div>
            </form>
        </ModalInput>
    {/if}

    <DomainConflictModal {conflicts} bind:open={conflictOpen} onconfirm={() => submit(true)} />
    <ManagedLabelsDialog hosts={lostHosts} onconfirm={confirmManagedLabels} oncancel={() => (lostHosts = [])} />
</div>

{#snippet portsExposesDomainHint()}
    You can also set a different internal port for each domain on the <a class="underline dark:text-white" href={p.urls.domains}>Domains</a> page.
{/snippet}

{#snippet composeCommandHelp(example: string)}
    The compose file path (<span class="dark:text-brand-light">-f</span> flag) and environment variables (<span class="dark:text-brand-light">--env-file</span> flag) are automatically injected based on your Base Directory and Docker Compose Location settings. You can override by providing your own <span class="dark:text-brand-light">-f</span> or <span class="dark:text-brand-light">--env-file</span> flags.<br><br>If you use this, you need to specify paths relatively and should use the same compose file in the custom command, otherwise the automatically configured labels / etc won't work.<br><br>Example usage: <span class="dark:text-brand-light">{example}</span>
{/snippet}

{#snippet composeBuildCommandHelp()}{@render composeCommandHelp('docker compose build')}{/snippet}

{#snippet composeStartCommandHelp()}{@render composeCommandHelp('docker compose up -d')}{/snippet}

{#snippet imageTagHelp()}
    If set, Coolify also tags the built image with this tag. The commit SHA tag stays, and the container runs it. <br><br>Example: If you set it to 'latest', Coolify pushes the image with the commit SHA tag and the latest tag. <br><br>Two applications cannot push the same Docker image name, also with different tags. Use a different image name for each application, for example ghcr.io/your-org/your-app-staging.
{/snippet}

{#snippet reloadComposeAction()}
    <Button onclick={reloadCompose} loading={loadingCompose}>Reload compose</Button>
{/snippet}

{#snippet emptyTrigger()}{/snippet}
