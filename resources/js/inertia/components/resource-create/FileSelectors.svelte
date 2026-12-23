<script lang="ts">
    // The Dockerfile and Compose file pickers of the Git application forms: a detected file or a typed path.
    import Listbox from '@/components/ui/Listbox.svelte';
    import type { RepositoryForm } from './repositoryForm.svelte';

    let { form }: { form: RepositoryForm } = $props();
</script>

<!-- Dockerfile: pick a detected file or type a path -->
{#if form.build_pack === 'dockerfile'}
    <Listbox id="selectedDockerfile" label="Dockerfile" searchable allowCustom placeholder="/Dockerfile"
        emptyText="No Dockerfiles detected. Type a path in the search field."
        searchPlaceholder="Search or type a path…"
        helper="Select a detected Dockerfile, or type a path relative to the base directory."
        error={form.errors.selectedDockerfile}
        value={form.selectedDockerfile}
        options={form.detectedDockerfiles.map((file) => ({ value: file, label: file }))}
        onchange={(value) => {
            form.selectedDockerfile = value === null ? null : String(value);
            form.updatedSelectedDockerfile();
        }} />
{/if}

<!-- Docker Compose file selector: pick a detected file or type a path -->
{#if form.build_pack === 'dockercompose' && form.detectedDockerComposeFiles.length > 0}
    <Listbox id="selectedDockerComposeFile" label="Docker Compose File" searchable allowCustom
        searchPlaceholder="Search or type a path…"
        helper="Select a detected Docker Compose file, or type a path relative to the base directory."
        value={form.selectedDockerComposeFile}
        options={form.detectedDockerComposeFiles.map((file) => ({ value: file, label: file }))}
        onchange={(value) => {
            form.selectedDockerComposeFile = value === null ? null : String(value);
            form.updatedSelectedDockerComposeFile();
        }} />
{/if}
