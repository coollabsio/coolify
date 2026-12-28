<script lang="ts" module>
    /** The fields of App\Actions\Source\SaveGithubApp that the General tab edits (the Livewire properties). */
    export type GithubAppForm = {
        name: string;
        organization: string | null;
        apiUrl: string;
        htmlUrl: string;
        customUser: string;
        customPort: number | string | null;
        appId: number | string | null;
        installationId: number | string | null;
        clientId: string | null;
        clientSecret: string | null;
        webhookSecret: string | null;
        isSystemWide: boolean;
        privateKeyId: number | null;
    };
</script>

<script lang="ts">
    // livewire/source/github/change.blade.php (Livewire\Source\Github\Change) with permissions.blade.php and
    // resources.blade.php: a registered App has the tabs General, Permissions, Resources, and Danger Zone (one route
    // each, in the main sidebar); an App without an App ID shows the registration (GitHub manifest flow or manual).
    import { router } from '@inertiajs/svelte';
    import { teleport } from '@/components/server/api';
    import { sendSourceAction } from '@/components/source/api';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import DangerZone from '@/components/ui/DangerZone.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ExternalLink from '@/components/ui/ExternalLink.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { submitConfirmation } from '@/lib/confirmation';
    import { visit } from '@/lib/shell.svelte';
    import { toast } from '@/lib/toast';
    import { onPropReload } from '@/lib/propReload';

    type MenuItem = { label: string; key: string; icon: string; href: string };
    type Application = { project: string; environment: string; name: string; type: string; href: string | null };
    type Registration = {
        showEndpointChoice: boolean;
        endpointOptions: ListboxOption[];
        webhookEndpoint: string;
        hasPublicWebhookEndpoint: boolean;
        previewDeploymentPermissions: boolean;
        deploymentStatusPermissions: boolean;
        githubRunners: boolean;
        hasOrganization: boolean;
        manifest: { name: string; organization: string | null; htmlUrl: string; state: string; isDev: boolean; devWebhook: string | null } | null;
    };

    let { activeTab, isRegistered, githubApp, can, isCloud, urls, menu = [], searchItems = [], form: savedForm, installationAccount = null, privateKeys = [], permissions, applications = [], registration }: {
        activeTab: 'general' | 'permissions' | 'resources' | 'danger';
        isRegistered: boolean;
        githubApp: { uuid: string; name: string; displayName: string; derivedApiUrl: string | null; organization: string | null; isInstalled: boolean; isConnected: boolean };
        can: { update: boolean; delete: boolean; create: boolean; makeSystemWide: boolean };
        isCloud: boolean;
        urls: { save: string; checkPermissions: string; testConnection: string; syncName: string; manual: string; delete: string; settings: string; installation: string | null; rename: string | null; permissions: string };
        menu?: MenuItem[];
        searchItems?: unknown[];
        form?: GithubAppForm;
        installationAccount?: string | null;
        privateKeys?: ListboxOption[];
        permissions?: {
            contents: string | null; metadata: string | null; pullRequests: string | null; deployments: string | null;
            organizationSelfHostedRunners: string | null; actions: string | null; webhookEvents: string;
            missingDeploymentRequirements: string[]; missingRunnerRequirements: string[];
        };
        applications?: Application[];
        registration?: Registration;
    } = $props();

    const emptyForm: GithubAppForm = { name: '', organization: null, apiUrl: '', htmlUrl: '', customUser: '', customPort: null, appId: null, installationId: null, clientId: null, clientSecret: null, webhookSecret: null, isSystemWide: false, privateKeyId: null };
    // svelte-ignore state_referenced_locally
    let form = $state<GithubAppForm>({ ...(savedForm ?? emptyForm) });
    // The form as the server last saw it (the Livewire snapshot that wire:dirty compares with).
    // svelte-ignore state_referenced_locally
    let snapshot = $state<GithubAppForm>({ ...(savedForm ?? emptyForm) });
    let errors = $state<Partial<Record<keyof GithubAppForm, string>>>({});
    let saving = $state(false);
    let busy = $state<string | null>(null);

    onPropReload('form', () => {
        const next = savedForm ?? emptyForm;
        form = { ...next };
        snapshot = { ...next };
    });

    // The heading name ($name of the component): the kebab-case name, replaced by Sync name.
    const displayName = $derived(snapshot.name);
    const isDirty = (field: keyof GithubAppForm): boolean => String(form[field] ?? '') !== String(snapshot[field] ?? '');
    const formDirty = $derived((Object.keys(form) as (keyof GithubAppForm)[]).some(isDirty));

    async function save(): Promise<void> {
        const sent = { ...form };
        // updatingHtmlUrl() / updatedHtmlUrl(): the API URL follows a changed HTML URL while it is empty or derived
        // from the saved HTML URL. An empty API URL makes the server derive it (SaveGithubApp::normalize()).
        if (sent.htmlUrl !== snapshot.htmlUrl && (!sent.apiUrl || sent.apiUrl === githubApp.derivedApiUrl)) {
            sent.apiUrl = '';
        }
        // Like the Livewire snapshot, the sent values count as saved, also after a refused save.
        snapshot = { ...form };
        saving = true;
        const answer = await sendSourceAction(urls.save, sent);
        saving = false;
        if (!answer) {
            return;
        }
        errors = (answer.body.errors ?? {}) as typeof errors;
        if (answer.ok) {
            router.reload({ preserveScroll: true } as Parameters<typeof router.reload>[0]);
        }
    }

    async function run(key: string, url: string, data: Record<string, unknown> = {}): Promise<Record<string, unknown> | null> {
        busy = key;
        const answer = await sendSourceAction(url, data);
        busy = null;
        return answer?.ok ? answer.body : null;
    }

    async function checkPermissions(): Promise<void> {
        const body = await run('checkPermissions', urls.checkPermissions);
        if (body && (body.toast as { type?: string } | undefined)?.type === 'success') {
            router.reload({ preserveScroll: true } as Parameters<typeof router.reload>[0]);
        }
    }

    async function syncName(): Promise<void> {
        const body = await run('syncName', urls.syncName, { appId: form.appId, privateKeyId: form.privateKeyId });
        if (typeof body?.name === 'string') {
            // Livewire sets $name (the field and the heading) without saving it.
            form.name = body.name;
            snapshot.name = body.name;
        }
    }

    async function continueManually(): Promise<void> {
        const body = await run('manual', urls.manual);
        if (typeof body?.redirect === 'string') {
            router.visit(body.redirect);
        }
    }

    // Registration: the webhook endpoint and the permissions of the GitHub App manifest.
    // svelte-ignore state_referenced_locally
    let webhookEndpoint = $state(registration?.webhookEndpoint ?? '');
    let useCustomWebhookEndpoint = $state('false');
    let customWebhookEndpoint = $state('');
    // svelte-ignore state_referenced_locally
    let previewDeploymentPermissions = $state(String(registration?.previewDeploymentPermissions ?? true));
    // svelte-ignore state_referenced_locally
    let deploymentStatusPermissions = $state(String(registration?.deploymentStatusPermissions ?? true));
    // svelte-ignore state_referenced_locally
    let githubRunners = $state(String(registration?.githubRunners ?? false));

    /** createGithubApp() of the Blade view: posts the manifest to GitHub, which continues the registration. */
    function createGithubApp(): void {
        const manifest = registration?.manifest;
        if (!manifest) {
            return;
        }
        const useCustom = useCustomWebhookEndpoint === 'true';
        const selectedEndpoint = webhookEndpoint ? webhookEndpoint.trim() : '';
        const customEndpoint = customWebhookEndpoint ? customWebhookEndpoint.trim() : '';
        if (useCustom && !customEndpoint) {
            toast('error', 'Error', 'Please enter a custom webhook endpoint.');
            return;
        }
        if (!useCustom && !selectedEndpoint) {
            toast('error', 'Error', 'Please enter a webhook endpoint.');
            return;
        }
        let baseUrl = (useCustom ? customEndpoint : selectedEndpoint).replace(/\/+$/, '');
        if (manifest.isDev && manifest.devWebhook) {
            baseUrl = manifest.devWebhook;
        }
        const webhookBaseUrl = `${baseUrl}/webhooks`;
        const organization = manifest.organization;
        const organizationPath = organization ? encodeURIComponent(organization.replace(/^\/+|\/+$/g, '')) : '';
        const path = organizationPath ? `organizations/${organizationPath}/settings/apps/new` : 'settings/apps/new';
        const defaultPermissions: Record<string, string> = { contents: 'read', metadata: 'read', emails: 'read', administration: 'read' };
        const defaultEvents = ['push'];
        if (previewDeploymentPermissions === 'true') {
            defaultPermissions.pull_requests = 'write';
            defaultEvents.push('pull_request');
        }
        if (deploymentStatusPermissions === 'true') {
            defaultPermissions.deployments = 'write';
        }
        if (githubRunners === 'true' && organization) {
            defaultPermissions.organization_self_hosted_runners = 'write';
            defaultPermissions.actions = 'write';
            defaultEvents.push('workflow_job');
        }
        const data = {
            name: manifest.name,
            url: baseUrl,
            hook_attributes: { url: `${webhookBaseUrl}/source/github/events`, active: true },
            redirect_url: `${webhookBaseUrl}/source/github/redirect`,
            callback_urls: [`${baseUrl}/login/github/app`],
            public: false,
            request_oauth_on_install: false,
            setup_url: `${webhookBaseUrl}/source/github/install`,
            setup_on_update: true,
            default_permissions: defaultPermissions,
            default_events: defaultEvents,
        };
        const formElement = document.createElement('form');
        formElement.setAttribute('method', 'post');
        formElement.setAttribute('action', `${manifest.htmlUrl}/${path}?state=${manifest.state}`);
        const input = document.createElement('input');
        input.setAttribute('id', 'manifest');
        input.setAttribute('name', 'manifest');
        input.setAttribute('type', 'hidden');
        input.setAttribute('value', JSON.stringify(data));
        formElement.appendChild(input);
        document.body.appendChild(formElement);
        formElement.submit();
    }

    // The Resources tab search (x-model.debounce.150ms).
    let search = $state('');
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    function onSearchInput(event: Event & { currentTarget: HTMLInputElement }): void {
        const value = event.currentTarget.value;
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => (search = value), 150);
    }
    $effect(() => () => clearTimeout(searchTimer));
    const matches = (application: Application): boolean =>
        search === '' || `${application.project} ${application.environment} ${application.name} ${application.type}`.toLowerCase().includes(search.toLowerCase());

    const privateKeyOptions = $derived<ListboxOption[]>([
        ...(snapshot.privateKeyId === null || snapshot.privateKeyId === undefined ? [{ value: 0, label: 'Select a private key' }] : []),
        ...privateKeys,
    ]);
    const deleteConfirmation = {
        title: 'Confirm GitHub App Deletion?',
        actions: ['The selected GitHub App will be permanently deleted.'],
        confirmationLabel: 'Please confirm the execution of the actions by entering the GitHub App Name below',
        shortConfirmationLabel: 'GitHub App Name',
    };
    const installedHelper = $derived(
        `${installationAccount ? `Installed on ${installationAccount}. ` : ''}To use this GitHub App with another account or organization, click Repositories and install it there. Coolify adds a new source for each installation.`,
    );
