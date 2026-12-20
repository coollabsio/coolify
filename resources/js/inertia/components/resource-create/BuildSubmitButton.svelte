<script lang="ts">
    // livewire/project/new/partials/build-submit-button.blade.php: the main button of the build configuration. With
    // coolify.json selected, it creates the resources from the file.
    import Button from '@/components/ui/Button.svelte';
    import type { RepositoryForm } from './repositoryForm.svelte';

    let { form, submitting }: { form: RepositoryForm; submitting: boolean } = $props();
</script>

{#if form.usesConfigFile}
    {#if form.configPlan && form.configPlan.errors.length === 0}
        <Button isHighlighted disabled={!form.canCreateFromConfigFile} loading={form.creating} onclick={() => void form.createFromConfigFile()}>
            Create resources
        </Button>
    {:else}
        <Button loading={form.planning} onclick={() => void form.previewConfigFile()}>Show plan</Button>
    {/if}
{:else}
    <Button type="submit" isHighlighted loading={submitting}>Continue</Button>
{/if}
