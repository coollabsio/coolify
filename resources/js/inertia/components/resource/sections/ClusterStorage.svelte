<script lang="ts">
    // livewire/project/cluster-application/partials/storage.blade.php (Sections\ClusterStorageSection): the volumes and
    // file mounts of a cluster application or database, and the retained copies of moved volumes.
    import type { TransitionConfig } from 'svelte/transition';
    import { untrack } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import { clickOutside } from '@/lib/shell.svelte';
    import { easeDefault } from '@/lib/transitions';
    import { configurationChangedReload, sectionRequest, type SectionResource } from '../section';
    import FileMounts from './cluster-storage/FileMounts.svelte';
    import VolumeRow from './cluster-storage/VolumeRow.svelte';
    import type { ClusterFiles, ClusterStorageUrls, ClusterVolume, ClusterVolumeCopy } from './cluster-storage/types';

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            volumes: ClusterVolume[];
            retainedCopies: ClusterVolumeCopy[];
            multipleServers: boolean;
            stackFromGit: boolean;
            fileMountCount: number;
            backupsUrl: string;
            canUpdate: boolean;
            isStackService: boolean;
            files: ClusterFiles;
            urls: ClusterStorageUrls;
        };
    } = $props();

    type Tab = 'volumes' | 'files';
    const { volumes, retainedCopies, canUpdate, files, urls } = $derived(sectionProps);
    const hasStorage = $derived(volumes.length > 0 || sectionProps.fileMountCount > 0);
    const canAddVolume = $derived(!sectionProps.multipleServers && !sectionProps.stackFromGit);
    const canAddFile = $derived(files.canViewContent);
    const tabs = $derived<{ id: Tab; label: string; count: number }[]>([
        { id: 'volumes', label: 'Volumes', count: volumes.length },
        { id: 'files', label: 'Files', count: sectionProps.fileMountCount },
    ]);

    let tab = $state<Tab>(untrack(() => (sectionProps.volumes.length === 0 && sectionProps.fileMountCount > 0 ? 'files' : 'volumes')));
    let menuOpen = $state(false);
    let volumeOpen = $state(false);
    let fileOpen = $state(false);
    let form = $state({ newVolumeName: '', newVolumeMountPath: '' });
    let errors = $state<Record<string, string>>({});
    let adding = $state(false);
    let dialog = $state<{ kind: 'remove' | 'delete-data'; volume: ClusterVolume } | { kind: 'delete-copy'; copy: ClusterVolumeCopy } | null>(null);

    /** x-transition.origin.top.left: fade and scale from 95 %, 150 ms in and 75 ms out. */
    function menuTransition(_node: Element, { duration }: { duration: number }): TransitionConfig {
        return { duration, easing: easeDefault, css: (t) => `opacity: ${t}; transform: scale(${0.95 + 0.05 * t}); transform-origin: top left` };
    }

    function openAdd(kind: Tab): void {
        tab = kind;
        menuOpen = false;
        if (kind === 'volumes') {
            volumeOpen = true;
        } else {
            fileOpen = true;
        }
    }

    async function addVolume(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        adding = true;
        const result = await sectionRequest<{ done?: boolean }>(urls.addVolume, { ...form }, { reload: configurationChangedReload });
        adding = false;
        errors = result.errors;
        if (result.body?.done) {
            form = { newVolumeName: '', newVolumeMountPath: '' };
            volumeOpen = false;
        }
    }

    async function confirm(url: string, uuid: string): Promise<true> {
        await sectionRequest(url, { uuid }, { reload: configurationChangedReload });
        return true;
    }

    const copyGrid = 'grid-cols-[minmax(0,1fr)_minmax(0,8rem)_9rem_7rem]';
</script>

