<script lang="ts">
    // livewire/project/service/file-storage.blade.php (Livewire Project\Service\FileStorage): one file or directory
    // mount with its content editor, conversions, "Load from server", the directory backup dialog, and the delete
    // confirmation.
    import { untrack } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import CreateSchedule from '@/components/volume-backups/CreateSchedule.svelte';
    import { submitConfirmation, type ConfirmationPayload } from '@/lib/confirmation';
    import { configurationChangedReload, sectionRequest } from '../../section';
    import type { FileMount, StorageBlock, StorageUrls } from './types';

    let { mount, block, urls }: { mount: FileMount; block: StorageBlock; urls: StorageUrls } = $props();

    // The saved values; a reload that brings other values replaces the form (syncData()), unsaved edits stay otherwise.
    let saved = untrack(() => ({ content: mount.content ?? '', isBasedOnGit: mount.isBasedOnGit, isPreviewSuffixEnabled: mount.isPreviewSuffixEnabled }));
    let content = $state(saved.content);
    let isBasedOnGit = $state(saved.isBasedOnGit);
    let isPreviewSuffixEnabled = $state(saved.isPreviewSuffixEnabled);
    let saving = $state(false);
    let loading = $state(false);

    $effect(() => {
        const next = { content: mount.content ?? '', isBasedOnGit: mount.isBasedOnGit, isPreviewSuffixEnabled: mount.isPreviewSuffixEnabled };
        untrack(() => {
            if (next.content !== saved.content) {
                content = next.content;
            }
            if (next.isBasedOnGit !== saved.isBasedOnGit) {
                isBasedOnGit = next.isBasedOnGit;
            }
            if (next.isPreviewSuffixEnabled !== saved.isPreviewSuffixEnabled) {
                isPreviewSuffixEnabled = next.isPreviewSuffixEnabled;
            }
            saved = next;
        });
    });

    const canUpdate = $derived(block.canUpdate);
    const dirty = $derived(content !== saved.content);
    const contentLabel = $derived(mount.isBasedOnGit ? 'Content (refreshed after a successful deployment)' : 'Content');
    const contentHelper = "The content shown may be outdated. Click 'Load from server' to fetch the latest version.";
    // FileStorage::$permanently_delete = true: the checkbox starts checked.
    const deletionCheckboxes = $derived(mount.deletionCheckboxes.map((checkbox) => ({ ...checkbox, checked: checkbox.id === 'permanently_delete' })));
    const confirmationLabel = 'Please confirm the execution of the actions by entering the Filepath below';

    function payload(): Record<string, unknown> {
        return { target: block.target, id: mount.id, content, isBasedOnGit, isPreviewSuffixEnabled };
    }

    async function submit(): Promise<void> {
        saving = true;
        try {
            await sectionRequest(urls.saveFile, payload(), { reload: configurationChangedReload });
        } finally {
            saving = false;
        }
    }

    // instantSave(): the PR suffix and the Git checkbox.
    async function instantSave(): Promise<void> {
        await sectionRequest(urls.fileSettings, payload(), { reload: configurationChangedReload });
    }

    async function loadFromServer(): Promise<void> {
        loading = true;
        try {
            await sectionRequest(urls.loadFile, { target: block.target, id: mount.id }, { reload: configurationChangedReload });
        } finally {
            loading = false;
        }
    }

    function confirm(url: string, confirmation: ConfirmationPayload, data: Record<string, unknown> = {}): ReturnType<typeof submitConfirmation> {
        return submitConfirmation(url, confirmation, { only: configurationChangedReload, data: { target: block.target, id: mount.id, ...data } });
    }

    function reset(): void {
        content = saved.content;
    }
</script>

