<script module lang="ts">
    export { default as layout } from '@/layouts/GuestLayout.svelte';
</script>

<script lang="ts">
    // auth/register.blade.php, with the root-account variants of the first user. The form posts natively
    // to Fortify's /register, like the Blade view.
    import AuthAlert from '@/components/auth/AuthAlert.svelte';
    import Input from '@/components/ui/Input.svelte';
    import AuthShell from '@/components/auth/AuthShell.svelte';
    import CsrfField from '@/components/auth/CsrfField.svelte';
    import Guidance from '@/components/auth/Guidance.svelte';
    import SessionMessages from '@/components/auth/SessionMessages.svelte';
    import SubmitButton from '@/components/auth/SubmitButton.svelte';

    type Field = 'name' | 'email' | 'password' | 'password_confirmation';

    let {
        errorMessages,
        isFirstUser,
        isRootUserPredefined,
        isRootSetupWindowPending,
        isRootSetupWindowClosed,
        rootSetupMinutes,
        old,
        loginUrl,
        fieldErrors,
        labels,
    }: {
        errorMessages: string[];
        isFirstUser: boolean;
        isRootUserPredefined: boolean;
        isRootSetupWindowPending: boolean;
        isRootSetupWindowClosed: boolean;
        rootSetupMinutes: number;
        old: { name: string; email: string };
        /** route('login') */
        loginUrl: string;
        fieldErrors: Partial<Record<Field, string>>;
        labels: Record<'name' | 'email' | 'password' | 'passwordAgain' | 'alreadyRegistered', string>;
    } = $props();
</script>

<AuthShell title="Coolify" footer={isFirstUser ? undefined : loginLink}
    description={isFirstUser ? 'Create the root account for this instance.' : 'Create your account to get started.'}>
    <div class="flex flex-col gap-4">
        {#if isRootUserPredefined}
            <AuthAlert type="warning">
                <p class="font-medium">Root user not created</p>
                <p class="mt-0.5 text-black/70 dark:text-white/70">Coolify creates the root account from the
                    ROOT_USER_* values in /data/coolify/source/.env, but it rejected them. Read the reason in
                    the logs, then run the installer again with corrected values:</p>
                <code class="mt-2 block font-mono text-xs">docker logs coolify</code>
            </AuthAlert>
        {:else if isRootSetupWindowPending}
            <AuthAlert type="warning">
                <p class="font-medium">Coolify is starting</p>
                <p class="mt-0.5 text-black/70 dark:text-white/70">Coolify has not finished its start-up tasks.
                    Wait a few seconds, then reload this page. If this message stays, run this command on the
                    server:</p>
                <code class="mt-2 block font-mono text-xs">docker restart coolify</code>
            </AuthAlert>
        {:else if isRootSetupWindowClosed}
            <AuthAlert type="warning">
                <p class="font-medium">Setup window closed</p>
                <p class="mt-0.5 text-black/70 dark:text-white/70">You can create the root account only in the
                    first {rootSetupMinutes} minutes after Coolify
                    starts. To open the window again, run this command on the server, then reload this page:</p>
                <code class="mt-2 block font-mono text-xs">docker restart coolify</code>
            </AuthAlert>
        {:else if isFirstUser}
            <AuthAlert type="warning">
                <p class="font-medium">Full instance access</p>
                <p class="mt-0.5 text-black/70 dark:text-white/70">This first account becomes the root user.
                    Create it within {rootSetupMinutes} minutes after
                    Coolify starts.</p>
            </AuthAlert>
        {/if}

        <SessionMessages {errorMessages} />

        {#if !isRootSetupWindowClosed}
            <form action="/register" method="POST" class="flex flex-col gap-4">
                <CsrfField />
                <Input copyable={false} id="name" required type="text" name="name" value={old.name} autofocus
                    autocomplete="name" label={labels.name} error={fieldErrors.name} />
                <Input copyable={false} id="email" required type="email" name="email" value={old.email}
                    autocomplete="email" label={labels.email} error={fieldErrors.email} />
                <Input copyable={false} id="password" required type="password" name="password" autocomplete="new-password"
                    label={labels.password} error={fieldErrors.password} />
                <Input copyable={false} id="password_confirmation" required type="password" name="password_confirmation"
                    autocomplete="new-password" label={labels.passwordAgain} error={fieldErrors.password_confirmation} />

                <Guidance>
                    <p>Use at least 8 characters with uppercase, lowercase, number, and symbol.</p>
                </Guidance>

                <SubmitButton>
                    Create account
                </SubmitButton>
            </form>
        {/if}
    </div>

</AuthShell>

{#snippet loginLink()}
    <span>Already have an account?</span>
    <a href={loginUrl} class="auth-text-link underline">{labels.alreadyRegistered}</a>
{/snippet}
