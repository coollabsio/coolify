<script lang="ts" module>
    type Provider = 'none' | 'smtp' | 'resend';
    type Form = {
        useInstanceEmailSettings: boolean;
        emailProvider: Provider;
        smtpServerName: string | null;
        smtpFromAddress: string | null;
        smtpFromName: string | null;
        smtpHost: string | null;
        smtpPort: string | null;
        smtpEncryption: string | null;
        smtpUsername: string | null;
        smtpPassword: string | null;
        smtpTimeout: string | null;
        smtpEhloDomain: string | null;
        resendApiKey: string | null;
        resendFromAddress: string | null;
        resendFromName: string | null;
        testEmailAddress: string | null;
        deploymentCommitDetailsEmailNotifications: boolean;
        [event: string]: string | boolean | null;
    };
    type Preset = { value: string; label: string; host: string; port: string; encryption: string; username: string | null };
    type PageProps = { form: Form; isNewSmtpServer: boolean; failed: boolean };

    /** The text fields that the unsaved bar watches (wire:dirty of the Livewire component). */
    const textFields = [
        'smtpServerName', 'smtpFromAddress', 'smtpFromName', 'smtpHost', 'smtpPort', 'smtpEncryption', 'smtpUsername',
        'smtpPassword', 'smtpTimeout', 'smtpEhloDomain', 'resendApiKey', 'resendFromAddress', 'resendFromName',
    ] as const;
    type TextField = (typeof textFields)[number];

    const RESPONSE_PROPS = ['form', 'isNewSmtpServer', 'failed', 'activeEmailProvider', 'canUpdate', 'eventGroups', 'activeSmtpServerName', 'smtpServerOptions', 'sendTest'];
</script>

