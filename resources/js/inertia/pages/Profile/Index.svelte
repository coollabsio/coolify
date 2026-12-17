<script lang="ts">
    // livewire/profile/index.blade.php with livewire/profile/passkeys.blade.php (App\Http\Controllers\Web\Profile\ProfileController).
    import { keepSvelteUi } from '@/lib/shell.svelte';
    import { router } from '@inertiajs/svelte';
    import type { Page, RequestPayload } from '@inertiajs/core';
    import { onDestroy, tick } from 'svelte';
    import '../../../passkeys.js';
    import { squareAvatar } from '@/components/profile/avatar';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import CopyInput from '@/components/ui/CopyInput.svelte';
    import DangerZone from '@/components/ui/DangerZone.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { submitConfirmation, type ConfirmationPayload, type ConfirmationResult } from '@/lib/confirmation';
    import { trapFocus } from '@/lib/focusTrap';
    import { portal } from '@/lib/portal';
    import { toast, type FlashToast } from '@/lib/toast';

    type Passkey = { id: number; name: string; authenticator: string; added: string; lastUsed: string | null };
    type Props = {
        profile: { name: string; email: string; avatarUrl: string | null; initial: string };
        usesSso: boolean;
        ssoProviderLabel: string | null;
        emailChange: { pendingEmail: string | null; showVerification: boolean; expiryMinutes: number } | null;
        twoFactor: {
            confirmed: boolean;
            setup: { qrCodeSvg: string; secret: string; url: string; confirmUrl: string } | null;
            recoveryCodes: string[] | null;
        };
        passkeys: { available: boolean; showForm: boolean; addUrl: string; items: Passkey[] } | null;
        accountDeletion: { blockers: string[]; actions: string[] };
        apiTokensUrl: string;
        hasSessionErrors: boolean;
        errors?: Record<string, string>;
    };

    let { profile, usesSso, ssoProviderLabel, emailChange, twoFactor, passkeys, accountDeletion, apiTokensUrl, hasSessionErrors, errors = {} }: Props = $props();

    // The Livewire properties of the component. wire:dirty (the unsaved bar and the field markers) compares them
    // with the values of the last request, so every request of the page takes over the current values.
    const emptyFields = () => ({ current_password: '', new_password: '', new_password_confirmation: '', new_email: '', email_verification_code: '' });
    // svelte-ignore state_referenced_locally
    let form = $state({ ...emptyFields(), name: profile.name, new_email: emailChange?.showVerification ? (emailChange.pendingEmail ?? '') : '' });
    let synced = $state({ ...form });
    type Field = keyof typeof form;
    const isDirty = (field: Field): boolean => form[field] !== synced[field];
    const dirty = $derived((Object.keys(form) as Field[]).some(isDirty));
    // wire:loading.attr="disabled" of x-forms.input: the fields are disabled while a request runs.
    let busy = $state(false);

    function send(method: 'post' | 'put' | 'patch' | 'delete', url: string, data: RequestPayload = {}, options: { onSuccess?: (page: Page) => void; forceFormData?: boolean; onFinish?: () => void } = {}): void {
        busy = true;
        synced = { ...form };
        const visit = { preserveScroll: true, preserveState: true, forceFormData: options.forceFormData, onSuccess: options.onSuccess, onFinish: () => { busy = false; options.onFinish?.(); } };
        if (method === 'delete') {
            router.delete(url, { ...visit, data });
        } else {
            router[method](url, data, visit);
        }
    }

    // ---- Flash: the extra toasts, the reload after a password change, and the close of the email dialog.
    const removeFlashListener = router.on('flash', (event) => {
        const flash = event.detail.flash as { moreToasts?: FlashToast[]; reloadWindow?: boolean; closeEmailDialog?: boolean };
        for (const extra of flash.moreToasts ?? []) {
            toast(extra.type ?? 'success', extra.title, extra.description ?? '');
        }
        if (flash.closeEmailDialog) {
            emailModalOpen = false;
        }
        if (flash.reloadWindow) {
            window.location.reload();
        }
    });
    onDestroy(removeFlashListener);

    // ---- Profile details
    function submit(): void {
        send('post', '/profile', { name: form.name });
    }

    let avatarInput = $state<HTMLInputElement>();
    let preview = $state<string | null>(null);
    let processing = $state(false);
    let uploadError = $state<string | null>(null);

    async function prepareAvatar(event: Event & { currentTarget: HTMLInputElement }): Promise<void> {
        const file = event.currentTarget.files?.[0];
        if (!file) {
            return;
        }
        processing = true;
        uploadError = null;
        let compressed: File;
        try {
            compressed = await squareAvatar(file, 'avatar.jpg');
        } catch {
            processing = false;
            uploadError = 'The image could not be processed in this browser.';
            return;
        }
        const previewUrl = URL.createObjectURL(compressed);
        let uploaded = false;
        router.post('/profile/avatar', { avatar: compressed }, {
            forceFormData: true,
            preserveScroll: true,
            preserveState: true,
            onSuccess: (page) => {
                uploaded = (page as Page & { flash?: { toast?: FlashToast } }).flash?.toast?.type === 'success';
            },
            onError: () => (uploadError = 'The image could not be uploaded.'),
            onNetworkError: () => {
                uploadError = 'The image could not be uploaded.';
            },
            onFinish: () => {
                processing = false;
                if (uploaded) {
                    if (preview) {
                        URL.revokeObjectURL(preview);
                    }
                    preview = previewUrl;
                } else {
                    URL.revokeObjectURL(previewUrl);
                }
            },
        });
    }

    function removeAvatar(): void {
        send('delete', '/profile/avatar', {}, {
            onSuccess: () => {
                if (preview) {
                    URL.revokeObjectURL(preview);
                }
                preview = null;
            },
        });
    }
    onDestroy(() => preview && URL.revokeObjectURL(preview));

    // ---- Email dialog (x-teleport + x-trap.inert.noscroll, no transition)
    // svelte-ignore state_referenced_locally
    let emailModalOpen = $state(emailChange?.showVerification ?? false);
    const showVerification = $derived(emailChange?.showVerification ?? false);
    let emailPanel = $state<HTMLElement>();
    let newEmailInput = $state<HTMLInputElement>();
    const emailTitleId = $props.id();

    async function openEmailModal(): Promise<void> {
        emailModalOpen = true;
        await tick();
        newEmailInput?.focus();
    }

    $effect(() => {
        if (emailModalOpen && emailPanel) {
            const release = trapFocus(emailPanel);
            // Alpine's trap keeps the focus that $nextTick gave the field; lib/focusTrap focuses the first
            // tabbable element after 15 ms, so the field takes the focus back after it.
            const timer = window.setTimeout(() => newEmailInput?.focus(), 20);
            return () => {
                window.clearTimeout(timer);
                release();
            };
        }
    });

    function closeEmailModal(): void {
        if (showVerification) {
            send('delete', '/profile/email', {}, { onFinish: () => (emailModalOpen = false) });
        } else {
            emailModalOpen = false;
        }
    }

    function requestEmailChange(): void {
        send('post', '/profile/email', { new_email: form.new_email });
    }

    function verifyEmailChange(): void {
        send('post', '/profile/email/verify', { email_verification_code: form.email_verification_code });
    }

    function resendVerificationCode(): void {
        send('post', '/profile/email/resend');
    }

    // The server state after an email step: Livewire resets new_email and the code when the dialog closes.
    // svelte-ignore state_referenced_locally
    let lastShowVerification = $state(showVerification);
    $effect.pre(() => {
        const current = showVerification;
        if (current !== lastShowVerification) {
            if (!current) {
                form.new_email = '';
                form.email_verification_code = '';
                synced.new_email = '';
                synced.email_verification_code = '';
            } else {
                // requestEmailChange() lowercases the address.
                form.new_email = form.new_email.toLowerCase();
                synced.new_email = form.new_email;
            }
            lastShowVerification = current;
        }
    });

    // ---- Password
    function resetPassword(): void {
        send('put', '/profile/password', {
            current_password: form.current_password,
            new_password: form.new_password,
            new_password_confirmation: form.new_password_confirmation,
        });
    }

    // ---- Two-factor authentication
    let twoFactorCode = $state('');
    let showCode = $state(false);
    let codeForm = $state<HTMLFormElement>();
    $effect(() => {
        if (twoFactor.setup && codeForm) {
            void tick().then(() => codeForm?.querySelector<HTMLInputElement>('input[name=code]')?.focus());
        }
    });

    function changeTwoFactor(change: 'enable' | 'disable' | 'recovery-codes'): (payload: ConfirmationPayload) => Promise<ConfirmationResult> {
        return (payload) => submitConfirmation(`/profile/two-factor/${change}`, payload);
    }

    function confirmTwoFactor(event: SubmitEvent): void {
        event.preventDefault();
        if (!twoFactor.setup) {
            return;
        }
        // The Fortify route answers with a redirect back and the flashed status (or the errors of the
        // confirmTwoFactorAuthentication bag, which show the "Profile update failed" callout).
        router.post(twoFactor.setup.confirmUrl, { code: twoFactorCode }, { preserveScroll: true });
    }

    // ---- Passkeys
    type PasskeysApi = { isSupported(): boolean; register(options: { name: string }): Promise<unknown> };
    const passkeysApi = (): PasskeysApi | undefined => (window as unknown as { Passkeys?: PasskeysApi }).Passkeys;
    const deviceName = (): string => (window as unknown as { passkeyDeviceName?: () => string }).passkeyDeviceName?.() ?? '';

    // svelte-ignore state_referenced_locally
    let showPasskeyForm = $state(passkeys?.showForm ?? false);
    let passkeyName = $state(deviceName());
    let registering = $state(false);
    let passkeyError = $state<string | null>(null);

    async function registerPasskey(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        registering = true;
        passkeyError = null;
        try {
            const api = passkeysApi();
            if (!api?.isSupported()) {
                throw new Error('This browser does not support passkeys.');
            }
            await api.register({ name: passkeyName });
            await new Promise<void>((resolve) => router.post('/profile/passkeys/registered', {}, { preserveScroll: true, preserveState: true, onFinish: () => resolve() }));
            showPasskeyForm = false;
        } catch (error) {
            if ((error as Error).name !== 'UserCancelledError') {
                passkeyError = (error as Error).message;
            }
        } finally {
            registering = false;
        }
    }

    let editingPasskey = $state<number | null>(null);
    let editedName = $state('');

    function toggleRename(passkey: Passkey): void {
        editingPasskey = editingPasskey === passkey.id ? null : passkey.id;
        editedName = passkey.name;
    }

    function renamePasskey(event: SubmitEvent, passkey: Passkey): void {
        event.preventDefault();
        send('patch', `/profile/passkeys/${passkey.id}`, { name: editedName }, { onSuccess: () => (editingPasskey = null) });
    }

    // ---- Account deletion: a full page load of the login page after the logout, like $this->redirect(route('login')).
    async function deleteAccount(payload: ConfirmationPayload): Promise<ConfirmationResult> {
        const response = await fetch('/profile', {
            method: 'DELETE',
            credentials: 'same-origin',
            headers: {
                Accept: 'application/json',
                'Content-Type': 'application/json',
                'X-Requested-With': 'XMLHttpRequest',
                'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '',
            },
            body: JSON.stringify({ password: payload.password, selectedActions: payload.selectedActions }),
        });
        const body = (await response.json().catch(() => ({}))) as { redirect?: string; message?: string; errors?: Record<string, string[]> };
        if (response.status === 422 && body.errors?.password?.[0]) {
            return body.errors.password[0];
        }
        if (!response.ok || !body.redirect) {
            // handleError(): an error toast, and the dialog opens again.
            toast('error', 'Error', body.message ?? 'Something went wrong.');
            throw new Error(`Account deletion failed with status ${response.status}.`);
        }
        window.location.assign(keepSvelteUi(body.redirect));
        return true;
    }
