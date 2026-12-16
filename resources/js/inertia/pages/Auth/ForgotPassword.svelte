<script module lang="ts">
    export { default as layout } from '@/layouts/GuestLayout.svelte';
</script>

<script lang="ts">
    // auth/forgot-password.blade.php. The form posts natively to Fortify's /forgot-password.
    import AuthAlert from '@/components/auth/AuthAlert.svelte';
    import Input from '@/components/ui/Input.svelte';
    import AuthShell from '@/components/auth/AuthShell.svelte';
    import CsrfField from '@/components/auth/CsrfField.svelte';
    import SessionMessages from '@/components/auth/SessionMessages.svelte';
    import SubmitButton from '@/components/auth/SubmitButton.svelte';

    let { status, errorMessages, transactionalEmails, docsUrl, labels }: {
        status: string | null;
        errorMessages: string[];
        transactionalEmails: boolean;
        docsUrl: string;
        labels: Record<'email' | 'sendEmail', string>;
    } = $props();
</script>

<AuthShell title="Coolify" description="Enter your account email and we’ll send you a secure reset link.">
    <div class="flex flex-col gap-4">
        <SessionMessages {status} {errorMessages} />

        {#if transactionalEmails}
            <form action="/forgot-password" method="POST" class="flex flex-col gap-4">
                <CsrfField />
                <Input copyable={false} required type="email" name="email" autocomplete="email" autofocus label={labels.email} />
                <SubmitButton>
                    {labels.sendEmail}
                </SubmitButton>
            </form>
        {:else}
            <AuthAlert type="warning">
                <p class="font-medium">Transactional email is not configured</p>
                <p class="mt-0.5 text-black/70 dark:text-white/70">
                    Configure email delivery or follow the
                    <a class="font-medium underline underline-offset-2" target="_blank" rel="noopener noreferrer"
                        href={docsUrl}>manual reset guide</a>.
                </p>
            </AuthAlert>
        {/if}
    </div>

    {#snippet footer()}
        <span>Remember your password?</span>
        <a href="/login" class="auth-text-link">Back to login</a>
    {/snippet}
</AuthShell>