<script lang="ts">
    // livewire/notifications/email.blade.php with livewire/partials/smtp-server-picker.blade.php
    // (Livewire\Notifications\Email with ManagesSmtpServers). Web\Notifications\EmailController answers each request
    // with the page; its `form` prop is the form after the request, like the Livewire properties.
    import { router } from '@inertiajs/svelte';
    import type { Page } from '@inertiajs/core';
    import EventMultiselect, { type NotificationEventGroup } from '@/components/notifications/EventMultiselect.svelte';
    import NotificationsLayout, { type SearchItem } from '@/components/notifications/NotificationsLayout.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';

    let {
        form,
        isNewSmtpServer: serverIsNewSmtpServer,
        activeEmailProvider,
        providerLabels,
        isCloud,
        canUpdate,
        eventGroups,
        activeSmtpServerName,
        smtpServerOptions,
        smtpPresets,
        sendTest,
        searchItems,
        urls,
    }: {
        form: Form;
        isNewSmtpServer: boolean;
        activeEmailProvider: Provider;
        providerLabels: Record<Provider, string>;
        isCloud: boolean;
        canUpdate: boolean;
        eventGroups: NotificationEventGroup[];
        activeSmtpServerName: string;
        smtpServerOptions: { value: string; label: string }[];
        smtpPresets: Preset[];
        sendTest: { enabled: boolean; disabledTitle: string };
        searchItems: SearchItem[];
        urls: {
            save: string;
            instantSave: string;
            commitDetails: string;
            event: string;
            test: string;
            switchServer: string;
            renameServer: string;
            deleteServer: string;
        };
    } = $props();

    // The form fields (Livewire properties) and the values that the server last received (wire:dirty).
    // svelte-ignore state_referenced_locally
    let values = $state<Form>({ ...form });
    // svelte-ignore state_referenced_locally
    let synced = $state<Form>({ ...form });
    // svelte-ignore state_referenced_locally
    let isNewSmtpServer = $state(serverIsNewSmtpServer);
    let selectedSmtpServer = $state<ListboxValue>('active');
    let saving = $state(false);

    let renameOpen = $state(false);
    let renamedSmtpServerName = $state('');
    let addOpen = $state(false);
    let newSmtpServerName = $state('');
    let newSmtpServerTemplate = $state<ListboxValue>(null);
    let testOpen = $state(false);

    const isDirtyField = (key: TextField): boolean => (values[key] ?? '') !== (synced[key] ?? '');
    const isDirty = $derived(textFields.some((key) => isDirtyField(key)) || (values.testEmailAddress ?? '') !== (synced.testEmailAddress ?? ''));

    // Same rule as SmtpPresets::requiresLogin(), so the required marks follow the fields while you type.
    const providerHosts = $derived(smtpPresets.map((preset) => preset.host));
    const isProviderHost = (host: string | null): boolean => providerHosts.includes(String(host ?? '').trim().toLowerCase());
    const passwordRequired = $derived(isProviderHost(values.smtpHost) || !!values.smtpUsername);
    const smtpServerOptionsHaveSaved = $derived(smtpServerOptions.length > 1);

    const providerOptions = $derived(Object.entries(providerLabels).map(([value, label]) => ({ value, label })));
    const serviceOptions = $derived([
        { value: 'true', label: isCloud ? 'Use hosted email service' : 'Use system-wide settings' },
        { value: 'false', label: 'Use team email settings' },
    ]);
    const encryptionOptions = [
        { value: 'starttls', label: 'StartTLS' },
        { value: 'tls', label: 'TLS / SSL' },
        { value: 'none', label: 'None' },
    ];

    /**
     * Livewire hydrates a null property with its default value, so the next request turns an empty encryption into
     * 'starttls' (Email::$smtpEncryption).
     */
    function payload(extra: Record<string, unknown> = {}): Record<string, unknown> {
        values.smtpEncryption ??= 'starttls';

        return { ...values, isNewSmtpServer, ...extra };
    }

    /**
     * Each Livewire request sends the deferred fields, so afterwards nothing is dirty, also after a failed action.
     * The answer carries the form after the request. Resolves to true when the action succeeded.
     */
    function post(url: string, data: Record<string, unknown>): Promise<boolean> {
        let succeeded = false;

        return new Promise((resolve) => {
            router.post(url, data as never, {
                preserveScroll: true,
                preserveState: true,
                // Only the props of the page: the shell (sidebar) of a POST URL would not mark this page active.
                only: RESPONSE_PROPS,
                onSuccess: (page: Page) => {
                    const props = page.props as unknown as PageProps;
                    succeeded = !props.failed;
                    values = { ...props.form };
                    synced = { ...props.form };
                    isNewSmtpServer = props.isNewSmtpServer;
                },
                onFinish: () => resolve(succeeded),
            });
        });
    }

    async function submit(event?: SubmitEvent): Promise<void> {
        event?.preventDefault();
        saving = true;
        await post(urls.save, payload());
        saving = false;
    }

    async function selectEmailProvider(value: ListboxValue): Promise<void> {
        values.emailProvider = value as Provider;
        await post(urls.save, payload({ select: true }));
    }

    async function selectEmailService(value: ListboxValue): Promise<void> {
        values.useInstanceEmailSettings = value === 'true';
        await post(urls.instantSave, payload());
    }

    function saveCommitDetails(checked: boolean): void {
        values.deploymentCommitDetailsEmailNotifications = checked;
        void post(urls.commitDetails, payload());
    }

    function toggleEvent(property: string): void {
        void post(urls.event, payload({ property }));
    }

    function switchSmtpServer(value: ListboxValue): Promise<void> | void {
        if (value === 'active') {
            return;
        }

        return post(urls.switchServer, payload({ id: value })).then(() => {
            selectedSmtpServer = 'active';
        });
    }

    async function renameSmtpServer(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        renameOpen = false;
        if (await post(urls.renameServer, payload({ name: renamedSmtpServerName }))) {
            renamedSmtpServerName = '';
        }
    }

    async function deleteSmtpServer(): Promise<true> {
        await post(urls.deleteServer, payload());

        return true;
    }

    /** addSmtpServer(): a new server with the fields of the selected template or empty fields. Nothing is saved yet. */
    function addSmtpServer(event: SubmitEvent): void {
        event.preventDefault();
        if (newSmtpServerName.trim() === '') {
            return;
        }
        addOpen = false;
        const preset = smtpPresets.find((item) => item.value === newSmtpServerTemplate);
        values = {
            ...values,
            smtpServerName: newSmtpServerName,
            smtpHost: preset?.host ?? null,
            smtpPort: preset?.port ?? null,
            smtpEncryption: preset?.encryption ?? 'starttls',
            smtpUsername: preset?.username ?? null,
            smtpPassword: null,
            smtpTimeout: null,
            smtpEhloDomain: null,
        };
        // The server answered the request with these values, so they are not dirty.
        synced = { ...values };
        isNewSmtpServer = true;
        newSmtpServerName = '';
        newSmtpServerTemplate = null;
    }

    /** cancelNewSmtpServer(): load the saved settings again. */
    function cancelNewSmtpServer(): void {
        isNewSmtpServer = false;
        router.reload({
            only: ['form'],
            onSuccess: (page: Page) => {
                const saved = (page.props as unknown as PageProps).form;
                values = { ...saved };
                synced = { ...saved };
            },
        });
    }

    async function sendTestEmail(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        testOpen = false;
        await post(urls.test, payload());
    }

    /** The value of a text field for bind:value. */
    function text(key: TextField | 'testEmailAddress'): string | null {
        const value = values[key];

        return typeof value === 'string' ? value : null;
    }
