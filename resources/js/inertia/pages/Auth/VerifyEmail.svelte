<script module lang="ts">
    export { default as layout } from '@/layouts/GuestLayout.svelte';
</script>

<script lang="ts">
    // auth/verify-email.blade.php with livewire/verify-email.blade.php. The button posts to /verify
    // (Controller::resendVerificationEmail), which answers with a toast.
    import AuthShell from '@/components/auth/AuthShell.svelte';
    import Guidance from '@/components/auth/Guidance.svelte';
    import Button from '@/components/ui/Button.svelte';
    import { sendJson, showAnswer } from '@/lib/http';

    let sending = $state(false);

    async function resend(): Promise<void> {
        sending = true;
        const answer = await sendJson('/verify', { method: 'POST' });
        sending = false;
        showAnswer(answer);
    }
</script>

<AuthShell title="Coolify" description="Verify your email address to activate your account.">
    <div class="flex flex-col gap-4">
        <Guidance icon="mail">
            <p>We sent a verification link to your email address. Open it to continue to Coolify.</p>
        </Guidance>

        <div>
            <Button isHighlighted class="w-full justify-center" onclick={resend} loading={sending}>
                Resend verification email
            </Button>
        </div>
    </div>

    {#snippet footer()}
        <span class="text-center">
            <span class="block sm:inline">Didn’t receive the email?</span>
            <span class="block sm:ml-1 sm:inline">Check your spam folder or resend it.</span>
        </span>
    {/snippet}
</AuthShell>