{#snippet deleteConfirmation(title: string)}
    <ModalConfirmation {title} buttonTitle="Delete" isErrorButton checkboxes={deletionCheckboxes} actions={mount.deletionActions}
        confirmationText={mount.confirmationPath} {confirmationLabel} shortConfirmationLabel="Filepath"
        onsubmit={(confirmation) => confirm(urls.deleteFile, confirmation)} />
{/snippet}

{#snippet directoryBackup()}
    {#if block.backupCreate}
        <ModalInput buttonTitle="Configure Backup" title="Configure Directory Backup">
            <CreateSchedule create={block.backupCreate} lockedTarget={`directory:${mount.id}`} />
        </ModalInput>
    {/if}
{/snippet}

{#snippet gitCheckbox(disabled: boolean)}
    {#if mount.isPreserveRepository}
        <div class="w-full sm:w-96">
            <Checkbox id={`file-${mount.id}-isBasedOnGit`} label="Is this based on the Git repository?" {disabled}
                bind:checked={isBasedOnGit} onchange={disabled ? undefined : () => instantSave()} />
        </div>
    {/if}
{/snippet}

{#snippet hiddenContent()}
    <Callout type="info" title="Hidden (only admins can view)">
        The file content can contain secrets.
    </Callout>
{/snippet}

<div>
    <div class="flex flex-col gap-4">
        {#if mount.isTooLarge}
            <Callout type="warning" title="File too large">
                File on server exceeds 5 MB and cannot be edited from the UI. Edit it directly on the server.
            </Callout>
        {:else if mount.isHostFile}
            <Callout type="info" title="Host-managed file">
                This host file mount is bind-only. Coolify will not create, edit, load, chmod, or delete the source file.
            </Callout>
        {:else if mount.isReadOnly}
            <Callout type="info" title="Read-only mount">
                {#if mount.isDirectory}
                    This directory is mounted as read-only. You can convert it to a file, but you cannot delete it from the UI.
                {:else}
                    This file is mounted as read-only. You cannot edit or delete it from the UI.
                {/if}
            </Callout>
        {/if}
        <div class="flex flex-col justify-center text-sm select-text">
            <div class="grid gap-4 md:grid-cols-2">
                <Input label="Source Path" value={mount.fsPath} readonly>
                    {#snippet labelSuffix()}
                        {#if mount.hasEnabledBackup}
                            {#if mount.backupUrl}
                                <a href={mount.backupUrl} class="cursor-pointer underline">
                                    <StatusBadge status="Backup enabled" type="success" />
                                </a>
                            {:else}
                                <StatusBadge status="Backup enabled" type="success" />
                            {/if}
                        {/if}
                    {/snippet}
                </Input>
                <Input label="Destination Path" value={mount.mountPath} readonly />
            </div>
        </div>
        {#if mount.variableFsPath}
            <Callout type="warning" title="Saved host path">
                This storage keeps its saved host path, so its data does not move. The variable in the Compose file
                gives <span class="font-mono">{mount.variableFsPath}</span>.
                {#if canUpdate}
                    <div class="pt-2">
                        <ModalConfirmation title="Use the Variable Path?" buttonTitle="Use the variable path"
                            confirmWithText={false} confirmWithPassword={false}
                            warningMessage="The data stays at the saved host path. Coolify does not copy or delete it."
                            actions={[
                                `From the next deployment, the storage mounts ${mount.variableFsPath}.`,
                                `Coolify does not move the data from ${mount.fsPath}. Copy it yourself if you need it.`,
                            ]} step2ButtonText="Use the variable path"
                            onsubmit={(confirmation) => confirm(urls.useVariablePath, confirmation)} />
                    </div>
                {/if}
            </Callout>
        {/if}
        {#if block.isGitBased && canUpdate}
            <div class="w-full sm:w-96">
                <Listbox id={`file-${mount.id}-isPreviewSuffixEnabled`} label="PR deployment suffix"
                    helper="Choose whether preview deployments receive an isolated -pr-N path suffix."
                    value={isPreviewSuffixEnabled ? 'true' : 'false'}
                    options={[{ value: 'true', label: 'Add suffix' }, { value: 'false', label: 'Share path' }]}
                    onchange={(value) => { isPreviewSuffixEnabled = value === 'true'; return instantSave(); }} />
            </div>
        {/if}
        <form onsubmit={(event) => { event.preventDefault(); void submit(); }} class="flex flex-col gap-4">
            <UnsavedBar {dirty} {saving} onsave={submit} onreset={reset} />
            {#if canUpdate}
                <div class="flex flex-wrap items-center gap-2">
                    {#if mount.isHostFile}
                        {#if !mount.isReadOnly}
                            {@render deleteConfirmation('Confirm Host File Mount Removal?')}
                        {/if}
                    {:else if mount.isDirectory}
                        <ModalConfirmation title="Confirm Directory Conversion to File?" buttonTitle="Convert to file"
                            actions={['All files in this directory will be permanently deleted and an empty file will be created in its place.']}
                            confirmationText={mount.confirmationPath} {confirmationLabel} shortConfirmationLabel="Filepath"
                            confirmWithPassword={false} step2ButtonText="Convert to file"
                            onsubmit={(confirmation) => confirm(urls.convertFile, confirmation, { toDirectory: false })} />
                        {#if block.isApplication && !mount.isReadOnly}
                            {@render directoryBackup()}
                        {/if}
                        {#if !mount.isReadOnly}
                            {@render deleteConfirmation('Confirm Directory Deletion?')}
                        {/if}
                    {:else}
                        {#if !mount.isBinary && !mount.isTooLarge}
                            <ModalConfirmation title="Confirm File Conversion to Directory?" buttonTitle="Convert to directory"
                                actions={['The selected file will be permanently deleted and an empty directory will be created in its place.']}
                                confirmationText={mount.confirmationPath} {confirmationLabel} shortConfirmationLabel="Filepath"
                                confirmWithPassword={false} step2ButtonText="Convert to directory"
                                onsubmit={(confirmation) => confirm(urls.convertFile, confirmation, { toDirectory: true })} />
                        {/if}
                        <Button onclick={loadFromServer} {loading}>Load from
                            server</Button>
                        {#if !mount.isReadOnly}
                            {@render deleteConfirmation('Confirm File Deletion?')}
                        {/if}
                    {/if}
                </div>
            {/if}
            {#if !mount.isReadOnly}
                {#if !mount.isDirectory && !mount.isHostFile}
                    {#if canUpdate}
                        {@render gitCheckbox(false)}
                        <Textarea label={contentLabel} helper={contentHelper} rows={20} id={`file-${mount.id}-content`} bind:value={content}
                            useMonacoEditor={mount.isYamlFile} monacoEditorLanguage="yaml"
                            readonly={mount.isBasedOnGit || mount.isBinary || mount.isTooLarge} />
                    {:else}
                        {@render gitCheckbox(true)}
                        {@render hiddenContent()}
                    {/if}
                {/if}
            {:else if !mount.isDirectory && !mount.isHostFile}
                {@render gitCheckbox(true)}
                {#if canUpdate}
                    <Textarea label={contentLabel} helper={contentHelper} rows={20} id={`file-${mount.id}-content`} bind:value={content}
                        useMonacoEditor={mount.isYamlFile} monacoEditorLanguage="yaml" disabled />
                {:else}
                    {@render hiddenContent()}
                {/if}
            {/if}
        </form>
        {#if mount.isReadOnly && mount.isDirectory && block.isApplication && canUpdate}
            <div>
                {@render directoryBackup()}
            </div>
        {/if}
    </div>
</div>
