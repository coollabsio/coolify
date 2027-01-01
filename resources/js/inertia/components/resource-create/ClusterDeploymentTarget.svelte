<script lang="ts">
    // The "Deployment target" field of the cluster forms (livewire/project/new/cluster-*.blade.php).
    import Listbox, { type ListboxOption } from '@/components/ui/Listbox.svelte';

    let { value = $bindable(), options, error }: { value: string; options: ListboxOption[]; error?: string } = $props();
</script>

<Listbox id="deploymentTarget" label="Deployment target" required bind:value {options} {error}
    helper="Choose automatic cluster placement or a specific cluster server."
    placeholder="Select a deployment target" />