</script>

<div class="mt-8 flex w-full max-w-none flex-col gap-6 lg:mt-3">
    <form onsubmit={(event) => { event.preventDefault(); submit(); }}>
        <UnsavedBar {dirty} saving={busy} onsave={submit} />
        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Profile details</h2>
                    <p>Your avatar, display name, and verified sign-in address.</p>
                </div>
            </div>
            <div class="application-settings-section-body grid gap-4 sm:grid-cols-2">
                <div class="sm:col-span-2">
                    <div class="mb-2 text-sm font-medium leading-4">Avatar</div>
                    <div class="flex items-center gap-4">
                        <div class="flex size-16 shrink-0 items-center justify-center overflow-hidden rounded-xl bg-neutral-200 text-2xl font-semibold text-neutral-700 dark:bg-white/[0.1] dark:text-fg">
                            {#if preview}
                                <!-- svelte-ignore a11y_img_redundant_alt -->
                                <img src={preview} alt="Profile picture preview" class="h-full w-full object-cover">
                            {:else if profile.avatarUrl}
                                <img src={profile.avatarUrl} alt={profile.name} class="h-full w-full object-cover">
                            {:else}
                                <span>{profile.initial}</span>
                            {/if}
                        </div>
                        <div class="flex min-w-0 flex-1 flex-col gap-2">
                            <div class="flex flex-wrap gap-2">
                                <input bind:this={avatarInput} type="file" onchange={prepareAvatar} accept="image/jpeg,image/png,image/webp" class="hidden">
                                <Button onclick={() => avatarInput?.click()} disabled={processing}>
                                    <span>{processing ? 'Uploading…' : 'Browse…'}</span>
                                </Button>
                                {#if profile.avatarUrl}
                                    <Button onclick={removeAvatar} disabled={processing} isError>Remove</Button>
                                {/if}
                            </div>
                            <p class="text-xs text-neutral-500 dark:text-fg-dim">JPG, PNG, or WebP. Shown in the user menu and team member lists.</p>
                            {#if uploadError}
                                <p class="text-xs text-red-500">{uploadError}</p>
                            {/if}
                        </div>
                    </div>
                </div>
                <Input id="name" label="Name" required bind:value={form.name} dirty={isDirty('name')} disabled={busy} />
                <div class="flex items-end gap-2">
                    <Input id="email" label="Email" readonly value={profile.email} disabled={busy} />
                    <Button onclick={openEmailModal} disabled={emailModalOpen || usesSso}>
                        Change
                    </Button>
                </div>
            </div>
        </section>
    </form>

    {#if usesSso}
        <Callout type="info" title="Email managed by SSO">
            Signed in with SSO {#if ssoProviderLabel} ({ssoProviderLabel}) {/if}. Email is managed by your SSO provider.
        </Callout>
    {/if}

    {#if !usesSso && emailModalOpen}
        <div use:portal class="fixed inset-0 z-99 flex h-screen w-screen items-center justify-center p-4">
            <div class="absolute inset-0 h-full w-full bg-black/55 backdrop-blur-[3px]"></div>
            <div bind:this={emailPanel} role="dialog" aria-modal="true" aria-labelledby="{emailTitleId}-email-title"
                class="application-settings-form application-settings-section relative w-full max-w-xl overflow-hidden"
                style="box-shadow: 0 0 0 1px var(--coollabs-hairline), var(--shadow-modal)">
                <header>
                    <div>
                        <h3 id="{emailTitleId}-email-title">{showVerification ? 'Verify new email' : 'Change email'}</h3>
                        <p class="mt-1 text-xs text-neutral-500 dark:text-fg-dim">
                            {#if showVerification}
                                Code sent to {form.new_email || emailChange?.pendingEmail}.
                            {:else}
                                A six-digit verification code will be sent to the new address.
                            {/if}
                        </p>
                    </div>
                    <button type="button" onclick={closeEmailModal} class="icon-button shrink-0" aria-label="Close">
                        <Reicon name="x" class="size-4" />
                    </button>
                </header>

                {#if showVerification}
                    <form onsubmit={(event) => { event.preventDefault(); verifyEmailChange(); }} class="application-settings-section-body space-y-4">
                        <Input id="email_verification_code" label="Verification code" required inputmode="numeric" maxlength={6}
                            bind:value={form.email_verification_code} dirty={isDirty('email_verification_code')} disabled={busy} />
                        <p class="text-xs text-neutral-500 dark:text-fg-dim">
                            The code expires after
                            {emailChange?.expiryMinutes} minutes.
                        </p>
                        <div class="flex justify-end gap-2">
                            <Button onclick={resendVerificationCode}>Resend code</Button>
                            <Button type="submit" isHighlighted>Verify email</Button>
                        </div>
                    </form>
                {:else}
                    <form onsubmit={(event) => { event.preventDefault(); requestEmailChange(); }} class="application-settings-section-body space-y-4">
                        <Input id="new_email" label="New email address" required type="email" bind:input={newEmailInput}
                            bind:value={form.new_email} dirty={isDirty('new_email')} disabled={busy} />
                        <div class="flex justify-end">
                            <Button type="submit" isHighlighted>Send code</Button>
                        </div>
                    </form>
                {/if}
            </div>
        </div>
    {/if}

    <form onsubmit={(event) => { event.preventDefault(); resetPassword(); }}>
        <section class="application-settings-section">
            <div class="application-settings-section-header">
                <div>
                    <h2>Password</h2>
                    <p>Changing your password signs out every active session. Your API tokens keep working, so check
                        them on the <AppLink class="underline" href={apiTokensUrl}>API
                            tokens</AppLink> page and revoke the ones that you do not know.</p>
                </div>
                <Button type="submit">Change password</Button>
            </div>
            <div class="application-settings-section-body grid gap-4 sm:grid-cols-2">
                <Input class="sm:col-span-2" id="current_password" label="Current password" required type="password" copyable={false}
                    bind:value={form.current_password} dirty={isDirty('current_password')} disabled={busy} />
                <Input id="new_password" label="New password" required type="password" copyable={false}
                    bind:value={form.new_password} dirty={isDirty('new_password')} disabled={busy} />
                <Input id="new_password_confirmation" label="Confirm new password" required type="password" copyable={false}
                    bind:value={form.new_password_confirmation} dirty={isDirty('new_password_confirmation')} disabled={busy} />
            </div>
        </section>
    </form>

    <section class="application-settings-section">
        <div class="application-settings-section-header">
            <div>
                <h2>Two-factor authentication</h2>
                <p>Add a time-based one-time password to protect your account.</p>
            </div>
            {#if twoFactor.confirmed}
                <StatusBadge status="Enabled" type="success" />
            {:else if !twoFactor.setup}
                <ModalConfirmation title="Configure two-factor authentication?" buttonTitle="Configure 2FA"
                    confirmWithText={false} alwaysConfirmPassword onsubmit={changeTwoFactor('enable')}
                    actions={['Create a secret for your authenticator app. Two-factor authentication starts after you validate a code.']} />
            {/if}
        </div>
        <div class="application-settings-section-body">
            {#if twoFactor.setup}
                <div class="grid gap-6 lg:grid-cols-[320px_minmax(0,1fr)]">
                    <div class="flex aspect-square items-center justify-center rounded-[10px] border border-neutral-200 bg-white p-5 dark:border-white/[0.07]">
                        {@html twoFactor.setup.qrCodeSvg}
                    </div>
                    <div class="space-y-4">
                        <div>
                            <h3 class="text-sm font-semibold text-black dark:text-fg">Finish setup</h3>
                            <p class="mt-1 text-sm text-neutral-500 dark:text-fg-dim">
                                Scan the QR code, then enter the current code from your authenticator.
                            </p>
                        </div>
                        <form bind:this={codeForm} onsubmit={confirmTwoFactor} class="flex items-end gap-2">
                            <Input name="code" id="code" inputmode="numeric" pattern="[0-9]*" label="One-time code" required bind:value={twoFactorCode} />
                            <Button type="submit">Validate 2FA</Button>
                        </form>
                        <div>
                            {#if showCode}
                                <div class="space-y-2 pb-3">
                                    <CopyInput label="Setup key" text={twoFactor.setup.secret} />
                                    <CopyInput label="Setup URL" text={twoFactor.setup.url} />
                                </div>
                            {/if}
                            <Button onclick={() => (showCode = !showCode)}>
                                <span>{showCode ? 'Hide manual setup' : 'Show manual setup'}</span>
                            </Button>
                        </div>
                    </div>
                </div>
            {:else if twoFactor.confirmed}
                <div class="flex flex-col gap-4">
                    <div class="flex flex-wrap items-center justify-end gap-2">
                        <ModalConfirmation title="Regenerate recovery codes?" buttonTitle="Regenerate recovery codes"
                            confirmWithText={false} alwaysConfirmPassword onsubmit={changeTwoFactor('recovery-codes')}
                            actions={['Replace your recovery codes. The old codes stop working.']} />
                        <ModalConfirmation title="Disable two-factor authentication?" buttonTitle="Disable 2FA"
                            isErrorButton confirmWithText={false} alwaysConfirmPassword onsubmit={changeTwoFactor('disable')}
                            actions={['Remove the authenticator secret and the recovery codes. Sign-in no longer asks for a one-time code.']} />
                    </div>
                    {#if twoFactor.recoveryCodes}
                        <ul aria-label="Recovery codes"
                            class="grid gap-2 rounded-lg border border-neutral-200 bg-neutral-50 p-4 font-mono text-xs text-neutral-700 sm:grid-cols-2 dark:border-white/[0.07] dark:bg-white/[0.05] dark:text-fg-dim">
                            {#each twoFactor.recoveryCodes as code (code)}
                                <li>{code}</li>
                            {/each}
                        </ul>
                    {/if}
                </div>
            {:else}
                <Empty size="sm" title="Two-factor authentication is off"
                    description="Configure an authenticator app to add another sign-in check."
                    iconName="keys" />
            {/if}
        </div>
    </section>

    <div>
        {#if passkeys}
            <section class="application-settings-section">
                <div class="application-settings-section-header">
                    <div>
                        <h2>Passkeys</h2>
                        <p>Sign in with your fingerprint, face, or a security key. A passkey sign-in skips two-factor authentication.</p>
                    </div>
                    {#if passkeys.available && !showPasskeyForm}
                        <!-- ?ui=svelte: the password confirmation in between posts natively, and the route keeps the stack
                             in its redirect back to this page (routes/web.php profile.passkeys.confirm). -->
                        <a class="button" href={passkeys.addUrl} onclick={(event) => { event.preventDefault(); router.visit(`${passkeys!.addUrl}?ui=svelte`); }}>Add passkey</a>
                    {/if}
                </div>
                <div class="application-settings-section-body flex flex-col gap-4">
                    {#if !passkeys.available}
                        <Callout type="info" title="Passkeys are not available on this address">
                            Passkeys need HTTPS on the instance domain, or <code>localhost</code>. An IP address does not work.
                        </Callout>
                    {/if}

                    {#if passkeys.available && showPasskeyForm}
                        <form class="flex flex-col gap-2" onsubmit={registerPasskey}>
                            <div class="flex items-end gap-2">
                                <Input bind:value={passkeyName} label="Passkey name" required maxlength={255} />
                                <Button type="submit" isHighlighted disabled={registering}>Create passkey</Button>
                                <Button onclick={() => (showPasskeyForm = false)}>Cancel</Button>
                            </div>
                            {#if passkeyError}
                                <p class="text-sm text-error">{passkeyError}</p>
                            {/if}
                        </form>
                    {/if}

                    {#each passkeys.items as passkey (passkey.id)}
                        <div class="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-neutral-200 p-3 dark:border-white/[0.07]">
                            <div class="min-w-0">
                                {#if editingPasskey === passkey.id}
                                    <form class="flex items-end gap-2" onsubmit={(event) => renamePasskey(event, passkey)}>
                                        <Input bind:value={editedName} required maxlength={255} ariaLabel="Passkey name" />
                                        <Button type="submit">Save</Button>
                                    </form>
                                {:else}
                                    <div class="text-sm font-semibold text-black dark:text-fg">{passkey.name}</div>
                                {/if}
                                <p class="mt-1 text-xs text-neutral-500 dark:text-fg-dim">
                                    {passkey.authenticator}
                                    · Added {passkey.added}
                                    · {passkey.lastUsed ? `Last used ${passkey.lastUsed}` : 'Not used yet'}
                                </p>
                            </div>
                            <div class="flex items-center gap-2">
                                <Button onclick={() => toggleRename(passkey)}>
                                    <span>{editingPasskey === passkey.id ? 'Cancel' : 'Rename'}</span>
                                </Button>
                                {#key `${passkey.id}-${passkey.name}`}
                                    <div>
                                        <ModalConfirmation title="Delete passkey?" buttonTitle="Delete" isErrorButton
                                            onsubmit={(payload) => submitConfirmation(`/profile/passkeys/${passkey.id}`, payload, { method: 'DELETE', only: ['passkeys'] })}
                                            actions={['You cannot sign in with this passkey after it is deleted.']}
                                            confirmationText={passkey.name}
                                            confirmationLabel="Enter the passkey name to confirm"
                                            shortConfirmationLabel="Passkey name" step3ButtonText="Delete passkey" />
                                    </div>
                                {/key}
                            </div>
                        </div>
                    {:else}
                        {#if passkeys.available && !showPasskeyForm}
                            <Empty size="sm" title="No passkeys"
                                description="Add a passkey to sign in without your password."
                                iconName="keys" />
                        {/if}
                    {/each}

                    {#if errors.passkeyName}
                        <p class="text-sm text-error">{errors.passkeyName}</p>
                    {/if}
                </div>
            </section>
        {/if}
    </div>

    <section class="application-settings-section">
        <div class="application-settings-section-header">
            <div>
                <h2>Danger zone</h2>
                <p>Destructive actions for your account cannot be undone.</p>
            </div>
        </div>
        <div class="application-settings-section-body">
            <DangerZone title="Delete account">
                {#if accountDeletion.blockers.length === 0}
                    <p>
                        Permanently delete your account from Coolify. This action cannot be undone.
                    </p>
                    <ul class="space-y-1 text-xs">
                        <li>• Teams where you are the only member are deleted.</li>
                        <li>• You are removed from all other teams.</li>
                        <li>• Your API tokens and sessions are revoked.</li>
                    </ul>
                {:else}
                    <p>Before you can delete your account:</p>
                    <ul class="space-y-1">
                        {#each accountDeletion.blockers as blocker (blocker)}
                            <li>• {blocker}</li>
                        {/each}
                    </ul>
                {/if}
                {#snippet action()}
                    {#if accountDeletion.blockers.length === 0}
                        <ModalConfirmation title="Confirm Account Deletion?" buttonTitle="Delete account"
                            isErrorButton onsubmit={deleteAccount}
                            actions={accountDeletion.actions}
                            confirmationText={profile.email}
                            confirmationLabel="Enter your email address to confirm permanent deletion"
                            shortConfirmationLabel="Email" step3ButtonText="Permanently Delete" />
                    {:else}
                        <Button isError disabled tooltip="Resolve the requirements shown before deleting your account.">
                            Delete account
                        </Button>
                    {/if}
                {/snippet}
            </DangerZone>
        </div>
    </section>

    {#if hasSessionErrors}
        <Callout type="danger" title="Profile update failed">
            Something went wrong. Please review the fields and try again.
        </Callout>
    {/if}
</div>
