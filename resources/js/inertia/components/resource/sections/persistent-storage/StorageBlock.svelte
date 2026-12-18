<script lang="ts">
    // One Livewire Project\Service\Storage (livewire/project/service/storage.blade.php): the "Add mount" menu and its
    // dialogs (applications and databases), the tabs with the counts, the volumes (VolumeTable), the file and
    // directory mounts (FileMountCard), and the external Compose volumes.
    import type { TransitionConfig } from 'svelte/transition';
    import { untrack } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import { clickOutside } from '@/lib/shell.svelte';
    import { easeDefault } from '@/lib/transitions';
    import { configurationChangedReload, sectionRequest } from '../../section';
    import FileMountCard from './FileMountCard.svelte';
    import MountDialog from './MountDialog.svelte';
    import VolumeTable from './VolumeTable.svelte';
    import type { StorageBlock, StorageTab, StorageUrls } from './types';

    let { block, urls }: { block: StorageBlock; urls: StorageUrls } = $props();

    const tabButtonBase = 'h-7 rounded-md px-2.5 text-[12px] font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-40';
    const tabButtonActive = 'bg-white text-black shadow-sm ring-1 ring-neutral-200 dark:bg-white/[0.09] dark:text-fg dark:ring-white/[0.08]';
    const tabButtonInactive = 'text-neutral-500 hover:text-black dark:text-fg-faint dark:hover:text-fg';

    let activeTab = $state<StorageTab>(untrack(() => block.defaultTab));
    let menuOpen = $state(false);
    let dialog = $state<'volume' | 'file' | 'host-file' | 'directory' | null>(null);
    let errors = $state<Record<string, string>>({});

    // The form of the dialogs (clearForm()).
    let name = $state(untrack(() => block.defaultVolumeName));
    let mountPath = $state('');
    let fileStoragePath = $state('');
    let fileStorageSource = $state('');
    let fileStorageContent = $state('');
    let hostFileSource = $state('');
    let hostFileDestination = $state('');
    let directorySource = $state(untrack(() => block.defaultDirectorySource));
    let directoryDestination = $state('');

    const hasVolumes = $derived(block.counts.volumes > 0);
    const hasFiles = $derived(block.counts.files > 0);
    const hasDirectories = $derived(block.counts.directories > 0);
    const hasAny = $derived(hasVolumes || hasFiles || hasDirectories);
    const helper = $derived(block.isApplicationOrDatabase
        ? (block.isGitBased
            ? 'Preview deployment volumes can use a -pr-#PRNumber suffix so each pull request receives isolated storage.'
            : 'Mount volumes, files, or directories to preserve data between deployments.')
        : 'Volume mounts for this compose service. Compose-managed mounts are read-only in the dashboard.');

    // The x-data previewPath() of the file dialog.
    const filePreviewPath = $derived.by(() => {
        const hostPath = block.hostPath ?? '';
        const source = fileStorageSource.trim();
        if (source !== '') {
            return source.startsWith('/') ? source : `${hostPath}/${source.replace(/^\.\//, '')}`;
        }
        const path = fileStoragePath.trim();

        return hostPath + (path === '' ? '/' : (path.startsWith('/') ? path : `/${path}`));
    });

    /** x-transition.origin.top.left: fade and scale from 95 %, 150 ms in and 75 ms out. */
    function menuTransition(_node: Element, { duration }: { duration: number }): TransitionConfig {
        return { duration, easing: easeDefault, css: (t) => `opacity: ${t}; transform: scale(${0.95 + 0.05 * t}); transform-origin: top left` };
    }

    function openDialog(kind: NonNullable<typeof dialog>): void {
        errors = {};
        dialog = kind;
        menuOpen = false;
    }

    function clearForm(): void {
        name = block.defaultVolumeName;
        mountPath = '';
        fileStoragePath = '';
        fileStorageSource = '';
        fileStorageContent = '';
        hostFileSource = '';
        hostFileDestination = '';
        directorySource = block.defaultDirectorySource;
        directoryDestination = '';
    }

    async function submit(event: SubmitEvent, url: string, data: Record<string, unknown>): Promise<void> {
        event.preventDefault();
        const result = await sectionRequest<{ tab?: StorageTab }>(url, { target: block.target, ...data }, { reload: configurationChangedReload });
        errors = result.errors;
        const tab = result.body?.tab;
        if (result.ok && tab) {
            clearForm();
            activeTab = tab;
            dialog = null;
        }
    }
