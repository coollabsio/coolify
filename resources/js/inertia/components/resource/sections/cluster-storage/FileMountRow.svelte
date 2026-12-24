<script lang="ts">
    // One file mount of livewire/project/cluster-application/file-mounts.blade.php. A click on the row opens the editor
    // for a user who can view the content.
    import { untrack } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import { configurationChangedReload, sectionRequest } from '../../section';
    import type { ClusterFileMount, ClusterFiles, ClusterStorageUrls } from './types';

    let { mount, files, canUpdate, urls, onremove }: {
        mount: ClusterFileMount;
        files: ClusterFiles;
        canUpdate: boolean;
        urls: ClusterStorageUrls;
        onremove: () => void;
    } = $props();

    let open = $state(false);
    let saving = $state(false);
    let errors = $state<Record<string, string>>({});
    let form = $state(untrack(() => ({ path: mount.path, content: mount.content, mode: mount.mode })));
    // Each change of a file mount loads all rows again (FileMounts::change()).
    $effect.pre(() => {
        const { path, content, mode } = mount;
        untrack(() => (form = { path, content, mode }));
    });

    const editable = $derived(canUpdate && !(mount.compose && files.composeFromGit));
    const readonly = $derived(mount.compose && files.composeFromGit);

    async function save(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        saving = true;
        const result = await sectionRequest(urls.saveFile, { key: mount.key, ...form }, { reload: configurationChangedReload });
        saving = false;
        errors = result.errors;
    }
</script>

{#snippet edit()}<RowAction onclick={() => (open = true)}>Edit</RowAction>{/snippet}

<div class="env-table-item">
    <ModalInput title={mount.path} contentClicks={files.canViewContent} isLarge bind:open>
        {#snippet content()}
            <div class={['data-table-row file-mounts-table-grid text-[13px] text-neutral-700 dark:text-fg-dim', files.canViewContent && 'cursor-pointer']}>
                <div class="min-w-0">
                    <span class="volumes-mobile-label volumes-field-label">Destination Path</span>
                    <span class="block min-w-0 truncate text-[13px] font-medium text-neutral-950 dark:text-fg" title={mount.path}>{mount.path}</span>
                </div>
                <div class="min-w-0">
                    <span class="volumes-mobile-label volumes-field-label">Mode</span>
                    <span class="block min-w-0 truncate text-[13px] text-neutral-950 dark:text-fg">{mount.mode !== '' ? mount.mode : '0644'}</span>
                </div>
                <div class="flex min-w-0 flex-wrap items-center gap-1.5">
                    {#if mount.compose}
                        <span class="table-badge" data-tooltip="This file is in the Compose file of the stack." data-tooltip-wrap>Compose</span>
                    {/if}
                    {#if !files.canViewContent}
                        <span class="table-badge" data-tooltip="Needs the Read secrets level." data-tooltip-wrap>Content hidden</span>
                    {/if}
                </div>
                <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
                <div class="flex items-center justify-end" onclick={(event) => event.stopPropagation()}>
                    {#if editable}
                        <RowActions label="File mount actions" children={files.canViewContent ? edit : undefined}>
                            {#snippet danger()}
                                <RowAction onclick={onremove}>Remove</RowAction>
                            {/snippet}
                        </RowActions>
                    {:else}
                        <span class="data-table-cell-dash">-</span>
                    {/if}
                </div>
            </div>
        {/snippet}
        {#if files.canViewContent}
            <form onsubmit={save} class="application-settings-form flex flex-col gap-4">
                <div class="grid gap-4 lg:grid-cols-[minmax(0,1fr)_8rem]">
                    <Input id="path" label="Destination Path" required disabled={!canUpdate} {readonly} bind:value={form.path} error={errors.path} />
                    {#if !mount.compose}
                        <Input id="mode" label="Mode" placeholder="0644" disabled={!canUpdate} bind:value={form.mode} error={errors.mode} />
                    {/if}
                </div>
                <Textarea id="content" label="Content" rows={16} monospace disabled={!canUpdate} {readonly} bind:value={form.content} error={errors.content} />
                {#if editable}
                    <div class="flex justify-end">
                        <Button type="submit" isHighlighted loading={saving}>Save</Button>
                    </div>
                {/if}
            </form>
        {/if}
    </ModalInput>
</div>
