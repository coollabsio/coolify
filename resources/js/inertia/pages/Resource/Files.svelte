<script lang="ts">
    // livewire/project/shared/file-browser.blade.php for an application, a database, or a service
    // (Web\Resource\FileBrowserController): the resource layout and the file browser.
    import FileBrowser, { type FileBrowserProps } from '@/components/resource/FileBrowser.svelte';
    import ResourceLayout from '@/components/resource/ResourceLayout.svelte';
    import type { ResourceLayoutData } from '@/components/resource/types';

    let { layout, files }: { layout: ResourceLayoutData; files: FileBrowserProps } = $props();
</script>

<ResourceLayout {layout}>
    <div class="min-w-0">
        <FileBrowser {files} />
    </div>
</ResourceLayout>