{#snippet empty()}{/snippet}
{#snippet storageHelper()}
    A volume keeps its data when the container is replaced. It lives on one server, and the application can run only there. Moving the application copies the data to the new server.<br><br><span class="font-bold dark:text-warning">With a writable volume, a redeploy stops the old container before the new one starts, so the application is unavailable for a short time.</span> Without one, the new container starts next to the old one and gets the traffic when it is healthy.<br><br>A file mount is a file with content that Coolify writes on the server and mounts into the container. The next deploy applies a change.
{/snippet}

{#snippet actions()}
    {#if canUpdate && (canAddVolume || canAddFile)}
        <div class="relative" use:clickOutside={() => (menuOpen = false)}>
            <Button class="button-highlighted" onclick={() => (menuOpen = !menuOpen)} aria-haspopup="menu" aria-expanded={menuOpen}>
                <Reicon name="plus" class="size-3.5" />
                Add mount
                <Reicon name="chevron-down" class="size-3 opacity-55" />
            </Button>

            {#if menuOpen}
                <div in:menuTransition={{ duration: 150 }} out:menuTransition={{ duration: 75 }} role="menu"
                    class="listbox-panel left-0! right-auto! z-[90]! w-52! min-w-52! sm:left-auto! sm:right-0!">
                    {#if canAddVolume}
                        <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" onclick={() => openAdd('volumes')}>
                            <Reicon name="storages" class="size-3.5 shrink-0 opacity-70" />
                            Volume mount
                        </button>
                    {/if}
                    {#if canAddFile}
                        <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" onclick={() => openAdd('files')}>
                            <Reicon name="file" class="size-3.5 shrink-0 opacity-70" />
                            File mount
                        </button>
                    {/if}
                </div>
            {/if}
        </div>
    {/if}
    {#if hasStorage}
        <div class="inline-flex items-center gap-0.5 rounded-lg bg-neutral-100 p-1 dark:bg-white/[0.04]">
            {#each tabs as { id, label, count } (id)}
                <button type="button" disabled={count === 0} onclick={() => (tab = id)} class={[
                    'h-7 rounded-md px-2.5 text-[12px] font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-40 inline-flex items-center gap-1.5',
                    tab === id
                        ? 'bg-white text-black shadow-sm ring-1 ring-neutral-200 dark:bg-white/[0.09] dark:text-fg dark:ring-white/[0.08]'
                        : 'text-neutral-500 hover:text-black dark:text-fg-faint dark:hover:text-fg',
                ]}>
                    {label} ({count})
                </button>
            {/each}
        </div>
    {/if}
{/snippet}

{#snippet dialogs()}
    {#if dialog?.kind === 'remove'}
        {@const volume = dialog.volume}
        <ModalConfirmation buttonFullWidth title="Remove volume?" trigger={empty} bind:open={() => dialog !== null, (open) => { if (!open) dialog = null; }}
            actions={volume.sharedWith !== null ? [
                'The next deployment of this service no longer mounts this volume.',
                'The other services keep it. Delete it on the stack page once no service mounts it.',
            ] : [
                'The next deployment no longer mounts this volume.',
                'Its data stays on the server until you delete it.',
            ]} confirmWithPassword={false} confirmWithText={false} step2ButtonText="Remove volume"
            onsubmit={() => confirm(urls.removeVolume, volume.uuid)} />
    {:else if dialog?.kind === 'delete-data'}
        {@const volume = dialog.volume}
        <ModalConfirmation buttonFullWidth title="Delete volume data?" trigger={empty} bind:open={() => dialog !== null, (open) => { if (!open) dialog = null; }}
            actions={[
                `The data of this volume is permanently deleted on ${volume.server ?? 'its server'}.`,
                'Retained copies on other servers are deleted too.',
            ]} confirmWithPassword={false} confirmationText={volume.name} confirmationLabel="Enter the volume name to confirm"
            shortConfirmationLabel="Volume name" step2ButtonText="Delete data" onsubmit={() => confirm(urls.deleteVolumeData, volume.uuid)} />
    {:else if dialog?.kind === 'delete-copy'}
        {@const copy = dialog.copy}
        <ModalConfirmation buttonFullWidth title="Delete retained copy?" trigger={empty} bind:open={() => dialog !== null, (open) => { if (!open) dialog = null; }}
            actions={[
                `The copy of this volume on ${copy.server ?? 'the previous server'} is permanently deleted.`,
                'The volume that the application uses is not changed.',
            ]} confirmWithPassword={false} confirmWithText={false} step2ButtonText="Delete copy"
            onsubmit={() => confirm(urls.deleteVolumeCopy, copy.uuid)} />
    {/if}
{/snippet}

<div class="flex flex-col gap-6">
    <div>
        <!-- The dialogs mount only while open, outside the rows and the gap of the cards. -->
        {@render dialogs()}
        <SettingsSection id="storage-mounts-section" title="Persistent storage" flush helper={storageHelper} {actions}>
            {#if canUpdate && canAddVolume}
                <ModalInput title="Add volume mount" closeOutside={false} bind:open={volumeOpen} content={empty}>
                    <form onsubmit={addVolume} class="application-settings-form flex flex-col gap-4">
                        <p class="text-[13px] leading-5 text-neutral-500 dark:text-fg-dim">
                            {sectionProps.isStackService
                                ? 'Mount a volume inside the container. Coolify adds it to this service in the Compose file of the stack. Deploy the stack to mount it.'
                                : 'Mount a volume inside the container. Redeploy the application to mount it.'}
                        </p>
                        <Input id="newVolumeName" label="Name" placeholder="data" required helper="A label for this volume in Coolify."
                            bind:value={form.newVolumeName} error={errors.newVolumeName} />
                        <Input id="newVolumeMountPath" label="Destination Path" placeholder="/data" required helper="An absolute path inside the container."
                            bind:value={form.newVolumeMountPath} error={errors.newVolumeMountPath} />
                        <div class="flex justify-end pt-2">
                            <Button type="submit" isHighlighted loading={adding}>Add volume</Button>
                        </div>
                    </form>
                </ModalInput>
            {/if}

            {#if sectionProps.stackFromGit}
                <div class="px-4 pt-4">
                    <Callout type="info" title="Volumes come from the Compose file in Git">
                        This stack reads its Compose file from the repository. To add a volume, change the file in the repository.
                    </Callout>
                </div>
            {/if}

            {#if sectionProps.multipleServers}
                <div class="px-4 pt-4">
                    <Callout type="warning" title="The application runs more than one replica">
                        A volume lives on one server and has one writer. Set the replicas to 1 to add a volume.
                    </Callout>
                </div>
            {/if}

            {#if !hasStorage}
                <Empty size="sm" title="No persistent storage" description="Add a volume or file mount to preserve data between deployments."
                    iconName="storages" />
            {/if}

            <!-- The panes stay in the page when they are empty: the Files pane holds the add modal of file mounts. -->
            <div class={[!hasStorage && 'hidden']}>
                <div style:display={tab === 'volumes' ? null : 'none'}>
                    {#if volumes.length > 0}
                        <div class="data-table w-full">
                            <div class="data-table-header volumes-table-grid-with-pr">
                                <span>Storage Name</span>
                                <span>Destination Path</span>
                                <span>Placement</span>
                                <span class="volumes-col-backup text-center">Backup</span>
                                <span class="volumes-col-actions text-right">Actions</span>
                            </div>
                            {#each volumes as volume (volume.uuid)}
                                <VolumeRow {volume} backupsUrl={sectionProps.backupsUrl} {canUpdate}
                                    onremove={() => (dialog = { kind: 'remove', volume })} ondelete={() => (dialog = { kind: 'delete-data', volume })} />
                            {/each}
                        </div>
                    {:else}
                        <Empty size="sm" title="No volumes configured" description="Switch tabs or add a volume mount." iconName="storages" />
                    {/if}
                </div>

                <div style:display={tab === 'files' ? null : 'none'}>
                    <FileMounts {files} {canUpdate} {urls} bind:addOpen={fileOpen} />
                </div>
            </div>
        </SettingsSection>
    </div>

    {#if retainedCopies.length > 0}
        <SettingsSection id="cluster-application-retained-copies" title="Retained copies" flush
            helper="The data that stayed on the previous server after a move. Coolify deletes it automatically after the date shown.">
            <div class="data-table w-full">
                <div class="data-table-header {copyGrid}">
                    <span>Volume</span>
                    <span>Server</span>
                    <span>Deleted after</span>
                    <span class="text-right">Actions</span>
                </div>
                {#each retainedCopies as copy (copy.uuid)}
                    <div class="env-table-item">
                        <div class="data-table-row {copyGrid} py-2! text-[13px] text-neutral-700 dark:text-fg-dim">
                            <span class="min-w-0 truncate text-[13px] text-black dark:text-fg" title={copy.mountPath}>{copy.volume}</span>
                            <span class="min-w-0 truncate text-[12px]">{copy.server ?? '-'}</span>
                            <span class="text-[12px]" title={copy.deleteAfter?.title ?? ''}>{copy.deleteAfter?.text ?? '-'}</span>
                            <div class="flex items-center justify-end">
                                {#if canUpdate}
                                    <RowActions label="Retained copy actions">
                                        {#snippet danger()}
                                            <RowAction onclick={() => (dialog = { kind: 'delete-copy', copy })}>Delete now</RowAction>
                                        {/snippet}
                                    </RowActions>
                                {:else}
                                    <span class="data-table-cell-dash">-</span>
                                {/if}
                            </div>
                        </div>
                    </div>
                {/each}
            </div>
        </SettingsSection>
    {/if}
</div>
