<script lang="ts" module>
    /** PrivateKeyController::createProps(). */
    export type PrivateKeyCreateProps = { teamId: number | null; url: string; inspectUrl: string; generateUrl: string; cleanupUrl: string };
</script>

<script lang="ts">
    // livewire/security/private-key/create.blade.php (Livewire\Security\PrivateKey\Create).
    // On the private key page (modal mode) a created key resets the form and calls `oncreated` (close-modal).
    // With `onredirect` (the "New private key" dialog of the global search, not modal mode) the form is sent as JSON,
    // and a created key opens the private key list, as Livewire redirectAfterCreation() does.
    import { useForm } from '@inertiajs/svelte';
    import { requestJson } from '@/components/server/api';
    import { sendSourceAction } from '@/components/source/api';
    import Input from '@/components/ui/Input.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';

    let { create, oncreated, onredirect }: {
        create: PrivateKeyCreateProps;
        oncreated?: () => void;
        onredirect?: (url: string) => void;
    } = $props();

    const form = useForm({ name: '', description: '', value: '' });
    let publicKey = $state('');
    let valueError = $state<string | null>(null);
    let inspectTimer: ReturnType<typeof setTimeout> | undefined;
    let sending = false;

    // wire:model.live on the private key: Livewire Create::updated('value') checks the key and derives its public key.
    function valueChanged(): void {
        clearTimeout(inspectTimer);
        inspectTimer = setTimeout(async () => {
            const result = await requestJson<{ publicKey: string; error: string | null }>(create.inspectUrl, { method: 'POST', data: { value: form.value } });
            if (result) {
                publicKey = result.publicKey;
                valueError = result.error;
            }
        }, 150);
    }
    $effect(() => () => clearTimeout(inspectTimer));

    async function sendJson(redirect: (url: string) => void): Promise<void> {
        if (sending) {
            return;
        }
        sending = true;
        const answer = await sendSourceAction(create.url, { name: form.name, description: form.description, value: form.value, teamId: create.teamId });
        sending = false;
        form.clearErrors();
        if (answer?.body.errors) {
            form.setError(answer.body.errors as Partial<Record<'name' | 'description' | 'value', string>>);
        }
        if (typeof answer?.body.redirect === 'string') {
            redirect(answer.body.redirect);
        }
    }

    function submit(event: SubmitEvent): void {
        event.preventDefault();
        valueError = null;
        if (onredirect) {
            void sendJson(onredirect);
            return;
        }
        form.transform((data) => ({ ...data, teamId: create.teamId })).post(create.url, {
            preserveScroll: true,
            preserveState: true,
            only: ['privateKeys', 'errors'],
            onSuccess: (page) => {
                if ((page as { flash?: Record<string, unknown> }).flash?.privateKeyCreated) {
                    // Livewire reset('name', 'value', 'description', 'publicKey') and close-modal.
                    form.reset();
                    form.clearErrors();
                    publicKey = '';
                    oncreated?.();
                }
            },
        });
    }
</script>

<div class="application-settings-form">
    <form class="flex flex-col gap-4" onsubmit={submit}>
        <div class="grid gap-4 lg:grid-cols-2">
            <Input id="name" label="Name" required bind:value={form.name} error={form.errors.name} />
            <Input id="description" label="Description" bind:value={form.description} error={form.errors.description} />
            <div class="lg:col-span-2">
                <Textarea id="value" rows={10} monospace placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" label="Private key" required
                    bind:value={form.value} oninput={valueChanged} error={valueError ?? form.errors.value} />
            </div>
            <div class="lg:col-span-2">
                <Input id="publicKey" readonly label="Public key" value={publicKey}
                    helper="Copy this value to ~/.ssh/authorized_keys on the target server." />
            </div>
        </div>
        <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
            <button type="submit"
                class="button button-highlighted">
                Continue
            </button>
        </div>
    </form>
</div>
