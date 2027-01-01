<script lang="ts">
    // livewire/project/cluster-application/file-mounts.blade.php (Livewire Project\ClusterApplication\FileMounts): the
    // Files tab of the Persistent storage card.
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import { configurationChangedReload, sectionRequest } from '../../section';
    import FileMountRow from './FileMountRow.svelte';
    import type { ClusterFileMount, ClusterFiles, ClusterStorageUrls } from './types';

    let { files, canUpdate, urls, addOpen = $bindable(false) }: {
        files: ClusterFiles;
        canUpdate: boolean;
        urls: ClusterStorageUrls;
        addOpen?: boolean;
    } = $props();

    const emptyForm = { path: '', mode: '', content: '' };
    let form = $state({ ...emptyForm });
    let errors = $state<Record<string, string>>({});
    let adding = $state(false);
    let removing = $state<ClusterFileMount | null>(null);

    async function add(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        adding = true;
        const result = await sectionRequest<{ done?: boolean }>(urls.addFile, { ...form }, { reload: configurationChangedReload });
        adding = false;
        errors = result.errors;
        if (result.body?.done) {
            form = { ...emptyForm };
            addOpen = false;
        }
    }

    async function remove(mount: ClusterFileMount): Promise<true> {
        const result = await sectionRequest(urls.removeFile, { key: mount.key }, { reload: configurationChangedReload });
        errors = result.errors;
        return true;
    }
</script>

{#snippet empty()}{/snippet}

<div>
    {#if canUpdate && files.canViewContent}
        <ModalInput title="Add file mount" closeOutside={false} bind:open={addOpen} content={empty}>
            <form onsubmit={add} class="application-settings-form flex flex-col gap-4">
                <p class="text-[13px] leading-5 text-neutral-500 dark:text-fg-dim">
                    {files.writesCompose
                        ? 'Coolify adds the file to this service in the Compose file of the stack, writes it on the server, and mounts it inside the container.'
                        : 'Coolify writes the file on the server and mounts it inside the container.'}
                </p>
                <Input id="newPath" label="Destination Path" placeholder="/etc/nginx/conf.d/default.conf" required bind:value={form.path} error={errors.path}
                    helper="An absolute file path inside the container, not inside a volume, and not below /proc, /sys, /dev, or /run/secrets." />
                {#if !files.writesCompose}
                    <Input id="newMode" label="Mode" placeholder="0644" bind:value={form.mode} error={errors.mode}
                        helper="Optional. 3 or 4 octal digits. The default is 0644." />
                {/if}
                <Textarea id="newContent" label="Content" rows={12} monospace helper="At most 1 MiB." bind:value={form.content} error={errors.content} />
                <div class="flex justify-end pt-2">
                    <Button type="submit" isHighlighted loading={adding}>Add file</Button>
                </div>
            </form>
        </ModalInput>
    {/if}

    {#if !files.supported}
        <div class="px-4 pt-4">
            <Callout type="warning" title="Upgrade Sentinel to use file mounts">
                File mounts need Sentinel with {files.capability} on every server of the resource. A deploy with file mounts fails until then.
            </Callout>
        </div>
    {/if}

    {#if files.composeFromGit && files.rows.some((mount) => mount.compose)}
        <div class="px-4 pt-4">
            <Callout type="info" title="Files from the Compose file in Git">
                This stack reads its Compose file from the repository. To change these files, change the file in the repository.
            </Callout>
        </div>
    {/if}

    {#if files.rows.length > 0}
        <div class="data-table w-full">
            <div class="data-table-header file-mounts-table-grid">
                <span>Destination Path</span>
                <span>Mode</span>
                <span>Status</span>
                <span class="text-right">Actions</span>
            </div>
            {#each files.rows as mount (mount.key)}
                <FileMountRow {mount} {files} {canUpdate} {urls} onremove={() => (removing = mount)} />
            {/each}
        </div>
    {:else}
        <Empty size="sm" title="No file mounts configured" description="Switch tabs or add a file mount." iconName="file" />
    {/if}
</div>

{#if removing}
    {@const mount = removing}
    <ModalConfirmation buttonFullWidth title="Remove file mount?" trigger={empty} bind:open={() => removing !== null, (open) => { if (!open) removing = null; }}
        actions={[
            `The next deployment no longer mounts ${mount.path}.`,
            mount.compose ? 'It is removed from the Compose file of the stack.' : 'Its content is deleted from Coolify.',
        ]} confirmWithPassword={false} confirmWithText={false} step2ButtonText="Remove file mount" onsubmit={() => remove(mount)} />
{/if}
