<script lang="ts">
    // components/auth/passkey-verify.blade.php: the same resources/js/passkeys.js (window.Passkeys from
    // @laravel/passkeys) and the same routes. Hidden until the browser supports passkeys (x-cloak x-show).
    import { keepSvelteUi } from '@/lib/shell.svelte';
    import { show } from '@/components/auth/show';
    import '../../../passkeys.js';
    import { onMount } from 'svelte';
    import AuthAlert from './AuthAlert.svelte';

    type PasskeyRoutes = { options: string; submit: string };
    type PasskeysApi = {
        isSupported(): boolean;
        autofill(options: { routes: PasskeyRoutes }): Promise<{ redirect?: string } | null | undefined>;
        verify(options: { routes: PasskeyRoutes }): Promise<{ redirect?: string } | null | undefined>;
    };

    let { routes, label = 'Sign in with a passkey', autofill = false }: {
        /** route($optionsRoute) and route($submitRoute). */
        routes: PasskeyRoutes;
        label?: string;
        autofill?: boolean;
    } = $props();

    let supported = $state(false);
    let loading = $state(false);
    let error = $state<string | null>(null);

    const passkeys = (): PasskeysApi | undefined => (window as unknown as { Passkeys?: PasskeysApi }).Passkeys;

    function done(response: { redirect?: string } | null | undefined): void {
        if (response) {
            window.location.href = keepSvelteUi(response.redirect || '/');
        }
    }

    async function startAutofill(): Promise<void> {
        try {
            done(await passkeys()!.autofill({ routes }));
        } catch (e) {
            error = (e as Error).message;
        }
    }

    async function verify(): Promise<void> {
        loading = true;
        error = null;
        try {
            done(await passkeys()!.verify({ routes }));
        } catch (e) {
            if ((e as Error).name !== 'UserCancelledError') {
                error = (e as Error).message;
            }
        } finally {
            loading = false;
        }
    }

    onMount(() => {
        const ready = (): void => {
            supported = Boolean(passkeys()?.isSupported());
            if (supported && autofill) {
                startAutofill();
            }
        };
        if (passkeys()) {
            ready();
        } else {
            window.addEventListener('passkeys:ready', ready, { once: true });
        }
        return () => window.removeEventListener('passkeys:ready', ready);
    });
</script>

<div {@attach show(supported)} class="flex flex-col gap-2">
    <button class="button w-full justify-center" type="button" onclick={verify} disabled={loading}>
        {label}
    </button>
    {#if error}
        <AuthAlert type="error"><span>{error}</span></AuthAlert>
    {/if}
</div>
