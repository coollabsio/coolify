<script lang="ts">
    // The base directory of the Git application forms; for Docker Compose with the Compose file location.
    import Input from '@/components/ui/Input.svelte';
    import RepositoryPaths from '@/components/application-general/RepositoryPaths.svelte';
    import type { RepositoryForm } from './repositoryForm.svelte';

    let { form }: { form: RepositoryForm } = $props();
</script>

{#if form.build_pack === 'dockercompose'}
    <RepositoryPaths class="sm:grid-cols-2" bind:base={form.base_directory} bind:file={form.docker_compose_location} hasFile
        fileLabel="Compose file" compose defaultFile="/docker-compose.yaml" />
{:else}
    <Input id="base_directory" label="Base directory" placeholder="/" bind:value={form.base_directory}
        error={form.errors.base_directory}
        helper="Repository directory used as the build root." />
{/if}
