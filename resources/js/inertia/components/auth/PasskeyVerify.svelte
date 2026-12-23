<script lang="ts">
    // components/auth/passkey-verify.blade.php: the same resources/js/passkeys.js (Passkeys from
    // @laravel/passkeys) and the same routes. Hidden until the browser supports passkeys (x-cloak x-show).
    import { keepSvelteUi } from '@/lib/shell.svelte';
    import { show } from '@/components/auth/show';
    import { Passkeys } from '../../../passkeys.js';
    import { onMount } from 'svelte';
    import AuthAlert from './AuthAlert.svelte';

    type PasskeyRoutes = { options: string; submit: string };

    let { routes, label = 'Sign in with a passkey', autofill = false }: {
        /** route($optionsRoute) and route($submitRoute). */
        routes: PasskeyRoutes;
        label?: string;
        autofill?: boolean;
    } = $props();

    let supported = $state(false);
    let loading = $state(false);
    let error = $state<string | null>(null);

    function done(response: { redirect?: string } | null | undefined): void {
        if (response) {
            window.location.href = keepSvelteUi(response.redirect || '/');
        }
    }

    async function startAutofill(): Promise<void> {
        try {
            done(await Passkeys.autofill({ routes }));
        } catch (e) {
            error = (e as Error).message;
        }
    }

    async function verify(): Promise<void> {
        loading = true;
        error = null;
        try {
            done(await Passkeys.verify({ routes }));
        } catch (e) {
            if ((e as Error).name !== 'UserCancelledError') {
                error = (e as Error).message;
            }
        } finally {
            loading = false;
        }
    }

    onMount(() => {
        supported = Passkeys.isSupported();
        if (supported && autofill) {
            startAutofill();
        }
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
