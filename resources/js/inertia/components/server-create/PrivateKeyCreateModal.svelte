<script lang="ts" module>
    import type { ListboxOption } from '@/components/ui/Listbox.svelte';

    export type PrivateKeyUrls = { privateKeyStore: string; privateKeyInspect: string; privateKeyGenerate: string };
    /** ByX::handlePrivateKeyCreated(): the SSH keys of the team and the new key. */
    export type PrivateKeysAnswer = { privateKeys: ListboxOption[]; selectedId: number };
</script>

<script lang="ts">
    // livewire/security/private-key/create.blade.php in a dialog (:modal_mode="true" from="server"): a created key
    // closes the dialog with an empty form, and the server form selects it (`privateKeyCreated`).
    import type { Snippet } from 'svelte';
    import Input from '@/components/ui/Input.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import { requestCreate } from './api';

    let { title, teamId, urls, open = $bindable(false), trigger, oncreated }: {
        title: string;
        teamId: number | null;
        urls: PrivateKeyUrls;
        open?: boolean;
        trigger?: Snippet;
        oncreated: (answer: PrivateKeysAnswer) => void;
    } = $props();

    let name = $state('');
    let description = $state('');
    let value = $state('');
    let publicKey = $state('');
    // The values that Livewire last received, for wire:dirty.
    let synced = $state({ name: '', description: '', value: '' });
    let errors = $state<Record<string, string>>({});
    let inspectTimer: ReturnType<typeof setTimeout> | undefined;

    // wire:model.live on the private key: Create::updated('value') checks the key and derives its public key.
    function valueChanged(): void {
        clearTimeout(inspectTimer);
        inspectTimer = setTimeout(async () => {
            const sent = value;
            const result = await requestCreate<{ publicKey: string; error: string | null }>(urls.privateKeyInspect, { data: { value: sent } });
            if (result) {
                synced.value = sent;
                publicKey = result.publicKey;
                const { value: _previous, ...others } = errors;
                errors = result.error ? { ...others, value: result.error } : others;
            }
        }, 150);
    }
    $effect(() => () => clearTimeout(inspectTimer));

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        const sent = { name, description, value };
        const answer = await requestCreate<Partial<PrivateKeysAnswer>>(urls.privateKeyStore, { data: { ...sent, teamId } });
        if (!answer) {
            return;
        }
        synced = { ...sent };
        errors = answer.errors ?? {};
        if (answer.privateKeys && answer.selectedId !== undefined) {
            // reset('name', 'value', 'description', 'publicKey') and close-modal.
            name = description = value = publicKey = '';
            synced = { name: '', description: '', value: '' };
            open = false;
            oncreated({ privateKeys: answer.privateKeys, selectedId: answer.selectedId });
        }
    }
</script>

<Modal {title} bind:open {trigger}>
    <div class="application-settings-form">
        <form class="flex flex-col gap-4" onsubmit={submit}>
            <div class="grid gap-4 lg:grid-cols-2">
                <Input id="name" label="Name" required bind:value={name} dirty={name !== synced.name} error={errors.name} />
                <Input id="description" label="Description" bind:value={description} dirty={description !== synced.description} error={errors.description} />
                <div class="lg:col-span-2">
                    <Textarea id="value" rows={10} monospace placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" label="Private key" required
                        bind:value oninput={valueChanged} dirty={value !== synced.value} error={errors.value} />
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
</Modal>
