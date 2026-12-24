<script lang="ts">
    // livewire/project/cluster-application/partials/files.blade.php (Sections\ClusterFilesSection): the files of the
    // running containers of a cluster application or cluster database.
    import FileBrowser, { type FileBrowserProps } from '../FileBrowser.svelte';
    import type { SectionResource } from '../section';

    let { sectionProps }: { resource: SectionResource; sectionProps: { files: FileBrowserProps } } = $props();
</script>

<div class="min-w-0">
    <FileBrowser files={sectionProps.files} />
</div>
