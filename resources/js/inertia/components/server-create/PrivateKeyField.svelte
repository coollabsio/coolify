<script lang="ts">
    // The "Private key" field of the cloud provider forms: a listbox of the team's SSH keys, or, without keys, a
    // notice with "Create key" (livewire/security/private-key/create.blade.php in a dialog).
    import Highlighted from '@/components/ui/Highlighted.svelte';
    import Listbox, { type ListboxOption, type ListboxValue } from '@/components/ui/Listbox.svelte';
    import PrivateKeyCreateModal, { type PrivateKeysAnswer, type PrivateKeyUrls } from './PrivateKeyCreateModal.svelte';

    let { privateKeys = $bindable(), value = $bindable(), helper, error, teamId, urls }: {
        privateKeys: ListboxOption[];
        value: ListboxValue;
        helper: string;
        error?: string;
        teamId: number | null;
        urls: PrivateKeyUrls;
    } = $props();

    function created(answer: PrivateKeysAnswer): void {
        privateKeys = answer.privateKeys;
        value = answer.selectedId;
    }
</script>

{#if privateKeys.length === 0}
    <div>
        <!-- svelte-ignore a11y_label_has_associated_control -->
        <label class="mb-1.5 flex w-fit items-center gap-1.5">Private key
            <Highlighted text="*" />
        </label>
        <div
            class="flex min-h-8 items-center justify-between gap-3 rounded-lg border border-warning/30 bg-warning/5 px-3 py-2">
            <span class="text-[11px] text-neutral-600 dark:text-fg-dim">A private key is required.</span>
            <PrivateKeyCreateModal title="New Private Key" {teamId} {urls} oncreated={created}>
                {#snippet trigger()}
                    <button type="button" class="button">Create key</button>
                {/snippet}
            </PrivateKeyCreateModal>
        </div>
    </div>
{:else}
    <Listbox id="private_key_id" label="Private key" required bind:value {error}
        placeholder="Select a private key" options={privateKeys} {helper} />
{/if}
