<script module lang="ts">
    export { default as layout } from '@/layouts/GuestLayout.svelte';
</script>

<script lang="ts">
    // auth/confirm-password.blade.php. The form posts natively to Fortify's /user/confirm-password.
    import Input from '@/components/ui/Input.svelte';
    import AuthShell from '@/components/auth/AuthShell.svelte';
    import CsrfField from '@/components/auth/CsrfField.svelte';
    import Guidance from '@/components/auth/Guidance.svelte';
    import PasskeyVerify from '@/components/auth/PasskeyVerify.svelte';
    import SessionMessages from '@/components/auth/SessionMessages.svelte';
    import SubmitButton from '@/components/auth/SubmitButton.svelte';

    let { status, errorMessages, canConfirmWithPasskey, passkeyRoutes, labels }: {
        status: string | null;
        errorMessages: string[];
        canConfirmWithPasskey: boolean;
        passkeyRoutes: { options: string; submit: string };
        labels: Record<'password' | 'confirmPassword', string>;
    } = $props();
</script>

<AuthShell title="Coolify" description="Confirm your password to continue to this secure area.">
    <div class="flex flex-col gap-4">
        <SessionMessages {status} {errorMessages} />

        <Guidance>
            <p>This is a secure area. Please confirm your password before continuing.</p>
        </Guidance>

        <form action="/user/confirm-password" method="POST" class="flex flex-col gap-4">
            <CsrfField />
            <Input copyable={false} required type="password" name="password" autocomplete="current-password" autofocus
                label={labels.password} />
            <SubmitButton>
                {labels.confirmPassword}
            </SubmitButton>
        </form>

        {#if canConfirmWithPasskey}
            <PasskeyVerify routes={passkeyRoutes} label="Confirm with a passkey" />
        {/if}
    </div>
</AuthShell>
