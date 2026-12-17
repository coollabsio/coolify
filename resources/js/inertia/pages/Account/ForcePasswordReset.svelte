<script module lang="ts">
    export { default as layout } from '@/layouts/GuestLayout.svelte';
</script>

<script lang="ts">
    // livewire/force-password-reset.blade.php (Livewire\ForcePasswordReset).
    import { router } from '@inertiajs/svelte';
    import AuthShell from '@/components/auth/AuthShell.svelte';
    import CsrfField from '@/components/auth/CsrfField.svelte';
    import Guidance from '@/components/auth/Guidance.svelte';
    import SubmitButton from '@/components/auth/SubmitButton.svelte';
    import Input from '@/components/ui/Input.svelte';

    let { email, url }: { email: string; url: string } = $props();

    let password = $state('');
    let passwordConfirmation = $state('');
    let submitting = $state(false);

    function submit(event: SubmitEvent): void {
        event.preventDefault();
        submitting = true;
        router.post(url, { password, password_confirmation: passwordConfirmation }, {
            preserveState: true,
            onFinish: () => (submitting = false),
        });
    }
</script>

<AuthShell title="Set a new password"
    description="Your password must be updated before you can continue to the dashboard.">
    <form class="flex flex-col gap-4" onsubmit={submit}>
        <Input id="email" type="email" readonly label="Email" value={email} />
        <Input id="password" type="password" copyable={false} autocomplete="new-password" autofocus label="New password"
            required bind:value={password} />
        <Input id="password_confirmation" type="password" copyable={false} autocomplete="new-password"
            label="Confirm new password" required bind:value={passwordConfirmation} />

        <Guidance>
            <p>Use at least 8 characters with uppercase, lowercase, number, and symbol.</p>
        </Guidance>

        <SubmitButton disabled={submitting}>
            Reset password
        </SubmitButton>
    </form>
    {#snippet footer()}
        <span>Not your account?</span>
        <form action="/logout" method="POST">
            <CsrfField />
            <button type="submit" class="auth-text-link">Log out</button>
        </form>
    {/snippet}
</AuthShell>
