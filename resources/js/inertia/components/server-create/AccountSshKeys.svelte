<script lang="ts">
    // The "Extra SSH keys" field of the cloud provider forms: existing keys of the provider account.
    import Listbox, { type ListboxOption, type ListboxValue } from '@/components/ui/Listbox.svelte';

    let { id, providerLabel, keys, value = $bindable(), error }: {
        id: string;
        providerLabel: string;
        keys: ListboxOption[];
        value: ListboxValue;
        error?: string;
    } = $props();
</script>

<Listbox label="Extra SSH keys" {id} bind:value {error}
    helper="Existing keys from the {providerLabel} account." multiple searchable
    disabled={keys.length === 0} searchPlaceholder="Search SSH keys…"
    placeholder={keys.length ? 'Select SSH keys' : 'No account keys found'}
    options={keys} />
