<script lang="ts" module>
    /** The form of App\Actions\Source\SaveGitlabApp / SaveGiteaApp (the Livewire properties). */
    export type GitOAuthForm = {
        name: string;
        apiUrl: string;
        htmlUrl: string;
        customUser: string;
        customPort: number | string | null;
        clientId: string | null;
        clientSecretInput: string | null;
        /** GitLab: webhookToken and groupName. Gitea: webhookSecret and organization. */
        webhookToken?: string | null;
        groupName?: string | null;
        webhookSecret?: string | null;
        organization?: string | null;
        isSystemWide: boolean;
        privateKeyId: number | null;
    };

    type Endpoint = { webhook_endpoint: string; use_custom_webhook_endpoint: boolean; custom_webhook_endpoint: string };
</script>

<script lang="ts">
    // livewire/source/gitlab/change.blade.php and livewire/source/gitea/change.blade.php (Livewire\Source\Gitlab\Change,
    // Livewire\Source\Gitea\Change): a connected source shows its settings and the applications that use it; a source
    // without an OAuth connection shows the three setup steps (OAuth application, credentials, authorization).
    import { router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import { sendSourceAction } from '@/components/source/api';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ExternalLink from '@/components/ui/ExternalLink.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SettingsSubsection from '@/components/ui/SettingsSubsection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { submitConfirmation } from '@/lib/confirmation';

    type Application = { project: string; environment: string; name: string; repository: string; href: string };

    let { kind, source, form: savedForm, endpoint, endpointOptions, redirectUri: savedRedirectUri, oauthState, can, isCloud, showEndpointChoice, privateKeys, applications, urls }: {
        kind: 'gitlab' | 'gitea';
        source: { uuid: string; name: string; isConnected: boolean; hasClientSecret: boolean };
        form: GitOAuthForm;
        endpoint: Endpoint;
        endpointOptions: ListboxOption[];
        redirectUri: string;
        oauthState: string;
        can: { view: boolean; update: boolean; delete: boolean; makeSystemWide: boolean };
        isCloud: boolean;
        showEndpointChoice: boolean;
        privateKeys: ListboxOption[];
        applications: Application[];
        urls: { save: string; systemWide: string; redirectUri: string; testConnection: string; delete: string };
    } = $props();

    const texts = $derived(kind === 'gitlab'
        ? {
            app: 'GitLab App',
            appFor: 'GitLab App for',
            privateSource: 'Private GitLab source',
            secretField: 'webhookToken' as const,
            ownerField: 'groupName' as const,
            systemWideHelper: 'If checked, this GitLab App will be available for everyone in this Coolify instance.',
            systemWideCallout: 'System-wide GitLab Apps are shared across all teams on this Coolify instance. Prefer team-specific apps when you need repository isolation.',
            webhookHelper: 'Configure this webhook URL in your GitLab project settings (Settings → Webhooks). On self-managed GitLab, an admin can instead add the same URL and token once as a system hook (Admin Area → System hooks) with Push events and Merge request events enabled.',
            secretLabel: 'Webhook secret token',
            secretHelper: "Set this same token in your GitLab webhook's Secret token field. Stored encrypted.",
            credentialsHelper: 'Application credentials from your GitLab OAuth application.',
            clientIdLabel: 'Application ID',
            clientSecretLabel: 'Application secret',
            ownerLabel: 'Group name',
            ownerHelper: 'Comma-separated group names to filter visible repositories.',
            advancedHelper: 'Override endpoints and SSH settings for self-hosted GitLab.',
            htmlUrlLabel: 'GitLab URL',
            confirmationLabel: 'Please confirm by entering the GitLab App Name below',
            step1Description: 'Register a new OAuth application in your GitLab instance with the redirect URI below.',
            applicationsPath: '/-/profile/applications',
            step2Description: 'Paste the Application ID and secret from GitLab, then save.',
            step2ClientIdHelper: 'The Application ID from your GitLab OAuth Application.',
            step2SecretHelper: 'The Secret from your GitLab OAuth Application. Saved encrypted.',
            step2OwnerHelper: 'Optional. Comma-separated group names to filter repositories.',
            redirectHelp: 'GitLab will redirect back to this Coolify URL. It must match the Callback URL on your GitLab OAuth Application exactly.',
            endpointHelper: 'GitLab will use this endpoint unless custom mode is enabled.',
            customHelper: 'GitLab will use this custom public URL. Do not include /webhooks.',
            htmlUrlHelper: 'Only change this for self-hosted GitLab (e.g. https://gitlab.example.com).',
            apiUrlHelper: 'Usually your GitLab URL with /api/v4 appended.',
            step3Title: 'Step 3 · Authorize with GitLab',
            step3Description: 'Authorize Coolify with your GitLab instance. The redirect URI must match the Callback URL configured in GitLab.',
            connect: 'Connect to GitLab',
            authorizePath: '/oauth/authorize',
            scope: 'api read_user read_repository',
        }
        : {
            app: 'Gitea / Forgejo App',
            appFor: 'Gitea / Forgejo App for',
            privateSource: 'Private Gitea / Forgejo source',
            secretField: 'webhookSecret' as const,
            ownerField: 'organization' as const,
            systemWideHelper: 'If checked, this Gitea / Forgejo App will be available for everyone in this Coolify instance.',
            systemWideCallout: 'System-wide Gitea / Forgejo Apps are shared across all teams on this Coolify instance. Prefer team-specific apps when you need repository isolation.',
            webhookHelper: 'Configure this webhook URL in Gitea or Forgejo (user, organization, or repository settings → Webhooks → Add webhook → Gitea or Forgejo).',
            secretLabel: 'Webhook secret',
            secretHelper: 'Set this as the Secret in a Gitea webhook (user, organization, or repository settings → Webhooks → Add webhook → Gitea or Forgejo), content type application/json, trigger on Push and Pull Request events. Stored encrypted.',
            credentialsHelper: 'Client credentials from your Gitea or Forgejo OAuth2 application.',
            clientIdLabel: 'Client ID',
            clientSecretLabel: 'Client secret',
            ownerLabel: 'Organization',
            ownerHelper: 'Comma-separated organization or user names to filter visible repositories.',
            advancedHelper: 'Override endpoints and SSH settings for self-hosted Gitea or Forgejo.',
            htmlUrlLabel: 'Instance URL',
            confirmationLabel: 'Please confirm by entering the Gitea / Forgejo App Name below',
            step1Description: 'In Gitea or Forgejo, open Settings → Applications → Manage OAuth2 Applications and create a new application with the redirect URI below.',
            applicationsPath: '/user/settings/applications',
            step2Description: 'Paste the Client ID and Client secret from Gitea or Forgejo, then save.',
            step2ClientIdHelper: 'The Client ID from your Gitea or Forgejo OAuth2 application.',
            step2SecretHelper: 'The Client secret from your Gitea or Forgejo OAuth2 application. Saved encrypted.',
            step2OwnerHelper: 'Optional. Comma-separated organization or user names to filter repositories.',
            redirectHelp: 'Gitea or Forgejo will redirect back to this Coolify URL. It must match the Redirect URI on your Gitea or Forgejo OAuth2 application exactly.',
            endpointHelper: 'Gitea or Forgejo will use this endpoint unless custom mode is enabled.',
            customHelper: 'Gitea or Forgejo will use this custom public URL. Do not include /webhooks.',
            htmlUrlHelper: 'Only change this for self-hosted Gitea or Forgejo (e.g. https://git.example.com).',
            apiUrlHelper: 'Usually your instance URL with /api/v1 appended.',
            step3Title: 'Step 3 · Authorize with Gitea or Forgejo',
            step3Description: 'Authorize Coolify with your Gitea or Forgejo instance. The redirect URI must match the one configured there.',
            connect: 'Connect to Gitea / Forgejo',
            authorizePath: '/login/oauth/authorize',
            scope: 'read:user read:repository read:organization',
        });

    // svelte-ignore state_referenced_locally
    let form = $state<GitOAuthForm>({ ...savedForm });
    // The form as the server last saw it (the Livewire snapshot that wire:dirty compares with).
    // svelte-ignore state_referenced_locally
    let snapshot = $state<GitOAuthForm>({ ...savedForm });
    // svelte-ignore state_referenced_locally
    let webhookEndpoint = $state(endpoint.webhook_endpoint);
    // svelte-ignore state_referenced_locally
    let useCustomWebhookEndpoint = $state(String(endpoint.use_custom_webhook_endpoint));
    // svelte-ignore state_referenced_locally
    let customWebhookEndpoint = $state(endpoint.custom_webhook_endpoint);
    let saving = $state(false);
    let testing = $state(false);
    let advancedOpen = $state(false);

    $effect.pre(() => {
        const next = savedForm;
        const nextEndpoint = endpoint;
        untrack(() => {
            form = { ...next };
            snapshot = { ...next };
            webhookEndpoint = nextEndpoint.webhook_endpoint;
            useCustomWebhookEndpoint = String(nextEndpoint.use_custom_webhook_endpoint);
            customWebhookEndpoint = nextEndpoint.custom_webhook_endpoint;
        });
    });

    const formFields = $derived(Object.keys(savedForm) as (keyof GitOAuthForm)[]);
    const isDirty = (field: keyof GitOAuthForm): boolean => String(form[field] ?? '') !== String(snapshot[field] ?? '');
    const formDirty = $derived(formFields.some(isDirty));

    // The Alpine redirectUri getter of the setup steps.
    const redirectUri = $derived.by(() => {
        const base = (useCustomWebhookEndpoint === 'true' ? customWebhookEndpoint : webhookEndpoint) || '';
        return base ? `${base.replace(/\/+$/, '')}/webhooks/source/${kind}/redirect` : savedRedirectUri;
    });
    // resolvePublicBaseUrl() at the page load: the webhook URL of a connected source.
    const webhookUrl = $derived(`${savedRedirectUri.replace(/\/webhooks\/source\/(gitlab|gitea)\/redirect$/, '')}/webhooks/source/${kind}/events`);
    // getOAuthUrl() with the saved values (the Livewire properties after the last request).
    const oauthUrl = $derived(`${snapshot.htmlUrl.replace(/\/+$/, '')}${texts.authorizePath}?${new URLSearchParams({
        client_id: snapshot.clientId ?? '',
        redirect_uri: redirectUri,
        response_type: 'code',
        scope: texts.scope,
        state: oauthState,
    }).toString()}`);

    const privateKeyOptions = $derived<ListboxOption[]>([{ value: '', label: 'None' }, ...privateKeys]);

    function payload(): Record<string, unknown> {
        return {
            ...form,
            webhook_endpoint: webhookEndpoint,
            use_custom_webhook_endpoint: useCustomWebhookEndpoint === 'true',
            custom_webhook_endpoint: customWebhookEndpoint,
        };
    }

    async function save(): Promise<void> {
        // Like the Livewire snapshot, the sent values count as saved, also after a refused save.
        snapshot = { ...form };
        saving = true;
        const answer = await sendSourceAction(urls.save, payload());
        saving = false;
        if (answer?.ok && answer.body.toast?.type === 'success') {
            router.reload({ preserveScroll: true } as Parameters<typeof router.reload>[0]);
        }
    }

    /** instantSave() of the System wide checkbox. */
    async function saveSystemWide(checked: boolean): Promise<void> {
        form.isSystemWide = checked;
        const answer = await sendSourceAction(urls.systemWide, payload());
        if (answer?.ok && answer.body.toast?.type === 'success') {
            if (kind === 'gitea') {
                router.reload({ preserveScroll: true } as Parameters<typeof router.reload>[0]);
            } else {
                snapshot.isSystemWide = checked;
            }
        }
    }

    async function testConnection(): Promise<void> {
        testing = true;
        await sendSourceAction(urls.testConnection);
        testing = false;
    }

    // updatedWebhookEndpoint() and friends: a new endpoint saves the redirect URI (entangled .live).
    let endpointTimer: ReturnType<typeof setTimeout> | undefined;
    function persistRedirectUri(delay = 0): void {
        clearTimeout(endpointTimer);
        endpointTimer = setTimeout(() => {
            void sendSourceAction(urls.redirectUri, {
                webhook_endpoint: webhookEndpoint,
                use_custom_webhook_endpoint: useCustomWebhookEndpoint === 'true',
                custom_webhook_endpoint: customWebhookEndpoint,
            });
        }, delay);
    }
    $effect(() => () => clearTimeout(endpointTimer));

    // The Resources search (x-model.debounce.150ms).
    let search = $state('');
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    function onSearchInput(event: Event & { currentTarget: HTMLInputElement }): void {
        const value = event.currentTarget.value;
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => (search = value), 150);
    }
    $effect(() => () => clearTimeout(searchTimer));
    const matches = (application: Application): boolean =>
        search === '' || `${application.project} ${application.environment} ${application.name} ${application.repository}`.toLowerCase().includes(search.toLowerCase());

    const ownerValue = $derived((snapshot[texts.ownerField] ?? '') as string);
    const codeClass = 'rounded bg-neutral-100 px-1.5 py-0.5 text-[11px] dark:bg-white/[0.06]';
