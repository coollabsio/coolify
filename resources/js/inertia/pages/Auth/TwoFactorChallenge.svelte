<script module lang="ts">
    export { default as layout } from '@/layouts/GuestLayout.svelte';
</script>

<script lang="ts">
    // auth/two-factor-challenge.blade.php: a 6-digit code that submits itself, or a recovery code.
    // The form posts natively to Fortify's /two-factor-challenge.
    import { show } from '@/components/auth/show';
    import { onMount, tick } from 'svelte';
    import Input from '@/components/ui/Input.svelte';
    import AuthShell from '@/components/auth/AuthShell.svelte';
    import CsrfField from '@/components/auth/CsrfField.svelte';
    import Guidance from '@/components/auth/Guidance.svelte';
    import SessionMessages from '@/components/auth/SessionMessages.svelte';
    import SubmitButton from '@/components/auth/SubmitButton.svelte';

    let { status, errorMessages, labels }: {
        status: string | null;
        errorMessages: string[];
        labels: Record<'recoveryCode', string>;
    } = $props();

    let showRecovery = $state(false);
    let submitting = $state(false);
    let code = $state('');
    let codeFocused = $state(false);
    let challengeForm = $state<HTMLFormElement>();
    let authenticatorCode = $state<HTMLInputElement>();
    let recoveryCode = $state<HTMLInputElement>();

    function handleSubmit(event: SubmitEvent): void {
        if (submitting) {
            event.preventDefault();
        }
        submitting = true;
    }

    function submitAuthenticatorCode(event: Event & { currentTarget: HTMLInputElement }): void {
        const input = event.currentTarget;
        input.value = input.value.replace(/\D/g, '').slice(0, 6);
        code = input.value;
        if (input.value.length === 6) {
            tick().then(() => challengeForm?.requestSubmit());
        }
    }

    async function useRecoveryCode(show: boolean): Promise<void> {
        showRecovery = show;
        await tick();
        (show ? recoveryCode : authenticatorCode)?.focus();
    }

    // Blade: x-init="codeFocused = document.activeElement === $el" (the field has autofocus).
    onMount(() => {
        codeFocused = document.activeElement === authenticatorCode;
    });

    const digitActive = (index: number): boolean => codeFocused && (code.length === index || (code.length === 6 && index === 5));
</script>

<AuthShell title="Coolify" description="Verify your identity to finish signing in.">
    <div class="flex flex-col gap-4">
        <SessionMessages {status} {errorMessages} />

        <Guidance>
            <p {@attach show(!showRecovery)}>Enter the 6-digit code from your authenticator app.</p>
            <p {@attach show(showRecovery)}>Enter one of the recovery codes you saved when setting up two-factor authentication.</p>
        </Guidance>

        <form bind:this={challengeForm} action="/two-factor-challenge" method="POST" class="flex flex-col gap-4"
            onsubmit={handleSubmit}>
            <CsrfField />

            <div {@attach show(!showRecovery)} class="flex flex-col gap-3">
                <div class="relative mx-auto flex gap-2">
                    {#each { length: 6 }, index (index)}
                        <div aria-hidden="true" data-code-digit
                            class={['flex h-14 w-11 items-center justify-center rounded-md border bg-white text-xl font-semibold text-neutral-900 transition-colors dark:bg-coolgray-100 dark:text-white',
                                digitActive(index) ? 'border-coollabs ring-1 ring-coollabs' : 'border-neutral-300 dark:border-white/10']}>{code[index] ?? ''}</div>
                    {/each}
                    <!-- svelte-ignore a11y_autofocus -->
                    <input bind:this={authenticatorCode} type="text" name="code" inputmode="numeric"
                        pattern="[0-9]*" maxlength="6" autocomplete="one-time-code" autofocus
                        aria-label="Two-factor authentication code" disabled={showRecovery}
                        oninput={submitAuthenticatorCode} onfocus={() => (codeFocused = true)}
                        onblur={() => (codeFocused = false)}
                        class="absolute inset-0 h-full w-full cursor-text rounded-md border-0 bg-transparent text-transparent caret-transparent opacity-0 focus:outline-none focus:ring-0" />
                </div>
                <button type="button" class="auth-text-link self-center" onclick={() => useRecoveryCode(true)}>
                    Use a recovery code
                </button>
            </div>

            <div {@attach show(showRecovery)} class="flex flex-col gap-3">
                <Input copyable={false} bind:input={recoveryCode} name="recovery_code" autocomplete="one-time-code"
                    disabled={!showRecovery} label={labels.recoveryCode} />
                <button type="button" class="auth-text-link self-center" onclick={() => useRecoveryCode(false)}>
                    Use an authenticator code
                </button>
            </div>

            <SubmitButton disabled={submitting}>
                Verify and continue
            </SubmitButton>
        </form>
    </div>

    {#snippet footer()}
        <span>Not your account?</span>
        <a href="/login" class="auth-text-link">Back to login</a>
    {/snippet}
</AuthShell>