</script>

{#snippet deleteButton()}
    <ModalConfirmation title={deleteConfirmation.title} isErrorButton buttonTitle="Delete" actions={deleteConfirmation.actions}
        confirmationText={githubApp.name} confirmationLabel={deleteConfirmation.confirmationLabel}
        shortConfirmationLabel={deleteConfirmation.shortConfirmationLabel} confirmWithPassword={false}
        step2ButtonText="Permanently Delete" onsubmit={(payload) => submitConfirmation(urls.delete, payload, { method: 'DELETE' })} />
{/snippet}

{#snippet settingsMenu()}
    <nav aria-label="GitHub App settings" class="grid grid-cols-1 gap-0.5">
        {#each menu as item (item.key)}
            {#if item.key === 'danger'}
                <div class="col-span-full my-2 border-t border-neutral-200 dark:border-white/[0.06]" aria-hidden="true"></div>
            {/if}
            <a href={item.href} use:visit class={['menu-item', activeTab === item.key && 'menu-item-active']}>
                <Reicon name={item.icon} class="menu-item-icon" />
                <span class="menu-item-label">{item.label}</span>
            </a>
        {/each}
    </nav>
{/snippet}

{#snippet updateOnGithub(newTab: boolean)}
    <a href={urls.permissions} class="button" target={newTab ? '_blank' : undefined} rel={newTab ? 'noopener noreferrer' : undefined}>
        Update on GitHub
        <ExternalLink />
    </a>
{/snippet}

<div>
    {#if isRegistered}
        <div class="flex flex-col">
            <header class="order-1 mb-4 flex min-w-0 items-start justify-between gap-4 lg:order-2 lg:mb-8 lg:hidden">
                <div class="min-w-0 flex-1">
                    <div class="flex min-w-0 flex-wrap items-center gap-2">
                        <h1 class="min-w-0 truncate text-[24px]! leading-7! font-semibold! tracking-tight!">{displayName || 'GitHub App'}</h1>
                    </div>
                    <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                        {githubApp.organization ? `GitHub App for ${githubApp.organization}` : 'Private GitHub source'}
                    </p>
                </div>
            </header>
        </div>

        <section class="application-settings-workspace mt-4 w-full max-w-none lg:mt-0">
            <div class="grid min-w-0 gap-8 xl:grid-cols-[210px_minmax(0,1fr)] xl:gap-8">
                <!-- <x-main-nav-menu>: rendered in the page (CSS hides it; it keeps the command palette items) and
                     teleported into the main sidebar. -->
                <aside class="application-settings-navigation in-main-nav min-w-0" data-settings-search-items={JSON.stringify(searchItems)}>
                    {@render settingsMenu()}
                </aside>
                <div use:teleport={'main-nav-context-0'} class="nav-context-menu">
                    {@render settingsMenu()}
                </div>

                <div class="min-w-0">
                    {#if !githubApp.isInstalled && activeTab === 'general'}
                        <div class="application-settings-form">
                            <SettingsSection title="Complete GitHub installation"
                                description="Choose which repositories this GitHub App can access before using it as a source.">
                                <div class="flex flex-col items-start gap-4 sm:flex-row sm:items-center sm:justify-between">
                                    <div class="flex items-start gap-3">
                                        <div class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-warning/10 text-warning">
                                            <Reicon name="alert-triangle" />
                                        </div>
                                        <p class="max-w-xl text-[12px] leading-5 text-neutral-500 dark:text-fg-dim">
                                            Repository access has not been installed yet. Complete this step before attaching the
                                            source to an application.
                                        </p>
                                    </div>
                                    {#if can.update && urls.installation}
                                        <a class="button shrink-0 button-highlighted" href={urls.installation}>
                                            Install repositories
                                            <ExternalLink />
                                        </a>
                                    {/if}
                                </div>
                            </SettingsSection>
                        </div>
                    {:else if activeTab === 'general'}
                        <form class="application-settings-form" onsubmit={(event) => { event.preventDefault(); save(); }}>
                            <UnsavedBar dirty={formDirty} {saving} onsave={save} />
                            <SettingsSection title="General" description="Connection and authentication settings for this private GitHub source.">
                                {#snippet actions()}
                                    {#if githubApp.isConnected}
                                        <Button type="button" authDisabled={!can.update} loading={busy === 'testConnection'}
                                            onclick={() => run('testConnection', urls.testConnection)}>
                                            Test connection
                                        </Button>
                                    {/if}
                                    <Button type="button" authDisabled={!can.update} loading={busy === 'syncName'} onclick={syncName}>
                                        <Reicon name="refresh" class="size-3.5" />
                                        Sync name
                                    </Button>
                                    {#if can.update}
                                        <a href={urls.rename} class="button">
                                            Rename
                                            <ExternalLink />
                                        </a>
                                        <a href={urls.installation} class="button">
                                            Repositories
                                            <ExternalLink />
                                        </a>
                                    {/if}
                                {/snippet}

                                <div class="grid gap-4 lg:grid-cols-2">
                                    <Input id="name" label="App name" bind:value={form.name} disabled={!can.update} dirty={isDirty('name')} error={errors.name} />
                                    <Input id="organization" label="Organization" placeholder="Personal account when empty" bind:value={form.organization}
                                        disabled={!can.update} dirty={isDirty('organization')} error={errors.organization} />

                                    {#if !isCloud}
                                        {#if can.makeSystemWide}
                                            <div class="lg:col-span-2">
                                                <Listbox id="isSystemWide" label="Availability"
                                                    value={String(form.isSystemWide)}
                                                    onchange={(value) => { form.isSystemWide = value === 'true'; }}
                                                    options={[
                                                        { value: 'false', label: 'Only this team' },
                                                        { value: 'true', label: 'Every team on this instance' },
                                                    ]}
                                                    helper="System-wide GitHub Apps can be used by every team on this Coolify instance."
                                                    disabled={!can.update} error={errors.isSystemWide} />
                                            </div>
                                        {/if}
                                        {#if snapshot.isSystemWide}
                                            <div class="lg:col-span-2">
                                                <Callout type="warning" title="Shared with every team">
                                                    Use team-specific GitHub Apps when you need repository isolation between teams.
                                                </Callout>
                                            </div>
                                        {/if}
                                    {/if}

                                    <Input id="htmlUrl" label="HTML URL" bind:value={form.htmlUrl} disabled={!can.update} dirty={isDirty('htmlUrl')} error={errors.htmlUrl} />
                                    <Input id="apiUrl" label="API URL" bind:value={form.apiUrl} disabled={!can.update} dirty={isDirty('apiUrl')} error={errors.apiUrl} />
                                    <Input id="customUser" label="User" required bind:value={form.customUser} disabled={!can.update} dirty={isDirty('customUser')} error={errors.customUser} />
                                    <Input id="customPort" type="number" label="Port" required bind:value={form.customPort} disabled={!can.update} dirty={isDirty('customPort')} error={errors.customPort} />
                                    <Input id="appId" type="number" label="App ID" required bind:value={form.appId} disabled={!can.update} dirty={isDirty('appId')} error={errors.appId} />
                                    <Input id="installationId" type="number" label="Installation ID" required bind:value={form.installationId}
                                        helper={installedHelper} disabled={!can.update} dirty={isDirty('installationId')} error={errors.installationId} />
                                    <Input id="clientId" label="Client ID" type="password" required bind:value={form.clientId} disabled={!can.update} dirty={isDirty('clientId')} error={errors.clientId} />
                                    <Input id="clientSecret" label="Client secret" type="password" required bind:value={form.clientSecret} disabled={!can.update} dirty={isDirty('clientSecret')} error={errors.clientSecret} />
                                    <Input id="webhookSecret" label="Webhook secret" type="password" required bind:value={form.webhookSecret} disabled={!can.update} dirty={isDirty('webhookSecret')} error={errors.webhookSecret} />
                                    <Listbox id="privateKeyId" label="Private key" required options={privateKeyOptions} value={form.privateKeyId}
                                        onchange={(value) => { form.privateKeyId = value === null || value === '' ? null : Number(value); }}
                                        disabled={!can.update} error={errors.privateKeyId} />
                                </div>
                            </SettingsSection>
                        </form>
                    {:else if activeTab === 'danger'}
                        <div class="application-settings-form">
                            <SettingsSection id="github-app-danger-section" title="Danger zone" helper="Destructive actions for this GitHub App source cannot be undone.">
                                <DangerZone title="Delete GitHub App">
                                    <p>
                                        Permanently delete
                                        <strong class="font-semibold text-black dark:text-fg">{displayName || 'this GitHub App'}</strong>
                                        from Coolify. Applications using this source will need another Git provider configured.
                                    </p>
                                    <ul class="space-y-1 text-xs">
                                        <li>• The App registration on GitHub is not removed automatically.</li>
                                        <li>• Linked applications keep their Git settings until you change them.</li>
                                        <li>• This source cannot be restored from Coolify after deletion.</li>
                                    </ul>
                                    {#snippet action()}
                                        {#if can.delete}
                                            {@render deleteButton()}
                                        {:else}
                                            <Button isError disabled authDisabled tooltip="You do not have permission to delete this GitHub App.">Delete</Button>
                                        {/if}
                                    {/snippet}
                                </DangerZone>

                                {#if !can.delete}
                                    <div class="mt-4">
                                        <Callout type="danger" title="Insufficient permissions">
                                            Contact a team administrator if this GitHub App must be deleted.
                                        </Callout>
                                    </div>
                                {/if}
                            </SettingsSection>
                        </div>
                    {:else if activeTab === 'permissions' && permissions}
                        <div class="application-settings-form flex flex-col gap-6">
                            <SettingsSection title="Permissions" description="GitHub permissions currently granted to this App.">
                                {#snippet actions()}
                                    {#if can.update}
                                        <Button type="button" loading={busy === 'checkPermissions'} onclick={checkPermissions}>
                                            <Reicon name="refresh" class="size-3.5" />
                                            Refetch
                                        </Button>
                                    {/if}
                                    {@render updateOnGithub(false)}
                                {/snippet}

                                <div class="grid gap-4 lg:grid-cols-3">
                                    <Input id="contents" helper="Read access is mandatory." label="Contents" readonly placeholder="N/A" value={permissions.contents} />
                                    <Input id="metadata" helper="Read access is mandatory." label="Metadata" readonly placeholder="N/A" value={permissions.metadata} />
                                    <Input id="pullRequests" helper="Write access is needed for preview deployment status updates." label="Pull requests"
                                        readonly placeholder="N/A" value={permissions.pullRequests} />
                                </div>
                            </SettingsSection>

                            <SettingsSection title="GitHub deployments"
                                description="Coolify creates a GitHub deployment for each deployment and updates its status, so branches and pull requests show what is deployed.">
                                <div class="grid gap-4 lg:grid-cols-3">
                                    <Input label="Deployments" readonly placeholder="N/A" value={permissions.deployments}
                                        helper="Repository permission. Write access is needed to create deployments and their statuses." />
                                </div>
                                {#if permissions.missingDeploymentRequirements.length > 0}
                                    <Callout type="info" title="Not ready for GitHub deployments" class="mt-4">
                                        Update the App on GitHub, then click Refetch. Missing:
                                        <ul class="mt-1 list-disc pl-4">
                                            {#each permissions.missingDeploymentRequirements as requirement (requirement)}
                                                <li>{requirement}</li>
                                            {/each}
                                        </ul>
                                        <div class="mt-2">
                                            {@render updateOnGithub(true)}
                                        </div>
                                    </Callout>
                                {/if}
                            </SettingsSection>

                            <SettingsSection title="GitHub Actions runners"
                                description="Your servers can run the organization's workflow jobs in Docker containers. Configure them in the GitHub Runners menu of a server.">
                                <div class="grid gap-4 lg:grid-cols-3">
                                    <Input label="Self-hosted runners" readonly placeholder="N/A" value={permissions.organizationSelfHostedRunners}
                                        helper="Organization permission. Write access is needed to register runners." />
                                    <Input label="Actions" readonly placeholder="N/A" value={permissions.actions}
                                        helper="Repository permission. Read access is needed for the Workflow job webhook event. With write access, Coolify cancels the workflow run of a job whose runner stopped." />
                                    <Input label="Webhook events" readonly placeholder="N/A" value={permissions.webhookEvents}
                                        helper="Refetch to update this list after you change the App on GitHub." />
                                </div>
                                {#if permissions.missingRunnerRequirements.length > 0}
                                    <Callout type="info" title="Not ready for runners" class="mt-4">
                                        Update the App on GitHub, then click Refetch. Missing:
                                        <ul class="mt-1 list-disc pl-4">
                                            {#each permissions.missingRunnerRequirements as requirement (requirement)}
                                                <li>{requirement}</li>
                                            {/each}
                                        </ul>
                                        <div class="mt-2">
                                            {@render updateOnGithub(true)}
                                        </div>
                                    </Callout>
                                {/if}
                            </SettingsSection>
                        </div>
                    {:else if activeTab === 'resources'}
                        <div class="application-settings-form">
                            <SettingsSection title="Resources" description="Applications currently using this GitHub App." flush>
                                {#if applications.length === 0}
                                    <Empty title="No resources use this source"
                                        description="Applications will appear here after this GitHub App is selected as their source."
                                        iconName="sources" size="sm" />
                                {:else}
                                    <div class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
                                        <div class="relative w-full max-w-sm">
                                            <Reicon name="search" class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                                            <input type="search" placeholder="Search resources" oninput={onSearchInput}
                                                class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-3! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
                                        </div>
                                    </div>
                                    <div class="overflow-x-auto">
                                        <div class="grid min-w-[680px] grid-cols-[minmax(10rem,.8fr)_minmax(10rem,.8fr)_minmax(12rem,1fr)_8rem] border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                                            <div>Project</div>
                                            <div>Environment</div>
                                            <div>Resource</div>
                                            <div>Type</div>
                                        </div>
                                        {#each applications as application, index (index)}
                                            <AppLink href={application.href ?? ''} style={matches(application) ? undefined : 'display: none;'}
                                                class="grid min-h-13 min-w-[680px] grid-cols-[minmax(10rem,.8fr)_minmax(10rem,.8fr)_minmax(12rem,1fr)_8rem] items-center border-b border-neutral-200 px-4 py-2.5 text-[12px] transition-colors last:border-b-0 hover:bg-neutral-50 hover:no-underline dark:border-white/[0.07] dark:hover:bg-white/[0.025]">
                                                <span class="truncate text-neutral-500 dark:text-fg-dim">{application.project}</span>
                                                <span class="truncate text-neutral-500 dark:text-fg-dim">{application.environment}</span>
                                                <span class="truncate font-medium text-black dark:text-fg">{application.name}</span>
                                                <span class="text-neutral-500 dark:text-fg-dim">{application.type}</span>
                                            </AppLink>
                                        {/each}
                                    </div>
                                {/if}
                            </SettingsSection>
                        </div>
                    {/if}
                </div>
            </div>
        </section>
    {:else if registration}
        <header class="mb-8 flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
            <div class="min-w-0">
                <h1 class="truncate text-[24px]! leading-7! font-semibold! tracking-tight!">{githubApp.displayName || 'GitHub App'}</h1>
                <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                    Finish registering this GitHub App before using it as a source
                </p>
            </div>
            {#if can.delete}
                <div class="shrink-0">
                    {@render deleteButton()}
                </div>
            {/if}
        </header>

        {#if can.create}
            <div class="grid gap-4 lg:grid-cols-2">
                <div class="application-settings-form flex">
                    <SettingsSection title="Automated installation" class="[&>.application-settings-section-body]:flex [&>.application-settings-section-body]:flex-1 [&>.application-settings-section-body]:flex-col"
                        description="Register through GitHub's manifest flow with permissions and webhooks preconfigured.">
                        {#snippet actions()}
                            <StatusBadge label="Recommended" type="success" />
                        {/snippet}

                        <div class="flex min-h-[24rem] flex-1 flex-col gap-4">
                            {#if registration.showEndpointChoice}
                                <Listbox id="use_custom_webhook_endpoint" label="Webhook endpoint" bind:value={useCustomWebhookEndpoint}
                                    options={[
                                        { value: 'false', label: 'Use an instance endpoint' },
                                        { value: 'true', label: 'Use a custom endpoint' },
                                    ]}
                                    helper="Use a custom public URL when Coolify is behind a tunnel or reverse proxy." />
                                <div hidden={useCustomWebhookEndpoint === 'true'}>
                                    <Listbox id="webhook_endpoint" label="Instance endpoint" options={registration.endpointOptions} bind:value={webhookEndpoint} />
                                    {#if !registration.hasPublicWebhookEndpoint}
                                        <Callout type="warning" title="No public endpoint" class="mt-2">
                                            This instance has no domain and no public IP, so GitHub cannot send
                                            webhooks to it. Set the <code>URL</code> or the
                                            <code>Instance public IPv4</code> in
                                            <AppLink href={urls.settings} class="font-medium underline">Settings</AppLink>,
                                            or use a custom endpoint.
                                        </Callout>
                                    {/if}
                                </div>
                                <div hidden={useCustomWebhookEndpoint !== 'true'}>
                                    <Input id="custom_webhook_endpoint" type="url" label="Custom endpoint" placeholder="https://coolify.example.com"
                                        helper="Do not include /webhooks." disabled={!can.create} bind:value={customWebhookEndpoint} />
                                </div>
                            {:else}
                                <p class="text-[12px] leading-5 text-neutral-500 dark:text-fg-dim">
                                    Register the GitHub App before using this source.
                                </p>
                            {/if}

                            <div class="rounded-lg border border-neutral-200 bg-neutral-50 p-3 text-[12px] leading-5 text-neutral-600 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-dim">
                                <p class="font-medium text-black dark:text-fg">Mandatory permissions</p>
                                <p class="mt-1">Contents: read · Metadata: read · Email: read</p>
                            </div>

                            <Listbox id="preview_deployment_permissions" label="Preview deployment access" bind:value={previewDeploymentPermissions}
                                options={[
                                    { value: 'false', label: 'Do not update pull requests' },
                                    { value: 'true', label: 'Read and update pull requests' },
                                ]}
                                helper="Write access lets Coolify post deployment status and links on pull requests." />

                            <Listbox id="deployment_status_permissions" label="GitHub deployments" bind:value={deploymentStatusPermissions}
                                options={[
                                    { value: 'false', label: 'Do not create GitHub deployments' },
                                    { value: 'true', label: 'Create GitHub deployments' },
                                ]}
                                helper="Deployments (write) access lets Coolify show each deployment and its status on GitHub, so pull requests show the preview as deployed." />

                            <Listbox id="github_runners" label="GitHub Actions runners" bind:value={githubRunners} disabled={!registration.hasOrganization}
                                options={[
                                    { value: 'false', label: 'Do not run workflow jobs' },
                                    { value: 'true', label: 'Run workflow jobs on your servers' },
                                ]}
                                helper={registration.hasOrganization
                                    ? 'Adds the organization Self-hosted runners (write) and Actions (read) permissions and the Workflow job webhook event.'
                                    : 'Only GitHub Apps that belong to an organization can run workflow jobs. Delete this source and create a new one with an organization.'} />

                            <button type="button" class="button mt-auto w-full justify-center button-highlighted" onclick={createGithubApp}>
                                Register with GitHub
                            </button>
                        </div>
                    </SettingsSection>
                </div>

                <div class="application-settings-form flex">
                    <SettingsSection title="Manual installation" class="[&>.application-settings-section-body]:flex [&>.application-settings-section-body]:flex-1 [&>.application-settings-section-body]:flex-col"
                        description="Enter GitHub App credentials manually for GitHub Enterprise or custom permission sets.">
                        {#snippet actions()}
                            <StatusBadge label="Advanced" type="neutral" />
                        {/snippet}

                        <div class="flex min-h-[24rem] flex-1 flex-col">
                            <div class="flex size-10 items-center justify-center rounded-xl border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.035] dark:text-fg-dim">
                                <Reicon name="settings" class="size-5" />
                            </div>
                            <p class="mt-4 max-w-md text-[12px] leading-5 text-neutral-500 dark:text-fg-dim">
                                Use this path when the automated GitHub manifest flow is unavailable or you need
                                complete control over the App configuration.
                            </p>
                            <button type="button" class="button mt-auto w-fit" disabled={busy === 'manual'} onclick={continueManually}>
                                Continue manually
                                <Reicon name="arrow-right" class="size-3.5" />
                            </button>
                        </div>
                    </SettingsSection>
                </div>
            </div>
        {:else}
            <Callout type="danger" title="Insufficient permissions">
                You do not have permission to create GitHub Apps. Contact your team administrator.
            </Callout>
        {/if}
    {/if}
</div>
