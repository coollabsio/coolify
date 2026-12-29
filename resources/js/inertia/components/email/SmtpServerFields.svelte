<script lang="ts" module>
    type SmtpSettings = {
        smtpFromName: string | null;
        smtpFromAddress: string | null;
        smtpHost: string | null;
        smtpPort: string | null;
        smtpEncryption: string | null;
        smtpUsername: string | null;
        smtpTimeout: string | null;
        smtpEhloDomain: string | null;
    };
</script>

<script lang="ts" generics="T extends SmtpSettings">
    // livewire/partials/smtp-server-picker.blade.php: the settings of one SMTP server.
    import type { Snippet } from 'svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import type { SmtpPreset } from './SmtpServerPicker.svelte';

    let { values = $bindable(), presets, isDirtyField, canUpdate = true, password }: {
        values: T;
        presets: SmtpPreset[];
        isDirtyField: (key: keyof SmtpSettings) => boolean;
        canUpdate?: boolean;
        /** The password field; its argument tells whether a password is required. */
        password: Snippet<[boolean]>;
    } = $props();
    const fields: SmtpSettings = $derived(values);

    // Same rule as SmtpPresets::requiresLogin(), so the required marks follow the fields while you type.
    const isProviderHost = $derived(presets.some((preset) => preset.host === String(fields.smtpHost ?? '').trim().toLowerCase()));
    const encryptionOptions = [
        { value: 'starttls', label: 'StartTLS' },
        { value: 'tls', label: 'TLS / SSL' },
        { value: 'none', label: 'None' },
    ];
</script>

{#snippet textInput(key: keyof SmtpSettings, options: { label: string; helper?: string; placeholder?: string; required?: boolean; type?: 'text' | 'number' })}
    <Input id={key} type={options.type ?? 'text'} required={options.required ?? false} label={options.label}
        helper={options.helper ?? null} placeholder={options.placeholder ?? null} disabled={!canUpdate}
        bind:value={() => fields[key], (next) => (fields[key] = next === null || next === undefined ? null : String(next))}
        dirty={isDirtyField(key)} />
{/snippet}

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
        <Listbox required id="smtpEncryption" label="Encryption" disabled={!canUpdate} bind:value={fields.smtpEncryption}
            options={encryptionOptions} />
    </div>
</div>

<div class="flex flex-col gap-3 border-t border-neutral-200 pt-4 lg:col-span-3 dark:border-white/[0.08]">
    <h4 class="text-sm font-semibold text-black dark:text-fg">Authentication</h4>
    <div class="grid gap-4 lg:grid-cols-2">
        <Input id="smtpUsername" label="Username" disabled={!canUpdate} required={isProviderHost}
            bind:value={fields.smtpUsername}
            dirty={isDirtyField('smtpUsername')}
            helper="The SMTP username from your provider. Leave it empty only for a relay that does not need a login, for example a local mail server." />
        {@render password(isProviderHost || !!fields.smtpUsername)}
    </div>
</div>

<div class="flex flex-col gap-3 border-t border-neutral-200 pt-4 lg:col-span-3 dark:border-white/[0.08]">
    <h4 class="text-sm font-semibold text-black dark:text-fg">Advanced</h4>
    <div class="grid gap-4 lg:grid-cols-2">
        {@render textInput('smtpTimeout', { label: 'Timeout', helper: 'Maximum delivery time in seconds.', type: 'number' })}
        {@render textInput('smtpEhloDomain', { label: 'EHLO domain', placeholder: 'coolify.example.com', helper: 'Fully qualified domain sent in the SMTP EHLO command. Uses the system default when empty.' })}
    </div>
</div>
