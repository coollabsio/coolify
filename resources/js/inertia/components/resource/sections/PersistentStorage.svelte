<script lang="ts">
    // livewire/project/service/storage.blade.php (Sections\PersistentStorageSection): the persistent storage of an
    // application or a database, or the storages of a service (one block per service application and database, like
    // the @foreach of livewire/project/service/configuration.blade.php).
    import type { SectionResource } from '../section';
    import StorageBlock from './persistent-storage/StorageBlock.svelte';
    import type { StorageBlock as Block, StorageUrls } from './persistent-storage/types';

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: { isService: boolean; blocks: Block[]; urls: StorageUrls };
    } = $props();
</script>

{#if sectionProps.isService}
    <div class="space-y-6">
        <div
            class="rounded-lg border border-amber-200 bg-amber-50 px-4 py-3 text-[13px] leading-5 text-amber-800 dark:border-warning/15 dark:bg-warning/[0.07] dark:text-amber-300/90">
            Service volume mounts are read-only here. Edit the Docker Compose file and reload it to change volumes.
        </div>
        {#each sectionProps.blocks as block (block.key)}
            <StorageBlock {block} urls={sectionProps.urls} />
        {/each}
    </div>
{:else}
    {#each sectionProps.blocks as block (block.key)}
        <StorageBlock {block} urls={sectionProps.urls} />
    {/each}
{/if}
