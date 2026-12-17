<script module lang="ts">
    export { default as layout } from '@/layouts/GuestLayout.svelte';
</script>

<script lang="ts">
    // livewire/two-factor-required.blade.php (Livewire\TwoFactorRequired). The forms post natively to the Fortify
    // routes, like the Blade view, so Fortify's redirects and password confirmation work the same.
    import AuthAlert from '@/components/auth/AuthAlert.svelte';
    import AuthShell from '@/components/auth/AuthShell.svelte';
    import CsrfField from '@/components/auth/CsrfField.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import CopyInput from '@/components/ui/CopyInput.svelte';
    import Input from '@/components/ui/Input.svelte';

    let { teamName, recoveryCodes, setup, codeError, teamsWithoutTwoFactor, urls }: {
        teamName: string | null;
        /** The codes after the confirmation (two_factor_confirmed_at is set). */
        recoveryCodes: string[] | null;
        setup: { qrCodeSvg: string; secret: string; url: string } | null;
        codeError: string | null;
        teamsWithoutTwoFactor: { id: number; name: string }[];
        urls: { dashboard: string; switchTeam: string };
    } = $props();

    let showCode = $state(false);
</script>

{#snippet logoutFooter()}
    <span>Not now?</span>
    <form action="/logout" method="POST">
        <CsrfField />
        <button type="submit" class="auth-text-link">Log out</button>
    </form>
{/snippet}

<AuthShell title="Two-factor authentication required" footer={recoveryCodes ? undefined : logoutFooter}
    description={`${teamName ?? 'Your team'} requires two-factor authentication. Configure it to continue.`}>
    <div class="flex flex-col gap-4">
        {#if recoveryCodes}
            <p class="text-sm text-neutral-500 dark:text-fg-dim">
                Two-factor authentication is on. Save these recovery codes in a safe place.
            </p>
            <div
                class="grid gap-2 rounded-lg border border-neutral-200 bg-neutral-50 p-4 font-mono text-xs text-neutral-700 sm:grid-cols-2 dark:border-white/[0.07] dark:bg-white/[0.05] dark:text-fg-dim">
                {#each recoveryCodes as code (code)}
                    <div>{code}</div>
                {/each}
            </div>
            <AppLink href={urls.dashboard} class="button w-full justify-center">Continue</AppLink>
        {:else if setup}
            <div
                class="flex items-center justify-center rounded-[10px] border border-neutral-200 bg-white p-5 dark:border-white/[0.07]">
                <img src={`data:image/svg+xml;charset=utf-8,${encodeURIComponent(setup.qrCodeSvg)}`} alt="Two-factor authentication QR code" />
            </div>
            <p class="text-sm text-neutral-500 dark:text-fg-dim">
                Scan the QR code, then enter the current code from your authenticator.
            </p>
            <form action="/user/confirmed-two-factor-authentication" method="POST" class="flex flex-col gap-4">
                <CsrfField />
                <Input name="code" type="text" inputmode="numeric" pattern="[0-9]*" id="code"
                    label="One-time code" required autofocus />
                {#if codeError}
                    <AuthAlert type="error">{codeError}</AuthAlert>
                {/if}
                <Button class="w-full justify-center" type="submit" isHighlighted>Validate 2FA</Button>
            </form>
            <div>
                <div style:display={showCode ? null : 'none'} class="space-y-2 pb-3">
                    <CopyInput text={setup.secret} />
                    <CopyInput text={setup.url} />
                </div>
                <Button class="w-full justify-center" type="button" onclick={() => (showCode = !showCode)}>
                    <span>{showCode ? 'Hide manual setup' : 'Show manual setup'}</span>
                </Button>
            </div>
        {:else}
            <form action="/user/two-factor-authentication" method="POST">
                <CsrfField />
                <Button class="w-full justify-center" type="submit" isHighlighted>Configure 2FA</Button>
            </form>
        {/if}
        {#if !recoveryCodes && teamsWithoutTwoFactor.length > 0}
            <div class="flex flex-col gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.07]">
                <p class="text-sm text-neutral-500 dark:text-fg-dim">Or switch to a team that does not require 2FA:</p>
                {#each teamsWithoutTwoFactor as team (team.id)}
                    <form action={urls.switchTeam} method="POST">
                        <CsrfField />
                        <input type="hidden" name="team_id" value={team.id}>
                        <Button class="w-full justify-center" type="submit">{team.name}</Button>
                    </form>
                {/each}
            </div>
        {/if}
    </div>
</AuthShell>
