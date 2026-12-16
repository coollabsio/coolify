<script module lang="ts">
    export { default as layout } from '@/layouts/GuestLayout.svelte';
</script>

<script lang="ts">
    // auth/login.blade.php. The form posts natively to Fortify's /login, like the Blade view.
    import { show } from '@/components/auth/show';
    import AuthShell from '@/components/auth/AuthShell.svelte';
    import Input from '@/components/ui/Input.svelte';
    import CsrfField from '@/components/auth/CsrfField.svelte';
    import PasskeyVerify from '@/components/auth/PasskeyVerify.svelte';
    import SessionMessages from '@/components/auth/SessionMessages.svelte';
    import SubmitButton from '@/components/auth/SubmitButton.svelte';

    type OauthProvider = { redirectUrl: string; iconUrl: string | null; label: string };

    let {
        status,
        error,
        errorMessages,
        isRegistrationEnabled,
        canRegisterWithOauth,
        oauthProviders,
        passkeysAvailable,
        passkeyRoutes,
        transactionalEmails,
        defaults,
        labels,
    }: {
        status: string | null;
        error: string | null;
        errorMessages: string[];
        isRegistrationEnabled: boolean;
        canRegisterWithOauth: boolean;
        oauthProviders: OauthProvider[];
        passkeysAvailable: boolean;
        passkeyRoutes: { options: string; submit: string };
        transactionalEmails: boolean;
        defaults: { email: string; password: string } | null;
        labels: Record<'email' | 'password' | 'forgotPassword' | 'forgotPasswordDisabled' | 'login' | 'registerNow' | 'registerWithOauth' | 'registrationDisabled', string>;
    } = $props();

    // The tooltip of the disabled "Forgot password?" link (Blade x-data).
    let tooltipVisible = $state(false);
    let tooltipTimer: ReturnType<typeof setTimeout> | undefined;
    let tooltipAnchor = $state<HTMLElement>();
    let tooltip = $state<HTMLElement>();

    function showTooltip(): void {
        tooltipTimer = setTimeout(() => {
            tooltipVisible = true;
            requestAnimationFrame(() => requestAnimationFrame(() => {
                if (!tooltip || !tooltipAnchor) {
                    return;
                }
                const r = tooltipAnchor.getBoundingClientRect();
                const t = tooltip.getBoundingClientRect();
                let top = r.top - t.height - 6;
                let left = r.left;
                if (top < 4) top = r.bottom + 6;
                if (left + t.width > innerWidth - 8) left = innerWidth - 8 - t.width;
                if (left < 4) left = 4;
                tooltip.style.top = top + 'px';
                tooltip.style.left = left + 'px';
            }));
        }, 300);
    }

    function hideTooltip(): void {
        clearTimeout(tooltipTimer);
        tooltipVisible = false;
    }
</script>

<AuthShell title="Coolify" description="Sign in to manage your applications and infrastructure.">
    <div class="flex flex-col gap-4">
        <SessionMessages {status} {error} {errorMessages} />

        <form action="/login" method="POST" class="flex flex-col gap-4">
            <CsrfField />
            <Input copyable={false} value={defaults?.email ?? ''} type="email" autocomplete={passkeysAvailable ? 'email webauthn' : 'email'}
                name="email" required autofocus label={labels.email} />
            <Input copyable={false} value={defaults?.password ?? ''} type="password" autocomplete="current-password" name="password"
                required label={labels.password} />

            <div class="flex justify-end">
                {#if transactionalEmails}
                    <a href="/forgot-password" class="auth-text-link">
                        {labels.forgotPassword}
                    </a>
                {:else}
                    <!-- svelte-ignore a11y_no_static_element_interactions -->
                    <span class="relative inline-flex" bind:this={tooltipAnchor}
                        onmouseenter={showTooltip} onmouseleave={hideTooltip}
                        onfocusin={() => (tooltipVisible = true)} onfocusout={() => (tooltipVisible = false)}>
                        <span tabindex="0" role="link" aria-disabled="true"
                            class="auth-text-link cursor-not-allowed opacity-50"
                            aria-describedby="forgot-password-disabled-tooltip">
                            {labels.forgotPassword}
                        </span>
                        <div id="forgot-password-disabled-tooltip" bind:this={tooltip} {@attach show(tooltipVisible)}
                            class="auth-tooltip max-w-xs whitespace-normal">
                            {labels.forgotPasswordDisabled}
                        </div>
                    </span>
                {/if}
            </div>

            <SubmitButton>
                {labels.login}
            </SubmitButton>
        </form>

        {#if passkeysAvailable}
            <PasskeyVerify routes={passkeyRoutes} autofill />
        {/if}

        {#if oauthProviders.length > 0}
            <div class="auth-divider"><span>Or continue with</span></div>
            <div class="flex flex-col gap-2">
                {#each oauthProviders as provider (provider.redirectUrl)}
                    <button class="button w-full justify-center" type="button"
                        onclick={() => (document.location.href = provider.redirectUrl)}>
                        {#if provider.iconUrl}
                            <img class="size-5 shrink-0 dark:invert" src={provider.iconUrl} alt="" aria-hidden="true">
                        {/if}
                        {provider.label}
                    </button>
                {/each}
            </div>
        {/if}
    </div>

    {#snippet footer()}
        {#if isRegistrationEnabled}
            <span>New to Coolify?</span>
            <a href="/register" class="auth-text-link">{labels.registerNow}</a>
        {:else if canRegisterWithOauth}
            <span>{labels.registerWithOauth}</span>
        {:else}
            <span>{labels.registrationDisabled}</span>
        {/if}
    {/snippet}
</AuthShell>