</script>

{#snippet tabs()}
    {#if hasAny}
        <div class="inline-flex items-center gap-0.5 rounded-lg bg-neutral-100 p-1 dark:bg-white/[0.04]">
            <button type="button" onclick={() => (activeTab = 'volumes')} disabled={!hasVolumes}
                class={[tabButtonBase, activeTab === 'volumes' ? tabButtonActive : tabButtonInactive]}>
                Volumes ({block.counts.volumes})
            </button>
            <button type="button" onclick={() => (activeTab = 'files')} disabled={!hasFiles}
                class={[tabButtonBase, activeTab === 'files' ? tabButtonActive : tabButtonInactive]}>
                Files ({block.counts.files})
            </button>
            <button type="button" onclick={() => (activeTab = 'directories')} disabled={!hasDirectories}
                class={[tabButtonBase, activeTab === 'directories' ? tabButtonActive : tabButtonInactive]}>
                Directories ({block.counts.directories})
            </button>
        </div>
    {/if}
{/snippet}

{#snippet actions()}
    {#if block.canAdd}
        <div>
            <div class="relative" use:clickOutside={() => (menuOpen = false)}>
                <Button class="button-highlighted" onclick={() => (menuOpen = !menuOpen)} aria-haspopup="menu" aria-expanded={menuOpen}>
                    <Reicon name="plus" class="size-3.5" />
                    Add mount
                    <Reicon name="chevron-down" class="size-3 opacity-55" />
                </Button>

                {#if menuOpen}
                    <div in:menuTransition={{ duration: 150 }} out:menuTransition={{ duration: 75 }} role="menu"
                        class="listbox-panel left-0! right-auto! z-[90]! w-52! min-w-52! sm:left-auto! sm:right-0!">
                        <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" onclick={() => openDialog('volume')}>
                            <Reicon name="storages" class="size-3.5 shrink-0 opacity-70" />
                            Volume mount
                        </button>
                        <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" onclick={() => openDialog('file')}>
                            <Reicon name="file" class="size-3.5 shrink-0 opacity-70" />
                            File mount
                        </button>
                        <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" onclick={() => openDialog('host-file')}>
                            <Reicon name="file-content" class="size-3.5 shrink-0 opacity-70" />
                            Host file mount
                        </button>
                        <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" onclick={() => openDialog('directory')}>
                            <Reicon name="folder" class="size-3.5 shrink-0 opacity-70" />
                            Directory mount
                        </button>
                    </div>
                {/if}
            </div>
        </div>
    {/if}
    {@render tabs()}
{/snippet}

<div class="flex flex-col gap-6">
    <SettingsSection id={block.sectionId} title={block.title} flush {helper} {actions}>
        {#if !hasAny}
            {#if block.isApplicationOrDatabase}
                <Empty size="sm" title="No persistent storage"
                    description="Add a volume, file, or directory mount to preserve data between deployments." iconName="storages" />
            {:else}
                <Empty size="sm" title="No storage found"
                    description="No volumes, files, or directories are defined for this service." iconName="storages" />
            {/if}
        {:else if activeTab === 'volumes'}
            {#if hasVolumes}
                <VolumeTable {block} {urls} />
            {:else}
                <Empty size="sm" title="No volumes configured"
                    description={block.isApplicationOrDatabase ? 'Switch tabs or add a volume mount.' : 'This service has no volume mounts.'}
                    iconName="storages" />
            {/if}
        {:else}
            {@const mounts = activeTab === 'files' ? block.files : block.directories}
            <div class="flex flex-col gap-4 p-4">
                {#each mounts as mount (mount.id)}
                    <FileMountCard {mount} {block} {urls} />
                {:else}
                    {#if activeTab === 'files'}
                        <Empty size="sm" title="No file mounts configured"
                            description={block.isApplicationOrDatabase ? 'Switch tabs or add a file mount.' : 'This service has no file mounts.'}
                            iconName="file" />
                    {:else}
                        <Empty size="sm" title="No directory mounts configured"
                            description={block.isApplicationOrDatabase ? 'Switch tabs or add a directory mount.' : 'This service has no directory mounts.'}
                            iconName="folder" />
                    {/if}
                {/each}
            </div>
        {/if}
    </SettingsSection>

    {#if block.externalVolumes.length > 0}
        <SettingsSection id={`external-volumes-${block.uuid}`} title="External volumes" flush
            helper="Docker volumes that the Docker Compose file declares with external: true. Coolify mounts them as written.">
            <div class="flex w-full flex-col">
                <div class="border-b border-neutral-200 px-4 py-3 text-[13px] leading-5 text-neutral-500 dark:border-white/[0.08] dark:text-fg-dim">
                    Managed outside Coolify. Coolify never removes these volumes.
                </div>
                <div class="data-table w-full">
                    <div class="data-table-header external-volumes-table-grid">
                        <span>Volume</span>
                        <span>Docker volume</span>
                        <span>Mount path</span>
                        <span>Service</span>
                    </div>
                    {#each block.externalVolumes as externalVolume (`${externalVolume.service}-${externalVolume.key}`)}
                        <div class="env-table-item">
                            <div class="data-table-row external-volumes-table-grid text-[13px] text-neutral-700 dark:text-fg-dim">
                                <div class="min-w-0">
                                    <span class="volumes-mobile-label volumes-field-label">Volume</span>
                                    <span class="block min-w-0 truncate font-medium text-neutral-950 dark:text-fg" title={externalVolume.key}>{externalVolume.key}</span>
                                    <span class="block text-xs text-neutral-500 dark:text-fg-dim">External volume</span>
                                </div>
                                <div class="min-w-0">
                                    <span class="volumes-mobile-label volumes-field-label">Docker volume</span>
                                    <span class="block min-w-0 truncate text-neutral-950 dark:text-fg" title={externalVolume.dockerName}>{externalVolume.dockerName}</span>
                                </div>
                                <div class="min-w-0">
                                    <span class="volumes-mobile-label volumes-field-label">Mount path</span>
                                    {#each externalVolume.mountPaths as path, index (index)}
                                        <span class="block min-w-0 truncate text-neutral-950 dark:text-fg" title={path}>{path}</span>
                                    {/each}
                                </div>
                                <div class="min-w-0">
                                    <span class="volumes-mobile-label volumes-field-label">Service</span>
                                    <span class="block min-w-0 truncate" title={externalVolume.service}>{externalVolume.service}</span>
                                </div>
                            </div>
                        </div>
                    {/each}
                </div>
            </div>
        </SettingsSection>
    {/if}
</div>

{#if block.canAdd}
    <MountDialog title="Add volume mount" bind:open={() => dialog === 'volume', (value) => (dialog = value ? 'volume' : null)}>
        {#if block.volumeUnavailableReason}
            <Callout type="warning" title="Volume mounts are unavailable" class="w-full">
                {block.volumeUnavailableReason}
            </Callout>
        {:else}
            <form class="flex w-full flex-col gap-4" onsubmit={(event) => submit(event, urls.addVolume, { name, mount_path: mountPath })}>
                <p class="text-[13px] leading-5 text-neutral-500 dark:text-fg-dim">
                    Mount a Docker volume inside the container. Coolify adds the
                    prefix <code class="break-all">{block.uuid}-</code> to the
                    name, so that the volume name is unique on the server.
                </p>
                <div class="flex flex-col gap-4">
                    <Input placeholder="pv-name" id="name" label="Name" required helper="Volume name." bind:value={name} error={errors.name} />
                    <Input placeholder="/tmp/root" id="mount_path" label="Destination Path" required helper="Directory inside the container."
                        bind:value={mountPath} error={errors.mount_path} />
                    <div class="flex justify-end pt-2">
                        <Button type="submit">
                            Add volume
                        </Button>
                    </div>
                </div>
            </form>
        {/if}
    </MountDialog>

    <MountDialog title="Add file mount" bind:open={() => dialog === 'file', (value) => (dialog = value ? 'file' : null)}>
        <form class="flex w-full flex-col gap-4"
            onsubmit={(event) => submit(event, urls.addFile, { file_storage_path: fileStoragePath, file_storage_source: fileStorageSource, file_storage_content: fileStorageContent })}>
            <p class="text-[13px] leading-5 text-neutral-500 dark:text-fg-dim">
                Create a managed file on the host and mount it inside the container.
            </p>
            <div class="flex flex-col gap-4">
                <div class="rounded-lg bg-neutral-100 p-3 text-xs ring-1 ring-neutral-200 dark:bg-white/[0.04] dark:ring-white/[0.07]">
                    <div class="mb-1 font-medium">Host file path</div>
                    <code class="break-all">{filePreviewPath}</code>
                </div>
                <Input placeholder="/etc/nginx/nginx.conf" id="file_storage_path" label="Destination Path" required
                    helper="File location inside the container" bind:value={fileStoragePath} error={errors.file_storage_path} />
                <Input placeholder="/srv/config/app.conf" id="file_storage_source" label="Source Path" bind:value={fileStorageSource}
                    error={errors.file_storage_source}
                    helper="Optional. File location on the host: an absolute path anywhere on the host, or a path relative to the resource directory. Empty: Coolify keeps the file in the resource directory. Coolify never deletes a file outside the resource directory." />
                <Textarea label="Content" id="file_storage_content" bind:value={fileStorageContent} error={errors.file_storage_content} />
                <div class="flex justify-end pt-2">
                    <Button type="submit">
                        Add file
                    </Button>
                </div>
            </div>
        </form>
    </MountDialog>

    <MountDialog title="Add host file mount" bind:open={() => dialog === 'host-file', (value) => (dialog = value ? 'host-file' : null)}>
        <form class="flex w-full flex-col gap-4"
            onsubmit={(event) => submit(event, urls.addHostFile, { host_file_storage_source: hostFileSource, host_file_storage_destination: hostFileDestination })}>
            <p class="text-[13px] leading-5 text-neutral-500 dark:text-fg-dim">
                Bind an existing host file into the container. Coolify will not modify
                or delete the source file.
            </p>
            <div class="flex flex-col gap-4">
                <Input placeholder="/etc/nginx/nginx.conf" id="host_file_storage_source" label="Host File Path" required
                    helper="Existing file on the host system." bind:value={hostFileSource} error={errors.host_file_storage_source} />
                <Input placeholder="/etc/nginx/nginx.conf" id="host_file_storage_destination" label="Destination Path" required
                    helper="File location inside the container." bind:value={hostFileDestination} error={errors.host_file_storage_destination} />
                <div class="flex justify-end pt-2">
                    <Button type="submit">
                        Add host file
                    </Button>
                </div>
            </div>
        </form>
    </MountDialog>

    <MountDialog title="Add directory mount" bind:open={() => dialog === 'directory', (value) => (dialog = value ? 'directory' : null)}>
        <form class="flex w-full flex-col gap-4"
            onsubmit={(event) => submit(event, urls.addDirectory, { file_storage_directory_source: directorySource, file_storage_directory_destination: directoryDestination })}>
            <p class="text-[13px] leading-5 text-neutral-500 dark:text-fg-dim">
                Bind a directory from the host system into the container.
            </p>
            <div class="flex flex-col gap-4">
                <Input placeholder={block.directoryPlaceholder} id="file_storage_directory_source" label="Source Directory" required
                    bind:value={directorySource} error={errors.file_storage_directory_source}
                    helper="Directory on the host: an absolute path anywhere on the host, or a path relative to the resource directory. Coolify creates it when it is missing, and never deletes a directory outside the resource directory." />
                <Input placeholder="/etc/nginx" id="file_storage_directory_destination" label="Destination Directory" required
                    helper="Directory inside the container." bind:value={directoryDestination} error={errors.file_storage_directory_destination} />
                <div class="flex justify-end pt-2">
                    <Button type="submit">
                        Add directory
                    </Button>
                </div>
            </div>
        </form>
    </MountDialog>
{/if}
