<script lang="ts">
    // The build fields of the Git application forms: the branch (a snippet, each form has its own), the build pack,
    // the output type, the port, the publish directory, and the Nixpacks deprecation callout.
    import type { Snippet } from 'svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import { BUILD_PACKS, type RepositoryForm } from './repositoryForm.svelte';

    let { form, branch, nixpacksDeprecated, deployKey = false, giteaLabels = false, instantSaveToast = true, branchOnly = false }: {
        form: RepositoryForm;
        branch: Snippet;
        nixpacksDeprecated: string;
        /** The deploy key form: required port and publish directory without helpers. */
        deployKey?: boolean;
        /** The Gitea form: "Nixpacks" without the deprecation label and callout. */
        giteaLabels?: boolean;
        instantSaveToast?: boolean;
        /** coolify.json creates the resources: only the branch shows. */
        branchOnly?: boolean;
    } = $props();

    const buildPacks = $derived(giteaLabels ? BUILD_PACKS.map((option) => (option.value === 'nixpacks' ? { ...option, label: 'Nixpacks' } : option)) : BUILD_PACKS);
    const outputTypes = [
        { value: 'false', label: 'Web application' },
        { value: 'true', label: 'Static site' },
    ];
</script>

<div class="grid gap-4 sm:grid-cols-2">
    {@render branch()}
    {#if !branchOnly}
    <Listbox id="build_pack" label="Build pack" required value={form.build_pack} options={buildPacks}
        onchange={(value) => {
            form.build_pack = String(value);
            form.updatedBuildPack();
        }} />
    {#if form.show_is_static}
        <Listbox id="is_static" label="Output type" value={form.isStatic ? 'true' : 'false'} options={outputTypes}
            onchange={(value) => {
                form.isStatic = value === 'true';
                form.instantSave(instantSaveToast);
            }} />
        <Input type="number" id="port" label="Port" bind:value={form.port} required={deployKey} error={form.errors.port}
            readonly={form.isStatic || form.build_pack === 'static'}
            helper={deployKey ? null : 'Port the application listens on.'} />
    {/if}
    {#if form.isStatic}
        <Input id="publish_directory" label="Publish directory" bind:value={form.publish_directory} required={deployKey} error={form.errors.publish_directory}
            helper={deployKey ? null : 'Directory containing the generated static assets.'} />
    {/if}
    {/if}
</div>

{#if form.build_pack === 'nixpacks' && !giteaLabels && !branchOnly}
    <Callout type="warning" title="Nixpacks is deprecated">
        {nixpacksDeprecated}
    </Callout>
{/if}