</script>

{#snippet deleteButton()}
    <ModalConfirmation title="Confirm {texts.app} Deletion?" isErrorButton buttonTitle="Delete"
        actions={[`The selected ${texts.app} will be permanently deleted.`]}
        confirmationText={source.name} confirmationLabel={texts.confirmationLabel} shortConfirmationLabel="{texts.app} Name"
        confirmWithPassword={false} step2ButtonText="Permanently Delete"
        onsubmit={(confirmation) => submitConfirmation(urls.delete, confirmation, { method: 'DELETE' })} />
{/snippet}

<div>
    {#if source.isConnected}
        <header class="mb-5 flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
            <div class="min-w-0">
                <div class="flex flex-wrap items-center gap-2">
                    <h1 class="truncate text-[24px]! leading-7! font-semibold! tracking-tight!">
                        {snapshot.name || texts.app}
                    </h1>
                    <StatusBadge label="Connected" type="success" />
                </div>
                <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                    {ownerValue ? `${texts.appFor} ${ownerValue}` : texts.privateSource}
                </p>
            </div>
            <div class="flex shrink-0 flex-wrap items-center gap-2 sm:ml-auto">
                {#if can.update}
                    {#if kind === 'gitea'}
                        <!-- The test uses the saved settings. -->
                        <fieldset class="contents" disabled={formDirty} title="Tests the saved settings">
                            <Button type="button" loading={testing} onclick={testConnection}>Test connection</Button>
                        </fieldset>
                    {:else}
                        <Button type="button" loading={testing} onclick={testConnection}>Test connection</Button>
                    {/if}
                {/if}
                {#if can.delete}
                    {@render deleteButton()}
                {/if}
            </div>
        </header>

        <form class="application-settings-form flex flex-col gap-6" onsubmit={(event) => { event.preventDefault(); save(); }}>
            <UnsavedBar dirty={formDirty} {saving} onsave={save} />

            <SettingsSection title="General" description="Name, visibility, and webhook of this source.">
                <div class="grid gap-4 lg:grid-cols-2">
                    <Input id="name" label="Name" bind:value={form.name} disabled={!can.update} dirty={isDirty('name')} />

                    {#if !isCloud}
                        {#if kind === 'gitea' || can.makeSystemWide}
                            <div class="lg:col-span-2 max-w-xs">
                                <Checkbox id="isSystemWide" label="System wide" helper={texts.systemWideHelper} checked={form.isSystemWide}
                                    disabled={!can.update} onchange={saveSystemWide} />
                            </div>
                        {/if}
                        {#if form.isSystemWide}
                            <div class="lg:col-span-2">
                                <Callout type="warning" title="Shared with every team">
                                    {texts.systemWideCallout}
                                </Callout>
                            </div>
                        {/if}
                    {/if}
                </div>
                <SettingsSubsection title="Webhook" helper={texts.webhookHelper}>
                    <div class="grid gap-4 lg:grid-cols-2">
                        <div class="lg:col-span-2">
                            <Input readonly label="Webhook URL" value={webhookUrl} />
                        </div>
                        <Input id={texts.secretField} label={texts.secretLabel} type="password" helper={texts.secretHelper}
                            bind:value={form[texts.secretField]} disabled={!can.update} dirty={isDirty(texts.secretField)} />
                    </div>
                </SettingsSubsection>
            </SettingsSection>

            <SettingsSection id="connection-section" title="Connection" helper="OAuth credentials and the endpoints Coolify uses to reach this source.">
                <SettingsSubsection first title="OAuth credentials" helper={texts.credentialsHelper}>
                    <div class="grid gap-4 lg:grid-cols-2">
                        <Input id="clientId" label={texts.clientIdLabel} bind:value={form.clientId} disabled={!can.update} dirty={isDirty('clientId')} />
                        <Input id="clientSecretInput" label={texts.clientSecretLabel} type="password" helper="Stored encrypted. Leave empty to keep the existing secret."
                            bind:value={form.clientSecretInput} disabled={!can.update} dirty={isDirty('clientSecretInput')} />
                        <Input id={texts.ownerField} label={texts.ownerLabel} helper={texts.ownerHelper}
                            bind:value={form[texts.ownerField]} disabled={!can.update} dirty={isDirty(texts.ownerField)} />
                    </div>
                </SettingsSubsection>
                <SettingsSubsection title="Self-hosted / advanced" helper={texts.advancedHelper}>
                    <div class="grid gap-4 lg:grid-cols-2">
                        <Input id="htmlUrl" label={texts.htmlUrlLabel} bind:value={form.htmlUrl} disabled={!can.update} dirty={isDirty('htmlUrl')} />
                        <Input id="apiUrl" label="API URL" bind:value={form.apiUrl} disabled={!can.update} dirty={isDirty('apiUrl')} />
                        <Input id="customUser" label="SSH user" bind:value={form.customUser} disabled={!can.update} dirty={isDirty('customUser')} />
                        <Input id="customPort" type="number" label="SSH port" bind:value={form.customPort} disabled={!can.update} dirty={isDirty('customPort')} />
                        <div class="lg:col-span-2">
                            <Listbox id="privateKeyId" label="SSH private key (optional)" options={privateKeyOptions} value={form.privateKeyId ?? ''}
                                onchange={(value) => { form.privateKeyId = value === null || value === '' ? null : Number(value); }}
                                disabled={!can.update} />
                        </div>
                    </div>
                </SettingsSubsection>
            </SettingsSection>
        </form>

        <div class="application-settings-form mt-6">
            <SettingsSection title="Resources" description="Applications currently using this {texts.app}." flush>
                {#if applications.length === 0}
                    <Empty title="No resources use this source"
                        description="Applications will appear here after this {texts.app} is selected as their source."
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
                            <div>Repository</div>
                        </div>
                        {#each applications as application, index (index)}
                            <AppLink href={application.href} style={matches(application) ? undefined : 'display: none;'}
                                class="grid min-h-13 min-w-[680px] grid-cols-[minmax(10rem,.8fr)_minmax(10rem,.8fr)_minmax(12rem,1fr)_8rem] items-center border-b border-neutral-200 px-4 py-2.5 text-[12px] transition-colors last:border-b-0 hover:bg-neutral-50 hover:no-underline dark:border-white/[0.07] dark:hover:bg-white/[0.025]">
                                <span class="truncate text-neutral-500 dark:text-fg-dim">{application.project}</span>
                                <span class="truncate text-neutral-500 dark:text-fg-dim">{application.environment}</span>
                                <span class="truncate font-medium text-black dark:text-fg">{application.name}</span>
                                <span class="truncate text-neutral-500 dark:text-fg-dim">{application.repository}</span>
                            </AppLink>
                        {/each}
                    </div>
                {/if}
            </SettingsSection>
        </div>
    {:else}
        <header class="mb-8 flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
            <div class="min-w-0">
                <h1 class="truncate text-[24px]! leading-7! font-semibold! tracking-tight!">
                    {snapshot.name || texts.app}
                </h1>
                <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                    Finish connecting this {texts.app} before using it as a source
                </p>
            </div>
            {#if can.delete}
                <div class="shrink-0 sm:ml-auto">
                    {@render deleteButton()}
                </div>
            {/if}
        </header>

        <div class="application-settings-form flex flex-col gap-6">
            <SettingsSection title="Step 1 · Create an OAuth application" description={texts.step1Description}>
                <div class="flex flex-col gap-3 text-[12px] leading-5 text-neutral-600 dark:text-fg-dim">
                    <a href="{snapshot.htmlUrl.replace(/\/+$/, '')}{texts.applicationsPath}" target="_blank"
                        class="inline-flex w-fit items-center gap-1 font-medium text-black underline-offset-2 hover:underline dark:text-fg">
                        {snapshot.htmlUrl.replace(/\/+$/, '')}{texts.applicationsPath}
                        <ExternalLink />
                    </a>
                    <ul class="list-inside list-disc space-y-1.5">
                        <li>
                            Set <strong class="text-black dark:text-fg">Redirect URI</strong> to:
                            <code class={codeClass}>{redirectUri}</code>
                        </li>
                        {#if kind === 'gitlab'}
                            <li>
                                Enable scopes: <code class={codeClass}>api</code>,
                                <code class={codeClass}>read_user</code>,
                                <code class={codeClass}>read_repository</code>
                            </li>
                            <li>Uncheck <strong class="text-black dark:text-fg">Confidential</strong> if you run into issues</li>
                        {:else}
                            <li>
                                Keep <strong class="text-black dark:text-fg">Confidential client</strong> checked
                            </li>
                        {/if}
                    </ul>
                </div>
            </SettingsSection>

            <form class="contents" onsubmit={(event) => { event.preventDefault(); save(); }}>
                <SettingsSection title="Step 2 · Enter credentials" description={texts.step2Description}>
                    {#snippet actions()}
                        <Button type="submit" loading={saving}>Save</Button>
                    {/snippet}

                    <div class="grid gap-4 lg:grid-cols-2">
                        <Input id="name" label="Name" bind:value={form.name} dirty={isDirty('name')} />
                        <Input id="clientId" label={texts.clientIdLabel} required helper={texts.step2ClientIdHelper} bind:value={form.clientId} dirty={isDirty('clientId')} />
                        <Input id="clientSecretInput" label={texts.clientSecretLabel} type="password" required={!snapshot.clientSecretInput && !source.hasClientSecret}
                            helper={texts.step2SecretHelper} bind:value={form.clientSecretInput} dirty={isDirty('clientSecretInput')} />
                        <Input id={texts.ownerField} label={texts.ownerLabel} helper={texts.step2OwnerHelper} bind:value={form[texts.ownerField]} dirty={isDirty(texts.ownerField)} />
                    </div>

                    {#if showEndpointChoice}
                        <div class="mt-4 grid gap-4 lg:grid-cols-2">
                            <div class="lg:col-span-2 text-[12px] text-neutral-500 dark:text-fg-dim">
                                {texts.redirectHelp}
                            </div>
                            <div class="lg:col-span-2 max-w-md">
                                <Listbox id="use_custom_webhook_endpoint" label="Webhook endpoint" bind:value={useCustomWebhookEndpoint}
                                    onchange={() => persistRedirectUri()}
                                    options={[
                                        { value: 'false', label: 'Use an instance endpoint' },
                                        { value: 'true', label: 'Use a custom endpoint' },
                                    ]}
                                    helper="Use a custom public URL when Coolify is behind a tunnel or reverse proxy." />
                            </div>
                            <div class="lg:col-span-2" hidden={useCustomWebhookEndpoint === 'true'}>
                                <Listbox id="webhook_endpoint" label="Selected endpoint" helper={texts.endpointHelper} options={endpointOptions}
                                    bind:value={webhookEndpoint} onchange={() => persistRedirectUri()} />
                            </div>
                            <div class="lg:col-span-2" hidden={useCustomWebhookEndpoint !== 'true'}>
                                <Input id="custom_webhook_endpoint" type="url" label="Custom endpoint" placeholder="https://coolify.example.com"
                                    helper={texts.customHelper} bind:value={customWebhookEndpoint} oninput={() => persistRedirectUri(300)} />
                            </div>
                        </div>
                    {/if}

                    <div class="mt-4">
                        <button type="button" onclick={() => (advancedOpen = !advancedOpen)}
                            class="flex w-full items-center justify-between rounded-lg border border-neutral-200 px-3 py-2.5 text-left text-[12px] font-medium text-neutral-700 transition-colors hover:bg-neutral-50 dark:border-white/[0.08] dark:text-fg-dim dark:hover:bg-white/[0.03]">
                            Advanced / self-hosted
                            <svg class={['size-3.5 transition-transform', advancedOpen && 'rotate-180']} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                                <polyline points="6 9 12 15 18 9"></polyline>
                            </svg>
                        </button>
                        {#if advancedOpen}
                            <div class="mt-3 grid gap-4 rounded-lg border border-neutral-200 p-3 lg:grid-cols-2 dark:border-white/[0.08]">
                                <Input id="htmlUrl" label={texts.htmlUrlLabel} helper={texts.htmlUrlHelper} bind:value={form.htmlUrl} dirty={isDirty('htmlUrl')} />
                                <Input id="apiUrl" label="API URL" helper={texts.apiUrlHelper} bind:value={form.apiUrl} dirty={isDirty('apiUrl')} />
                                <Input id="customUser" label="SSH user" bind:value={form.customUser} dirty={isDirty('customUser')} />
                                <Input id="customPort" type="number" label="SSH port" bind:value={form.customPort} dirty={isDirty('customPort')} />
                                {#if !isCloud && (kind === 'gitea' || can.makeSystemWide)}
                                    <div class="max-w-xs lg:col-span-2">
                                        <Checkbox id="isSystemWide" label="System wide" helper={texts.systemWideHelper} bind:checked={form.isSystemWide} />
                                    </div>
                                {/if}
                            </div>
                        {/if}
                    </div>
                </SettingsSection>
            </form>

            {#if snapshot.clientId}
                <SettingsSection title={texts.step3Title} description={texts.step3Description}>
                    <a href={oauthUrl} class="button button-highlighted">
                        {texts.connect}
                        <ExternalLink />
                    </a>
                </SettingsSection>
            {/if}
        </div>
    {/if}
</div>
