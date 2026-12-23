<script lang="ts">
    // livewire/settings-email.blade.php with livewire/partials/smtp-server-picker.blade.php and
    // livewire/partials/settings-email-send-test.blade.php. Web\Settings\EmailController saves (submit and
    // selectEmailProvider), sends the test email, and switches, renames, and deletes SMTP servers. The SMTP
    // password and the Resend API key are not sent to the browser: the form sends them only after the user
    // typed in the field, and the server keeps the saved value otherwise.
    import { router } from '@inertiajs/svelte';
    import type { Page } from '@inertiajs/core';
    import SettingsLayout from '@/components/settings/SettingsLayout.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';

    type Provider = 'none' | 'smtp' | 'resend';
    type Fields = {
        emailProvider: Provider;
        smtpServerName: string | null;
        smtpFromAddress: string | null;
        smtpFromName: string | null;
        smtpHost: string | null;
        smtpPort: string | null;
        smtpEncryption: string | null;
        smtpUsername: string | null;
        smtpTimeout: string | null;
        smtpEhloDomain: string | null;
        notificationFromAddress: string | null;
        notificationFromName: string | null;
        resendFromAddress: string | null;
        resendFromName: string | null;
    };
    type SecretKey = 'smtpPassword' | 'resendApiKey';
    type Preset = { value: string; label: string; host: string; port: string; encryption: string; username: string | null };
    type PageProps = { form: Fields; failed: boolean };

    let {
        form: savedForm,
        savedSecrets,
        activeEmailProvider,
        providerLabels,
        activeSmtpServerName,
        smtpServerOptions,
        smtpPresets,
        sendTest,
        urls,
    }: {
        form: Fields;
        savedSecrets: Record<SecretKey, boolean>;
        activeEmailProvider: Provider;
        providerLabels: Record<Provider, string>;
        activeSmtpServerName: string;
        smtpServerOptions: { value: string; label: string }[];
        smtpPresets: Preset[];
        sendTest: { enabled: boolean; disabledTitle: string; recipient: string };
        urls: { save: string; test: string; switchServer: string; addServer: string; renameServer: string; deleteServer: string };
    } = $props();

    const blankSecrets = (): Record<SecretKey, string> => ({ smtpPassword: '', resendApiKey: '' });
    const untouched = (): Record<SecretKey, boolean> => ({ smtpPassword: false, resendApiKey: false });

    // The form fields (Livewire properties) and the values that the server last received (wire:dirty).
    // svelte-ignore state_referenced_locally
    let values = $state<Fields>({ ...savedForm });
    // svelte-ignore state_referenced_locally
    let synced = $state<Fields>({ ...savedForm });
    let secrets = $state(blankSecrets());
    // A secret is sent only after the user typed in its field.
    let touched = $state(untouched());
    let syncedSecrets = $state(blankSecrets());
    let isNewSmtpServer = $state(false);
    let selectedSmtpServer = $state<ListboxValue>('active');
    let saving = $state(false);

    let renameOpen = $state(false);
    let renamedSmtpServerName = $state('');
    let addOpen = $state(false);
    let newSmtpServerName = $state('');
    let newSmtpServerTemplate = $state<ListboxValue>(null);
    let testOpen = $state(false);
    // svelte-ignore state_referenced_locally
    let testEmailAddress = $state(sendTest.recipient);
    let testUsesNotificationSender = $state(false);

    // x-unsaved-bar targets.
    const barFields = [
        'smtpFromName', 'smtpFromAddress', 'smtpHost', 'smtpPort', 'smtpEncryption', 'smtpUsername', 'smtpTimeout',
        'smtpEhloDomain', 'resendFromName', 'resendFromAddress', 'notificationFromName', 'notificationFromAddress',
    ] as const;
    const isDirtyField = (key: keyof Fields): boolean => (values[key] ?? '') !== (synced[key] ?? '');
    const isDirtySecret = (key: SecretKey): boolean => secrets[key] !== syncedSecrets[key];
    const isDirty = $derived(barFields.some((key) => isDirtyField(key)) || isDirtySecret('smtpPassword') || isDirtySecret('resendApiKey'));

    // Same rule as SmtpPresets::requiresLogin(), so the required marks follow the fields while you type.
    const providerHosts = $derived(smtpPresets.map((preset) => preset.host));
    const isProviderHost = (host: string | null): boolean => providerHosts.includes(String(host ?? '').trim().toLowerCase());
    const passwordRequired = $derived(isProviderHost(values.smtpHost) || !!values.smtpUsername);
    const smtpServerOptionsHaveSaved = $derived(smtpServerOptions.length > 1);

    const providerOptions = $derived(Object.entries(providerLabels).map(([value, label]) => ({ value, label })));
    const encryptionOptions = [
        { value: 'starttls', label: 'StartTLS' },
        { value: 'tls', label: 'TLS / SSL' },
        { value: 'none', label: 'None' },
    ];

    function onSecretInput(key: SecretKey): void {
        touched[key] = true;
    }

    /** The fields of the page, with each secret that the user typed. */
    function payload(extra: Record<string, unknown> = {}): Record<string, unknown> {
        applyPropertyDefaults();
        const data: Record<string, unknown> = { ...values, isNewSmtpServer, ...extra };
        for (const key of ['smtpPassword', 'resendApiKey'] as SecretKey[]) {
            if (touched[key]) {
                data[key] = secrets[key];
            }
        }

        return data;
    }

    /**
     * Livewire hydrates a null property with its default value, so the next request turns an empty encryption into
     * 'starttls' (SettingsEmail::$smtpEncryption).
     */
    function applyPropertyDefaults(): void {
        values.smtpEncryption ??= 'starttls';
    }

    /** Take the saved values (Livewire loadEmailSettings()). */
    function resetFromServer(form: Fields): void {
        values = { ...form };
        synced = { ...form };
        secrets = blankSecrets();
        syncedSecrets = blankSecrets();
        touched = untouched();
        isNewSmtpServer = false;
        selectedSmtpServer = 'active';
    }

    /**
     * Each Livewire request sends the deferred fields, so afterwards nothing is dirty, also after a failed action.
     * `reset`: a successful action loads the saved values again.
     */
    /** Resolves to true when the action succeeded. */
    function post(url: string, data: Record<string, unknown>, reset: boolean): Promise<boolean> {
        applyPropertyDefaults();
        const sentValues = { ...values };
        let succeeded = false;
        const sentSecrets = { ...secrets };

        return new Promise((resolve) => {
            router.post(url, data as never, {
                preserveScroll: true,
                preserveState: true,
                onSuccess: (page: Page) => {
                    const props = page.props as unknown as PageProps;
                    succeeded = !props.failed;
                    if (reset && !props.failed) {
                        resetFromServer(props.form);
                    } else {
                        synced = sentValues;
                        syncedSecrets = sentSecrets;
                    }
                },
                onFinish: () => resolve(succeeded),
            });
        });
    }

    async function submit(event?: SubmitEvent): Promise<void> {
        event?.preventDefault();
        saving = true;
        await post(urls.save, payload(), true);
        saving = false;
    }

    async function selectEmailProvider(value: ListboxValue): Promise<void> {
        values.emailProvider = value as Provider;
        await post(urls.save, payload({ select: true }), true);
    }

    function switchSmtpServer(value: ListboxValue): Promise<void> | void {
        if (value === 'active') {
            return;
        }

        return post(urls.switchServer, { id: value }, true).then(() => {
            selectedSmtpServer = 'active';
        });
    }

    async function renameSmtpServer(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        renameOpen = false;
        const name = renamedSmtpServerName;
        // Only the name is saved; other unsaved changes on the page stay unsaved.
        const keep = { values: { ...values }, synced: { ...synced } };
        const renamed = await post(urls.renameServer, { name }, false);
        if (renamed) {
            values = { ...keep.values, smtpServerName: name };
            synced = { ...keep.synced, smtpServerName: name };
            renamedSmtpServerName = '';
        }
    }

    async function deleteSmtpServer(): Promise<true> {
        await post(urls.deleteServer, {}, true);

        return true;
    }

    /**
     * addSmtpServer(): a new server with the fields of the selected template or empty fields. Nothing is saved yet.
     * The server checks the name and the template first; an error is a toast and the dialog stays open.
     */
    async function addSmtpServer(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (!(await post(urls.addServer, { name: newSmtpServerName, template: newSmtpServerTemplate }, false))) {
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
            smtpTimeout: null,
            smtpEhloDomain: null,
        };
        // The new server has no password yet.
        secrets.smtpPassword = '';
        touched.smtpPassword = true;
        // The server answered the request with these values, so they are not dirty.
        synced = { ...values };
        syncedSecrets = { ...secrets };
        isNewSmtpServer = true;
        newSmtpServerName = '';
        newSmtpServerTemplate = null;
    }

    function cancelNewSmtpServer(): void {
        resetFromServer(savedForm);
    }

    async function sendTestEmail(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        testOpen = false;
        await post(urls.test, payload({ testEmailAddress, testUsesNotificationSender }), false);
    }

