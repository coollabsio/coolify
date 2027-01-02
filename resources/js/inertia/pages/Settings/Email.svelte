<script lang="ts">
    // livewire/settings-email.blade.php with livewire/partials/smtp-server-picker.blade.php and
    // livewire/partials/settings-email-send-test.blade.php. Web\Settings\EmailController saves (submit and
    // selectEmailProvider), sends the test email, and switches, renames, and deletes SMTP servers. The SMTP
    // password and the Resend API key are not sent to the browser: the form sends them only after the user
    // typed in the field, and the server keeps the saved value otherwise.
    import { router } from '@inertiajs/svelte';
    import type { Page } from '@inertiajs/core';
    import SmtpServerFields from '@/components/email/SmtpServerFields.svelte';
    import SmtpServerPicker, { type SmtpPreset } from '@/components/email/SmtpServerPicker.svelte';
    import SettingsLayout from '@/components/settings/SettingsLayout.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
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
        smtpPresets: SmtpPreset[];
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
    let saving = $state(false);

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

    const providerOptions = $derived(Object.entries(providerLabels).map(([value, label]) => ({ value, label })));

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

    async function renameSmtpServer(name: string): Promise<boolean> {
        // Only the name is saved; other unsaved changes on the page stay unsaved.
        const keep = { values: { ...values }, synced: { ...synced } };
        const renamed = await post(urls.renameServer, { name }, false);
        if (renamed) {
            values = { ...keep.values, smtpServerName: name };
            synced = { ...keep.synced, smtpServerName: name };
        }

        return renamed;
    }

    /** addSmtpServer(): a new server with the fields of the selected template or empty fields. Nothing is saved yet. */
    async function addSmtpServer(name: string, template: ListboxValue): Promise<boolean> {
        if (!(await post(urls.addServer, { name, template }, false))) {
            return false;
        }
        const preset = smtpPresets.find((item) => item.value === template);
        values = {
            ...values,
            smtpServerName: name,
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

        return true;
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
                        <SmtpServerPicker isNew={isNewSmtpServer} newName={values.smtpServerName} activeName={activeSmtpServerName}
                            options={smtpServerOptions} presets={smtpPresets}
                            onswitch={(id) => post(urls.switchServer, { id }, true)} onrename={renameSmtpServer} onadd={addSmtpServer}
                            ondelete={() => post(urls.deleteServer, {}, true)} oncancel={cancelNewSmtpServer} />
                        <SmtpServerFields bind:values presets={smtpPresets} {isDirtyField}>
                            {#snippet password(required: boolean)}
                                <Input id="smtpPassword" type="password" label="Password" autocomplete="new-password"
                                    bind:value={secrets.smtpPassword} oninput={() => onSecretInput('smtpPassword')}
                                    dirty={isDirtySecret('smtpPassword')} {required}
                                    placeholder={savedSecrets.smtpPassword && !touched.smtpPassword ? '••••••••' : ''}
                                    helper="The SMTP password from your provider. It is required when you enter a username." />
                            {/snippet}
                        </SmtpServerFields>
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