</script>

<NotificationsLayout {searchItems}>
    <div class="flex flex-col gap-6">
        <form onsubmit={submit} class="application-settings-form">
            <UnsavedBar dirty={isDirty} {saving} onsave={() => submit()} />
            <SettingsSection title="Email delivery">
                {#snippet actions()}
                    {#if sendTest.enabled}
                        <ModalInput title="Send Test Email" bind:open={testOpen}>
                            {#snippet content()}
                                <button type="button" class="button">
                                    <Reicon name="notifications" class="size-3.5" />
                                    Send test
                                </button>
                            {/snippet}
                            <form onsubmit={sendTestEmail} class="flex w-full flex-col gap-4">
                                <Input id="testEmailAddress" bind:value={() => text('testEmailAddress'), (next) => (values.testEmailAddress = next as string | null)}
                                    placeholder="test@example.com" label="Recipient" required />
                                <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                                    <button type="submit" class="button button-highlighted">
                                        Send email
                                    </button>
                                </div>
                            </form>
                        </ModalInput>
                    {:else}
                        <button type="button" class="button" disabled title={sendTest.disabledTitle}>
                            <Reicon name="notifications" class="size-3.5" />
                            Send test
                        </button>
                    {/if}
                {/snippet}

                <div class="grid gap-4 lg:grid-cols-2">
                    <div class="lg:col-span-2">
                        <div class="w-full sm:w-72">
                            <Listbox id="useInstanceEmailSettings" label="Email service" disabled={!canUpdate}
                                value={values.useInstanceEmailSettings ? 'true' : 'false'} options={serviceOptions}
                                onchange={selectEmailService} />
                        </div>
                    </div>
                </div>
            </SettingsSection>
        </form>

        {#if !values.useInstanceEmailSettings}
            <div class="application-settings-form">
                <SettingsSection title="Email provider" description="Only one provider sends email. Select a provider to see its settings.">
                    {#snippet badges()}
                        <div class="w-40">
                            <Listbox id="emailProvider" disabled={!canUpdate} bind:value={values.emailProvider} options={providerOptions}
                                onchange={selectEmailProvider} />
                        </div>
                    {/snippet}
                    <div class="grid gap-4 lg:grid-cols-3">
                        {#if values.emailProvider === 'none'}
                            <p class="text-sm text-neutral-500 lg:col-span-3 dark:text-neutral-400">
                                The team does not get email notifications. Select a provider next to the title to set it up.
                            </p>
                        {/if}

                        {#if values.emailProvider !== activeEmailProvider}
                            <div class="lg:col-span-3">
                                <Callout type="warning" title="Not active yet">
                                    Enter the {providerLabels[values.emailProvider]} settings and save.
                                    {#if activeEmailProvider === 'none'}
                                        Until then, the team does not get email notifications.
                                    {:else}
                                        Until then, Coolify sends email with
                                        {providerLabels[activeEmailProvider]}.
                                    {/if}
                                </Callout>
                            </div>
                        {/if}

                        {#if values.emailProvider === 'smtp'}
                            {@render smtpServerPicker()}
                        {:else if values.emailProvider === 'resend'}
                            <div>
                                {#if canUpdate}
                                    <Input required type="password" id="resendApiKey" placeholder="API key" label="Resend API key"
                                        autocomplete="new-password" bind:value={() => text('resendApiKey'), (next) => (values.resendApiKey = next as string | null)}
                                        dirty={isDirtyField('resendApiKey')} />
                                {:else}
                                    <Input disabled label="Resend API key" value="Hidden (only admins can view)" />
                                {/if}
                            </div>
                            {@render textInput('resendFromName', { required: true, label: 'From name', helper: 'Name shown in email from Resend.' })}
                            {@render textInput('resendFromAddress', { required: true, label: 'From address', helper: 'Address used in email from Resend. It must be on a domain verified in Resend.' })}
                        {/if}
                    </div>
                </SettingsSection>
            </div>
        {/if}

        <div class="application-settings-form">
            <SettingsSection title="Notification events">
                <div class="grid gap-4 lg:grid-cols-2">
                    {#each eventGroups as group (group.id)}
                        <EventMultiselect id={group.id} label={group.label} events={group.events} disabled={!canUpdate}
                            ontoggle={toggleEvent} />
                    {/each}
                </div>
                <div class="mt-4">
                    <Checkbox id="deploymentCommitDetailsEmailNotifications" disabled={!canUpdate}
                        checked={values.deploymentCommitDetailsEmailNotifications} onchange={saveCommitDetails}
                        label="Include commit details in deployment emails"
                        helper="Adds the commit SHA, branch, and commit message to deployment success and failure emails." />
                </div>
            </SettingsSection>
        </div>
    </div>
</NotificationsLayout>

{#snippet textInput(key: TextField, options: { label: string; helper?: string; placeholder?: string; required?: boolean; type?: 'text' | 'number' })}
    <Input id={key} type={options.type ?? 'text'} required={options.required ?? false} label={options.label}
        helper={options.helper ?? null} placeholder={options.placeholder ?? null} disabled={!canUpdate}
        bind:value={() => text(key), (next) => (values[key] = next === null ? null : String(next))}
        dirty={isDirtyField(key)} />
{/snippet}

<!-- livewire/partials/smtp-server-picker.blade.php -->
{#snippet smtpServerPicker()}
    <div class="flex flex-col gap-3 lg:col-span-3">
        {#if isNewSmtpServer}
            <Callout type="info" title="New SMTP server: {values.smtpServerName}">
                Enter the settings, then save. The server
                {activeSmtpServerName} stays in the server list.
                <div class="mt-2">
                    <button type="button" class="button" onclick={cancelNewSmtpServer}>Cancel</button>
                </div>
            </Callout>
        {:else}
            <div class="flex flex-wrap items-end gap-2">
                <div class="w-full sm:w-72">
                    <Listbox id="selectedSmtpServer" label="SMTP server" disabled={!canUpdate} bind:value={selectedSmtpServer}
                        options={smtpServerOptions} onchange={switchSmtpServer} />
                </div>
                {#if canUpdate}
                    <ModalInput title="Rename SMTP server" bind:open={renameOpen}>
                        {#snippet content()}
                            <button type="button" class="icon-button mb-0.5" title="Rename server"
                                aria-label="Rename SMTP server {activeSmtpServerName}"
                                onclick={() => (renamedSmtpServerName = activeSmtpServerName)}>
                                <Reicon name="edit" class="size-3.5" />
                            </button>
                        {/snippet}
                        <form onsubmit={renameSmtpServer} class="application-settings-form flex flex-col gap-4">
                            <Input id="renamedSmtpServerName" bind:value={renamedSmtpServerName} label="Name" required
                                helper="Name to find this server in the SMTP server list." />
                            <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                                <button type="submit" class="button button-highlighted">
                                    Save
                                </button>
                            </div>
                        </form>
                    </ModalInput>
                    {#if smtpServerOptionsHaveSaved}
                        {#key activeSmtpServerName}
                            <ModalConfirmation title="Delete SMTP server?" onsubmit={deleteSmtpServer}
                                actions={[`The SMTP server ${activeSmtpServerName} is deleted. Coolify then uses the next server in the list.`]}
                                confirmWithText={false} confirmWithPassword={false}
                                step2ButtonText="Delete server">
                                {#snippet trigger()}
                                    <button type="button"
                                        class="icon-button mb-0.5 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                        title="Delete server" aria-label="Delete SMTP server {activeSmtpServerName}">
                                        <Reicon name="trash" class="size-3.5" />
                                    </button>
                                {/snippet}
                            </ModalConfirmation>
                        {/key}
                    {/if}
                    <ModalInput title="Add SMTP server" bind:open={addOpen}>
                        {#snippet content()}
                            <button type="button" class="button ml-2">
                                <Reicon name="plus" class="size-3.5" />
                                Add server
                            </button>
                        {/snippet}
                        <form onsubmit={addSmtpServer} class="application-settings-form flex flex-col gap-4">
                            <Input id="newSmtpServerName" bind:value={newSmtpServerName} label="Name" placeholder="PostShiba production"
                                helper="Name to find this server in the SMTP server list." required />
                            <Listbox id="newSmtpServerTemplate" bind:value={newSmtpServerTemplate} label="Template"
                                placeholder="None (enter the settings yourself)"
                                helper="Fills in the host, port, and encryption of the provider. You then enter the username and password from the provider."
                                options={smtpPresets.map(({ value, label }) => ({ value, label }))} />
                            <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                                <button type="submit" class="button button-highlighted">
                                    Add server
                                </button>
                            </div>
                        </form>
                    </ModalInput>
                {/if}
            </div>
        {/if}
    </div>

    <div class="flex flex-col gap-3 border-t border-neutral-200 pt-4 lg:col-span-3 dark:border-white/[0.08]">
        <h4 class="text-sm font-semibold text-black dark:text-fg">Sender</h4>
        <div class="grid gap-4 lg:grid-cols-2">
            {@render textInput('smtpFromName', { required: true, label: 'From name', helper: 'Name shown in email from this server.' })}
            {@render textInput('smtpFromAddress', { required: true, label: 'From address', helper: 'Address used in email from this server. It must be on a domain that this server can send from.' })}
        </div>
    </div>

    <div class="flex flex-col gap-3 border-t border-neutral-200 pt-4 lg:col-span-3 dark:border-white/[0.08]">
        <h4 class="text-sm font-semibold text-black dark:text-fg">Connection</h4>
        <div class="grid gap-4 lg:grid-cols-3">
            {@render textInput('smtpHost', { required: true, label: 'Host', placeholder: 'smtp.mailgun.org' })}
            {@render textInput('smtpPort', { required: true, label: 'Port', placeholder: '587', type: 'number' })}
            <Listbox required id="smtpEncryption" label="Encryption" disabled={!canUpdate} bind:value={values.smtpEncryption}
                options={encryptionOptions} />
        </div>
    </div>

    <div class="flex flex-col gap-3 border-t border-neutral-200 pt-4 lg:col-span-3 dark:border-white/[0.08]">
        <h4 class="text-sm font-semibold text-black dark:text-fg">Authentication</h4>
        <div class="grid gap-4 lg:grid-cols-2">
            <Input id="smtpUsername" label="Username" disabled={!canUpdate} required={isProviderHost(values.smtpHost)}
                bind:value={() => text('smtpUsername'), (next) => (values.smtpUsername = next === null ? null : String(next))}
                dirty={isDirtyField('smtpUsername')}
                helper="The SMTP username from your provider. Leave it empty only for a relay that does not need a login, for example a local mail server." />
            {#if canUpdate}
                <Input id="smtpPassword" type="password" label="Password" autocomplete="new-password" required={passwordRequired}
                    bind:value={() => text('smtpPassword'), (next) => (values.smtpPassword = next === null ? null : String(next))}
                    dirty={isDirtyField('smtpPassword')}
                    helper="The SMTP password from your provider. It is required when you enter a username." />
            {:else}
                <Input disabled label="Password" value="Hidden (only admins can view)" />
            {/if}
        </div>
    </div>

    <div class="flex flex-col gap-3 border-t border-neutral-200 pt-4 lg:col-span-3 dark:border-white/[0.08]">
        <h4 class="text-sm font-semibold text-black dark:text-fg">Advanced</h4>
        <div class="grid gap-4 lg:grid-cols-2">
            {@render textInput('smtpTimeout', { label: 'Timeout', helper: 'Maximum delivery time in seconds.', type: 'number' })}
            {@render textInput('smtpEhloDomain', { label: 'EHLO domain', placeholder: 'coolify.example.com', helper: 'Fully qualified domain sent in the SMTP EHLO command. Uses the system default when empty.' })}
        </div>
    </div>
{/snippet}
