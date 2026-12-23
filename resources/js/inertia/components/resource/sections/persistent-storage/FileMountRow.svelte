<script lang="ts">
    // livewire/project/service/file-storage.blade.php (Livewire Project\Service\FileStorage): one row of the file or
    // directory table, with its status badges and row actions. A click on a row of an editable file opens the content
    // editor. A row whose mount is no longer in the Docker Compose file can only lose its record.
    import { untrack } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import CreateSchedule from '@/components/volume-backups/CreateSchedule.svelte';
    import { submitConfirmation, type ConfirmationPayload } from '@/lib/confirmation';
    import { configurationChangedReload, sectionRequest } from '../../section';
    import type { FileMount, StorageBlock, StorageUrls } from './types';

    let { mount, block, urls }: { mount: FileMount; block: StorageBlock; urls: StorageUrls } = $props();

    // The saved values; a reload that brings another saved version replaces the form (syncData()), unsaved edits stay
    // otherwise.
    let savedVersion = untrack(() => mount.loadedVersion);
    let content = $state(untrack(() => mount.content ?? ''));
    let isBasedOnGit = $state(untrack(() => mount.isBasedOnGit));
    let isPreviewSuffixEnabled = $state(untrack(() => mount.isPreviewSuffixEnabled));
    let saving = $state(false);
    let loading = $state(false);
    let editOpen = $state(false);
    let backupOpen = $state(false);
    let useNewPathOpen = $state(false);
    let convertOpen = $state(false);
    let deleteOpen = $state(false);

    $effect(() => {
        const version = mount.loadedVersion;
        const next = { content: mount.content ?? '', isBasedOnGit: mount.isBasedOnGit, isPreviewSuffixEnabled: mount.isPreviewSuffixEnabled };
        untrack(() => {
            if (version === savedVersion) {
                return;
            }
            savedVersion = version;
            content = next.content;
            isBasedOnGit = next.isBasedOnGit;
            isPreviewSuffixEnabled = next.isPreviewSuffixEnabled;
        });
    });

    const canUpdate = $derived(block.canUpdate);
    const kind = $derived(mount.isDirectory ? 'directory' : 'file');
    const hasContent = $derived(!mount.isDirectory && !mount.isHostFile);
    const canEditSettings = $derived(!mount.isDetachedFromCompose && hasContent);
    const canConfigureBackup = $derived(mount.isDirectory && !mount.isDetachedFromCompose && block.isApplication && block.backupCreate !== null);
    const canDelete = $derived(mount.isDetachedFromCompose || !mount.isReadOnly);
    const canConvert = $derived(!mount.isReadOnly && !mount.isHostFile && (mount.isDirectory || (!mount.isBinary && !mount.isTooLarge)));
    const hasStatus = $derived(mount.isDetachedFromCompose || mount.isHostFile || mount.isTooLarge || mount.isReadOnly
        || mount.isBasedOnGit || mount.hasEnabledBackup || mount.keepsHostPath);
    const contentLabel = $derived(mount.isBasedOnGit ? 'Content (refreshed after a successful deployment)' : 'Content');
    const contentHelper = "The content shown may be outdated. Click 'Load from server' to fetch the latest version.";
    // FileStorage::$permanently_delete = true: the checkbox starts checked.
    const deletionCheckboxes = $derived(mount.deletionCheckboxes.map((checkbox) => ({ ...checkbox, checked: checkbox.id === 'permanently_delete' })));
    const confirmationLabel = 'Please confirm the execution of the actions by entering the Filepath below';

    function payload(): Record<string, unknown> {
        return { target: block.target, id: mount.id, loadedVersion: mount.loadedVersion, content, isBasedOnGit, isPreviewSuffixEnabled };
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

    function stop(event: Event): void {
        event.stopPropagation();
    }
</script>

{#snippet empty()}<span></span>{/snippet}

{#snippet row()}
    <div class={[
        'data-table-row text-[13px] text-neutral-700 dark:text-fg-dim',
        block.filePreviewSuffix ? 'file-mounts-table-grid-with-pr' : 'file-mounts-table-grid',
        canEditSettings && 'cursor-pointer',
    ]}>
        <div class="min-w-0">
            <span class="volumes-mobile-label volumes-field-label">Source Path</span>
            <span class="block min-w-0 truncate text-[13px] font-medium text-neutral-950 dark:text-fg" title={mount.fsPath}>{mount.displaySourcePath}</span>
        </div>
        <div class="min-w-0">
            <span class="volumes-mobile-label volumes-field-label">Destination Path</span>
            <span class="block min-w-0 truncate text-[13px] text-neutral-950 dark:text-fg" title={mount.mountPath}>{mount.mountPath}</span>
        </div>
        {#if block.filePreviewSuffix}
            <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
            <div class="volumes-col-pr min-w-0" onclick={stop}>
                <span class="volumes-mobile-label volumes-field-label">PR suffix</span>
                {#if mount.isDetachedFromCompose || !canUpdate}
                    <span>{isPreviewSuffixEnabled ? 'Add suffix' : 'Share path'}</span>
                {:else}
                    <Listbox id={`file-${mount.id}-isPreviewSuffixEnabled`} portal
                        value={isPreviewSuffixEnabled ? 'true' : 'false'}
                        options={[{ value: 'true', label: 'Add suffix' }, { value: 'false', label: 'Share path' }]}
                        onchange={(value) => { isPreviewSuffixEnabled = value === 'true'; return instantSave(); }} />
                {/if}
            </div>
        {/if}
        <div class="flex min-w-0 flex-wrap items-center gap-1.5">
            {#if !hasStatus}
                <span class="data-table-cell-dash">-</span>
            {/if}
            {#if mount.isDetachedFromCompose}
                <span class="table-badge table-badge-warning"
                    data-tooltip={`The Docker Compose file does not mount this ${kind} anymore. You can delete its Coolify record. The ${kind} stays on the server.`}
                    data-tooltip-wrap>Not in Compose</span>
            {/if}
            {#if mount.isHostFile}
                <span class="table-badge" data-tooltip="Coolify does not create, edit, load, chmod, or delete the source file."
                    data-tooltip-wrap>Host file</span>
            {:else if mount.isTooLarge}
                <span class="table-badge table-badge-warning" data-tooltip="The file on the server is larger than 5 MB. Edit it on the server."
                    data-tooltip-wrap>Too large</span>
            {:else if mount.isReadOnly && !mount.isDetachedFromCompose}
                <span class="table-badge" data-tooltip={`The Compose file mounts this ${kind} as read-only.`}
                    data-tooltip-wrap>Read-only</span>
            {/if}
            {#if mount.isBasedOnGit}
                <span class="table-badge" data-tooltip="Coolify refreshes this file from the Git repository at each deployment."
                    data-tooltip-wrap>From Git</span>
            {/if}
            {#if mount.hasEnabledBackup}
                {#if mount.backupUrl}
                    <a href={mount.backupUrl} onclick={stop}
                        class="table-badge table-badge-success underline-offset-2 hover:underline">Backup</a>
                {:else}
                    <span class="table-badge table-badge-success">Backup</span>
                {/if}
            {/if}
            {#if mount.keepsHostPath}
                <span class="table-badge table-badge-warning"
                    data-tooltip={`This ${kind} keeps the host path ${mount.fsPath}, so its data does not move. Its Compose source ${mount.variableFsPath} ${mount.newHostPath ? `now gives ${mount.newHostPath}` : 'can give another path, which Docker Compose resolves at the next deployment'}. Use the new path in the actions menu switches to it.`}
                    data-tooltip-wrap>Kept path</span>
            {/if}
        </div>
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
        <div class="flex items-center justify-end" onclick={stop}>
            {#if canUpdate}
                <RowActions label="Storage actions">
                    {#if canEditSettings}
                        <RowAction onclick={() => (editOpen = true)}>Edit</RowAction>
                    {/if}
                    {#if hasContent}
                        <RowAction onclick={loadFromServer}>Load from server</RowAction>
                    {/if}
                    {#if mount.keepsHostPath}
                        <RowAction onclick={() => (useNewPathOpen = true)}>Use the new path</RowAction>
                    {/if}
                    {#if canConvert}
                        <RowAction onclick={() => (convertOpen = true)}>{mount.isDirectory ? 'Convert to file' : 'Convert to directory'}</RowAction>
                    {/if}
                    {#if canConfigureBackup}
                        <RowAction onclick={() => (backupOpen = true)}>Configure backup</RowAction>
                    {/if}
                    {#snippet danger()}
                        {#if canDelete}
                            <RowAction onclick={() => (deleteOpen = true)}>{mount.isDetachedFromCompose ? 'Delete record' : 'Delete'}</RowAction>
                        {/if}
                    {/snippet}
                </RowActions>
            {/if}
        </div>
    </div>
{/snippet}

{#snippet footer()}
    <Button onclick={loadFromServer} {loading}>Load from server</Button>
    {#if !mount.isReadOnly && !mount.isBasedOnGit && !mount.isBinary && !mount.isTooLarge}
        <Button onclick={submit} isHighlighted loading={saving}>Save</Button>
    {/if}
{/snippet}

<div class="env-table-item">
    <ModalInput title={mount.mountPath} subtitle={mount.fsPath} isLarge contentClicks={canEditSettings} bind:open={editOpen}
        content={row} footer={canEditSettings && canUpdate ? footer : undefined}>
        {#if canEditSettings}
            <form class="application-settings-form flex flex-col gap-4" onsubmit={(event) => { event.preventDefault(); void submit(); }}>
                {#if mount.isPreserveRepository}
                    <div class="w-full sm:w-96">
                        <Checkbox id={`file-${mount.id}-isBasedOnGit`} label="Is this based on the Git repository?"
                            disabled={!canUpdate || mount.isReadOnly}
                            bind:checked={isBasedOnGit} onchange={canUpdate && !mount.isReadOnly ? () => instantSave() : undefined} />
                    </div>
                {/if}
                {#if canUpdate}
                    {#if mount.isTooLarge}
                        <Callout type="warning" title="File too large">
                            The file on the server is larger than 5 MB and cannot be edited here. Edit it on the server.
                        </Callout>
                    {:else}
                        <Textarea label={contentLabel} helper={contentHelper} rows={14} id={`file-${mount.id}-content`} bind:value={content}
                            useMonacoEditor={mount.isYamlFile} monacoEditorLanguage="yaml" disabled={mount.isReadOnly}
                            readonly={mount.isBasedOnGit || mount.isBinary} />
                    {/if}
                {:else}
                    <Callout type="info" title="Hidden (only admins can view)">
                        The file content can contain secrets.
                    </Callout>
                {/if}
            </form>
        {/if}
    </ModalInput>
</div>

<!-- The dialogs mount only while open: a sibling after the row would make it lose the :last-child style of the table. -->
{#if canUpdate}
    {#if mount.keepsHostPath && useNewPathOpen}
        <ModalConfirmation title="Use the New Path?" buttonFullWidth trigger={empty} bind:open={useNewPathOpen}
            confirmWithText={false} confirmWithPassword={false}
            warningMessage="Coolify does not copy, move, or delete the data at the old path."
            actions={[
                `From the next deployment, the storage mounts ${mount.newHostPath ?? mount.variableFsPath}.`,
                `The data stays at ${mount.fsPath}. Copy it to the new path before you deploy if you need it.`,
            ]} step2ButtonText="Use the new path"
            onsubmit={(confirmation) => confirm(urls.useVariablePath, confirmation)} />
    {/if}
    {#if canConvert && convertOpen}
        {#if mount.isDirectory}
            <ModalConfirmation title="Confirm Directory Conversion to File?" buttonFullWidth trigger={empty} bind:open={convertOpen}
                actions={['All files in this directory will be permanently deleted and an empty file will be created in its place.']}
                confirmationText={mount.confirmationPath} {confirmationLabel} shortConfirmationLabel="Filepath"
                confirmWithPassword={false} step2ButtonText="Convert to file"
                onsubmit={(confirmation) => confirm(urls.convertFile, confirmation, { toDirectory: false })} />
        {:else}
            <ModalConfirmation title="Confirm File Conversion to Directory?" buttonFullWidth trigger={empty} bind:open={convertOpen}
                actions={['The selected file will be permanently deleted and an empty directory will be created in its place.']}
                confirmationText={mount.confirmationPath} {confirmationLabel} shortConfirmationLabel="Filepath"
                confirmWithPassword={false} step2ButtonText="Convert to directory"
                onsubmit={(confirmation) => confirm(urls.convertFile, confirmation, { toDirectory: true })} />
        {/if}
    {/if}
    {#if canConfigureBackup && block.backupCreate && backupOpen}
        <ModalInput title="Configure Directory Backup" isFullWidth bind:open={backupOpen} content={empty}>
            <CreateSchedule create={block.backupCreate} lockedTarget={`directory:${mount.id}`} />
        </ModalInput>
    {/if}
    {#if canDelete && deleteOpen}
        <ModalConfirmation title={mount.isDetachedFromCompose ? 'Delete the Storage Record?' : `Confirm ${kind === 'directory' ? 'Directory' : 'File'} Deletion?`}
            buttonFullWidth trigger={empty} bind:open={deleteOpen} checkboxes={deletionCheckboxes} actions={mount.deletionActions}
            confirmationText={mount.confirmationPath} {confirmationLabel} shortConfirmationLabel="Filepath"
            onsubmit={(confirmation) => confirm(urls.deleteFile, confirmation)} />
    {/if}
{/if}
