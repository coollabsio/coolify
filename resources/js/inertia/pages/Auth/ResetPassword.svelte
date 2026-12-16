<script module lang="ts">
    export { default as layout } from '@/layouts/GuestLayout.svelte';
</script>

<script lang="ts">
    // auth/reset-password.blade.php. The form posts natively to Fortify's /reset-password.
    import Input from '@/components/ui/Input.svelte';
    import AuthShell from '@/components/auth/AuthShell.svelte';
    import CsrfField from '@/components/auth/CsrfField.svelte';
    import Guidance from '@/components/auth/Guidance.svelte';
    import SessionMessages from '@/components/auth/SessionMessages.svelte';
    import SubmitButton from '@/components/auth/SubmitButton.svelte';

    let { status, errorMessages, token, email, fieldErrors, labels }: {
        status: string | null;
        errorMessages: string[];
        /** The {token} of the reset link. */
        token: string;
        /** The ?email= of the reset link. */
        email: string;
        fieldErrors: Partial<Record<'password' | 'password_confirmation', string>>;
        labels: Record<'password' | 'passwordAgain' | 'resetPassword', string>;
    } = $props();
</script>

<AuthShell title={labels.resetPassword} description="Choose a strong new password for your Coolify account.">
    <div class="flex flex-col gap-4">
        <SessionMessages {status} {errorMessages} />

        <form action="/reset-password" method="POST" class="flex flex-col gap-4">
            <CsrfField />
            <input hidden id="token" name="token" value={token}>
            <input hidden value={email} type="email" name="email" />
            <Input copyable={false} required type="password" id="password" name="password" autocomplete="new-password"
                autofocus label={labels.password} error={fieldErrors.password} />
            <Input copyable={false} required type="password" id="password_confirmation" name="password_confirmation"
                autocomplete="new-password" label={labels.passwordAgain} error={fieldErrors.password_confirmation} />

            <Guidance>
                <p>Use at least 8 characters with uppercase, lowercase, number, and symbol.</p>
            </Guidance>

            <SubmitButton>
                {labels.resetPassword}
            </SubmitButton>
        </form>
    </div>

    {#snippet footer()}
        <span>Remember your password?</span>
        <a href="/login" class="auth-text-link">Back to login</a>
    {/snippet}
</AuthShell>