</script>

<SettingsLayout>
    <div class="application-settings-form mx-auto flex w-full max-w-none min-w-0 flex-col gap-6">
        <!-- One bar for the whole page. Save validates only the provider that is selected. -->
        <UnsavedBar dirty={isDirty} {saving} onsave={() => submit()} />

        <form onsubmit={submit} novalidate>
            <SettingsSection title="Email delivery"
                description="Only one provider sends email. Select a provider to see its settings.">
                {#snippet badges()}
                    <div class="w-40">
                        <Listbox id="emailProvider" bind:value={values.emailProvider} options={providerOptions}
                            onchange={selectEmailProvider} />
                    </div>
                {/snippet}
                {#snippet actions()}
                    {#if sendTest.enabled}
                        <ModalInput title="Send Test Email" bind:open={testOpen}>
                            {#snippet content()}
                                <button type="button" class="button">
                                    <Reicon name="notifications" class="size-3.5" />
                                    Send test
                                </button>
                            {/snippet}
                            <form onsubmit={sendTestEmail} class="application-settings-form flex flex-col gap-4">
                                <Input id="testEmailAddress" bind:value={testEmailAddress} placeholder="test@example.com"
                                    label="Recipient" required />
                                <Checkbox id="testUsesNotificationSender" bind:checked={testUsesNotificationSender}
                                    label="Send from the notification sender" />
                                <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                                    <button type="submit" class="button">Send email</button>
                                </div>
                            </form>
                        </ModalInput>
                    {:else}
                        <!-- Always show the button, so that admins know a test is possible once a provider is saved. -->
                        <button type="button" class="button" disabled title={sendTest.disabledTitle}>
                            <Reicon name="notifications" class="size-3.5" />
                            Send test
                        </button>
                    {/if}
                {/snippet}
                <div class="grid gap-4 lg:grid-cols-3">
                    {#if values.emailProvider === 'none'}
                        <p class="text-sm text-neutral-500 lg:col-span-3 dark:text-neutral-400">
                            Coolify does not send email. Select a provider next to the title to set it up.
                        </p>
                    {/if}

                    {#if values.emailProvider !== activeEmailProvider}
                        <div class="lg:col-span-3">
                            <Callout type="warning" title="Not active yet">
                                Enter the {providerLabels[values.emailProvider]} settings and save.
                                {#if activeEmailProvider === 'none'}
                                    Until then, Coolify does not send email.
                                {:else}
                                    Until then, Coolify sends email with
                                    {providerLabels[activeEmailProvider]}.
                                {/if}
                            </Callout>
                        </div>
                    {/if}

                    {#if values.emailProvider === 'smtp'}
                        <!-- livewire/partials/smtp-server-picker.blade.php -->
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
                                        <Listbox id="selectedSmtpServer" label="SMTP server" bind:value={selectedSmtpServer}
                                            options={smtpServerOptions} onchange={switchSmtpServer} />
                                    </div>
                                    <ModalInput title="Rename SMTP server" bind:open={renameOpen}>
                                        {#snippet content()}
                                            <!-- Set the name in the browser. -->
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
                                            <Input id="newSmtpServerName" bind:value={newSmtpServerName} label="Name"
                                                placeholder="PostShiba production"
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
                                </div>
                            {/if}
                        </div>

                        <div class="flex flex-col gap-3 border-t border-neutral-200 pt-4 lg:col-span-3 dark:border-white/[0.08]">
                            <h4 class="text-sm font-semibold text-black dark:text-fg">Sender</h4>
                            <div class="grid gap-4 lg:grid-cols-2">
                                <Input required id="smtpFromName" bind:value={values.smtpFromName} dirty={isDirtyField('smtpFromName')} helper="Name shown in email from this server." label="From name" />
                                <Input required id="smtpFromAddress" bind:value={values.smtpFromAddress} dirty={isDirtyField('smtpFromAddress')}
                                    helper="Address used in email from this server. It must be on a domain that this server can send from."
                                    label="From address" />
                            </div>
                        </div>

                        <div class="flex flex-col gap-3 border-t border-neutral-200 pt-4 lg:col-span-3 dark:border-white/[0.08]">
                            <h4 class="text-sm font-semibold text-black dark:text-fg">Connection</h4>
                            <div class="grid gap-4 lg:grid-cols-3">
                                <Input required id="smtpHost" bind:value={values.smtpHost} dirty={isDirtyField('smtpHost')} placeholder="smtp.mailgun.org" label="Host" />
                                <Input required id="smtpPort" type="number" bind:value={values.smtpPort} dirty={isDirtyField('smtpPort')} placeholder="587" label="Port" />
                                <Listbox required id="smtpEncryption" label="Encryption" bind:value={values.smtpEncryption} options={encryptionOptions} />
                            </div>
                        </div>

                        <div class="flex flex-col gap-3 border-t border-neutral-200 pt-4 lg:col-span-3 dark:border-white/[0.08]">
                            <h4 class="text-sm font-semibold text-black dark:text-fg">Authentication</h4>
                            <div class="grid gap-4 lg:grid-cols-2">
                                <Input id="smtpUsername" label="Username" bind:value={values.smtpUsername} dirty={isDirtyField('smtpUsername')}
                                    required={isProviderHost(values.smtpHost)}
                                    helper="The SMTP username from your provider. Leave it empty only for a relay that does not need a login, for example a local mail server." />
                                <Input id="smtpPassword" type="password" label="Password" autocomplete="new-password"
                                    bind:value={secrets.smtpPassword} oninput={() => onSecretInput('smtpPassword')}
                                    dirty={isDirtySecret('smtpPassword')} required={passwordRequired}
                                    placeholder={savedSecrets.smtpPassword && !touched.smtpPassword ? '••••••••' : ''}
                                    helper="The SMTP password from your provider. It is required when you enter a username." />
                            </div>
                        </div>

                        <div class="flex flex-col gap-3 border-t border-neutral-200 pt-4 lg:col-span-3 dark:border-white/[0.08]">
                            <h4 class="text-sm font-semibold text-black dark:text-fg">Advanced</h4>
                            <div class="grid gap-4 lg:grid-cols-2">
                                <Input id="smtpTimeout" type="number" bind:value={values.smtpTimeout} dirty={isDirtyField('smtpTimeout')} helper="Maximum delivery time in seconds." label="Timeout" />
                                <Input id="smtpEhloDomain" bind:value={values.smtpEhloDomain} dirty={isDirtyField('smtpEhloDomain')} placeholder="coolify.example.com"
                                    helper="Fully qualified domain sent in the SMTP EHLO command. Uses the system default when empty."
                                    label="EHLO domain" />
                            </div>
                        </div>
                    {:else if values.emailProvider === 'resend'}
                        <Input required type="password" id="resendApiKey" label="Resend API key" autocomplete="new-password"
                            bind:value={secrets.resendApiKey} oninput={() => onSecretInput('resendApiKey')}
                            dirty={isDirtySecret('resendApiKey')}
                            placeholder={savedSecrets.resendApiKey && !touched.resendApiKey ? '••••••••' : 'API key'} />
                        <Input required id="resendFromName" bind:value={values.resendFromName} dirty={isDirtyField('resendFromName')} helper="Name shown in email from Resend." label="From name" />
                        <Input required id="resendFromAddress" bind:value={values.resendFromAddress} dirty={isDirtyField('resendFromAddress')}
                            helper="Address used in email from Resend. It must be on a domain verified in Resend."
                            label="From address" />
                    {/if}

                    {#if values.emailProvider !== 'none'}
                        <Input id="notificationFromName" bind:value={values.notificationFromName} dirty={isDirtyField('notificationFromName')} placeholder="Uses the from name when empty"
                            helper="Name shown in notification emails (deployments, backups, server alerts) to teams that use the instance email settings."
                            label="Notification from name" />
                        <Input id="notificationFromAddress" bind:value={values.notificationFromAddress} dirty={isDirtyField('notificationFromAddress')} placeholder="Uses the from address when empty"
                            helper="Address used for notification emails. Password resets and invitations still use the from address. Use a separate subdomain (for example alerts@notifications.example.com) to keep the reputation of the two senders apart. Your SMTP provider or Resend must allow this address."
                            label="Notification from address" />
                    {/if}
                </div>
            </SettingsSection>
        </form>
    </div>
</SettingsLayout>
