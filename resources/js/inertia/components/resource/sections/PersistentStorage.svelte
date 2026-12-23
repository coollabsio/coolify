<script lang="ts">
    // livewire/project/service/storage.blade.php (Sections\PersistentStorageSection): the persistent storage of an
    // application or a database, or the storages of a service (one block per service application and database, like
    // the @foreach of livewire/project/service/configuration.blade.php).
    import { router } from '@inertiajs/svelte';
    import { listenTeamEvent } from '@/components/server/api';
    import { toast } from '@/lib/toast';
    import type { SectionResource } from '../section';
    import StorageBlock from './persistent-storage/StorageBlock.svelte';
    import type { StorageBlock as Block, StorageUrls } from './persistent-storage/types';

    let { resource, sectionProps }: {
        resource: SectionResource;
        sectionProps: { isService: boolean; blocks: Block[]; urls: StorageUrls };
    } = $props();

    // Storage::refreshStoragesFromEvent(): FileStorageChanged on the channel of the team of the resource (LocalFileVolume
    // found the file or directory on the server and changed its type) refreshes the lists and warns.
    $effect(() => listenTeamEvent(resource.teamId ?? undefined, 'FileStorageChanged', () => {
        router.reload({ only: ['sectionProps'] });
        toast('warning', 'Warning', 'File storage changed. Usually it means that the file / directory is already defined on the server, so Coolify set it up for you properly on the UI.');
    }));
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
