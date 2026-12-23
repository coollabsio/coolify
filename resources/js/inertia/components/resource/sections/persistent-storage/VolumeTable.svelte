<script lang="ts">
    // livewire/project/shared/storages/all.blade.php (Livewire Project\Shared\Storages\All): the volumes of one storage
    // block. An editable row saves on Enter, every row with unsaved changes saves from the unsaved changes bar, and the
    // PR suffix saves on its own when it changes; a rename waits for the confirmation dialog. The row actions open the backup dialogs and the delete confirmations (dialogs outside the menu, like the
    // teleported Livewire dialogs).
    import { untrack } from 'svelte';
    import { router } from '@inertiajs/svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Helper from '@/components/ui/Helper.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import { toast } from '@/lib/toast';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import CreateSchedule from '@/components/volume-backups/CreateSchedule.svelte';
    import { submitConfirmation, type ConfirmationPayload } from '@/lib/confirmation';
    import { portal } from '@/lib/portal';
    import { trapFocus } from '@/lib/focusTrap';
    import { configurationChangedReload, sectionRequest } from '../../section';
    import type { StorageBlock, StorageUrls, VolumeRow } from './types';

    let { block, urls }: { block: StorageBlock; urls: StorageUrls } = $props();

    const table = $derived(block.volumes);
    const gridClass = $derived(table.supportsPreviewSuffix ? 'volumes-table-grid-with-pr' : (table.showActionsColumn ? 'volumes-table-grid' : 'volumes-table-grid-readonly'));
    const prSuffixHelper = 'Adds -pr-N to the storage name or path so each preview uses isolated data. Disabling it shares production data with previews.';

    type RowForm = { name: string; mountPath: string; isPreviewSuffixEnabled: boolean };
    // The editable state ($forms), from the props on each reload (refreshList()).
    let forms = $state<Record<number, RowForm>>(untrack(() => formsFrom(block.volumes.rows)));
    let errors = $state<Record<number, Record<string, string>>>({});
    let pendingRename = $state<{ storageId: number; from: string; to: string } | null>(null);
    let saving = $state(false);
    let backupRow = $state<VolumeRow | null>(null);
    let backupOpen = $state(false);
    let databaseBackupOpen = $state(false);
    let frequency = $state('');
    let deleteRow = $state<VolumeRow | null>(null);
    let deleteOpen = $state(false);
    let staleRow = $state<VolumeRow | null>(null);
    let staleOpen = $state(false);
    let checkingVolume = $state<number | null>(null);
    let driverRow = $state<VolumeRow | null>(null);
    let driverOpen = $state(false);

    // The saved rows that `forms` started from: a reload keeps the unsaved name and mount path edits of the other rows.
    let savedRows = untrack(() => block.volumes.rows);
    $effect(() => {
        const rows = block.volumes.rows;
        untrack(() => {
            const previous = forms;
            const next = formsFrom(rows);
            for (const row of rows) {
                const before = savedRows.find((item) => item.id === row.id);
                const form = previous[row.id];
                if (before && form && (form.name !== before.name || form.mountPath !== before.mountPath)) {
                    next[row.id] = { ...next[row.id], name: form.name, mountPath: form.mountPath };
                }
            }
            savedRows = rows;
            forms = next;
        });
    });

    function formsFrom(rows: VolumeRow[]): Record<number, RowForm> {
        return Object.fromEntries(rows.map((row) => [row.id, { name: row.name, mountPath: row.mountPath, isPreviewSuffixEnabled: row.isPreviewSuffixEnabled }]));
    }

    function isChanged(row: VolumeRow): boolean {
        const form = forms[row.id];

        return !row.isReadOnly && form !== undefined && (form.name !== row.name || form.mountPath !== row.mountPath);
    }

    // The dirty expression of the x-unsaved-bar of all.blade.php.
    const dirty = $derived(table.rows.some((row) => isChanged(row)));

    function hasBackupAction(row: VolumeRow): boolean {
        return block.canUpdate && ((table.showBackupAction && !row.isShared) || table.isBackupSolutionAvailable);
    }

    /**
     * All::submit(): the rows in order; a rename stops the save until it is confirmed. One row on Enter, or every row
     * with unsaved changes (the unsaved changes bar).
     */
    async function submit(rows: VolumeRow[], confirmedRename: { storageId: number; from: string; to: string } | null = null): Promise<void> {
        if (rows.length === 0) {
            return;
        }
        saving = true;
        try {
            const result = await sectionRequest<{ pendingRename?: { storageId: number; from: string; to: string } }>(urls.updateVolume, {
                target: block.target,
                forms: rows.map((row) => ({
                    id: row.id,
                    name: forms[row.id].name,
                    mountPath: forms[row.id].mountPath,
                    isPreviewSuffixEnabled: forms[row.id].isPreviewSuffixEnabled,
                })),
                confirmedRename,
            }, { reload: [] });
            // The errors of `forms.<index>.<field>` belong to the row at that index.
            errors = Object.fromEntries(rows.map((row, index) => [row.id, Object.fromEntries(Object.entries(result.errors)
                .filter(([key]) => key.startsWith(`forms.${index}.`))
                .map(([key, message]) => [key.slice(`forms.${index}.`.length), message]))]));
            if (result.body?.pendingRename) {
                pendingRename = result.body.pendingRename;
                // The rows before the rename are saved.
                router.reload({ only: configurationChangedReload });
                return;
            }
            pendingRename = null;
            if (result.ok) {
                router.reload({ only: configurationChangedReload });
            }
        } finally {
            saving = false;
        }
    }

    const saveChanged = (): Promise<void> => submit(table.rows.filter((row) => isChanged(row)));

    // All::instantSave(): only the PR suffix, so unsaved name or mount path edits stay unsaved.
    async function savePreviewSuffix(row: VolumeRow, enabled: boolean): Promise<void> {
        const result = await sectionRequest(urls.previewSuffix, { target: block.target, id: row.id, isPreviewSuffixEnabled: enabled }, { reload: [] });
        if (result.ok) {
            router.reload({ only: configurationChangedReload });
        }
    }

    // cancelRename(): the saved name comes back.
    function cancelRename(): void {
        if (pendingRename) {
            const row = table.rows.find((item) => item.id === pendingRename?.storageId);
            if (row && forms[row.id]) {
                forms[row.id].name = row.name;
            }
        }
        pendingRename = null;
    }

    async function confirmStaleRemoval(row: VolumeRow) {
        if (checkingVolume !== null || !urls.volumeUsage) return;
        checkingVolume = row.id;
        try {
            const result = await sectionRequest<{ usage: Record<number, string[]> }>(urls.volumeUsage, { target: block.target }, { reload: [] });
            if (!result.ok) return;
            const containers = result.body?.usage?.[row.id];
            if (!containers) {
                toast('error', 'Storage changed', 'Reload the page to see the current volume entries.');
                return;
            }
            staleRow = { ...row, usedByContainers: containers };
            staleOpen = true;
        } finally {
            checkingVolume = null;
        }
    }

    function remove(row: VolumeRow | null, payload: ConfirmationPayload): ReturnType<typeof submitConfirmation> {
        return submitConfirmation(urls.deleteVolume, payload, { only: configurationChangedReload, data: { target: block.target, id: row?.id } });
    }

    async function createDatabaseBackup(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        const sent = frequency;
        databaseBackupOpen = false;
        frequency = '';
        if (!table.databaseBackupUrl) {
            return;
        }
        const result = await sectionRequest<{ redirect?: string }>(table.databaseBackupUrl, { frequency: sent }, { reload: [] });
        if (result.ok && result.body?.redirect) {
            router.visit(result.body.redirect);
        }
    }

    function trap(node: HTMLElement): { destroy(): void } {
        return { destroy: trapFocus(node) };
    }
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && pendingRename && cancelRename()} />

{#snippet empty()}<span></span>{/snippet}

{#snippet backupBadge(row: VolumeRow)}
    <div class="volumes-col-backup flex items-center justify-center gap-1.5">
        <span class="volumes-mobile-label volumes-field-label">Backup</span>
        {#if row.backup.enabled}
            {#if row.backup.url}
                <a href={row.backup.url} class={['table-badge underline-offset-2 hover:underline', row.backup.s3 && 'table-badge-success']}
                    title="Volume backup is enabled"
                    aria-label={row.backup.s3 ? 'Backups are saved to S3' : 'Backups are stored locally only'}>
                    {row.backup.s3 ? 'S3' : 'Local'}
                </a>
            {:else}
                <span class={['table-badge', row.backup.s3 && 'table-badge-success']} title="Volume backup is enabled"
                    aria-label={row.backup.s3 ? 'Backups are saved to S3' : 'Backups are stored locally only'}>
                    {row.backup.s3 ? 'S3' : 'Local'}
                </span>
            {/if}
        {:else}
            <span class="data-table-cell-dash">-</span>
        {/if}
    </div>
{/snippet}

{#snippet sourceCell(row: VolumeRow)}
    {#if table.hasSourcePaths}
        <div class="volumes-cell-source min-w-0">
            <span class="volumes-mobile-label volumes-field-label">Source Path</span>
            {#if row.hostPath}
                <Input ariaLabel="Source Path" value={row.hostPath} readonly />
            {:else}
                <span class="data-table-cell-dash">-</span>
            {/if}
        </div>
    {/if}
{/snippet}

{#snippet prSuffixListbox(row: VolumeRow)}
    {@const form = forms[row.id]}
    <Listbox id={`forms.${row.id}.isPreviewSuffixEnabled`} portal disabled={!block.canUpdate}
        value={form.isPreviewSuffixEnabled ? 'true' : 'false'}
        options={[{ value: 'true', label: 'Add suffix' }, { value: 'false', label: 'Share volume' }]}
        onchange={(value) => { form.isPreviewSuffixEnabled = value === 'true'; return savePreviewSuffix(row, value === 'true'); }} />
{/snippet}

{#snippet prLabel()}
    <div class="volumes-mobile-label volumes-field-label flex items-center gap-1.5">
        <span>PR suffix</span>
        <Helper helper={prSuffixHelper} />
    </div>
{/snippet}

<div class="flex w-full flex-col">
    {#if block.isCompose}
        <div class="border-b border-neutral-200 px-4 py-3 text-[13px] leading-5 text-amber-800 dark:border-white/[0.08] dark:text-amber-300/90">
            Docker Compose volume mounts are read-only here. Edit the compose file and reload it to change volumes.
        </div>
    {/if}

    {#if table.rows.length > 0}
        <div class="data-table w-full">
            <div class={['data-table-header', gridClass, table.hasSourcePaths && 'has-source']}>
                <span>Storage Name</span>
                {#if table.hasSourcePaths}
                    <span>Source Path</span>
                {/if}
                <span>Destination Path</span>
                {#if table.supportsPreviewSuffix}
                    <div class="volumes-col-pr flex items-center gap-1.5">
                        <span>PR suffix</span>
                        <Helper helper={prSuffixHelper} />
                    </div>
                {/if}
                <span class="volumes-col-backup text-center">Backup</span>
                {#if table.showActionsColumn}
                    <span class="volumes-col-actions text-right">Actions</span>
                {/if}
            </div>

            {#each table.rows as row (row.id)}
                {@const form = forms[row.id]}
                {#if form}
                    {#if row.isReadOnly}
                        <div class="env-table-item">
                            <div class={['data-table-row', gridClass, table.hasSourcePaths && 'has-source', 'text-[13px] text-neutral-700 dark:text-fg-dim']}>
                                <div class="volumes-cell-name min-w-0">
                                    <span class="volumes-mobile-label volumes-field-label">Storage Name</span>
                                    <div class="flex min-w-0 items-center gap-2">
                                        <span class="min-w-0 truncate text-[13px] font-medium text-neutral-950 dark:text-fg" title={row.name}>{row.name}</span>
                                    </div>
                                    {#if row.replacedExternalVolume}
                                        <span class="block text-xs text-amber-800 dark:text-amber-300/90">
                                            Replaces the external volume '{row.replacedExternalVolume}'. Copy the data into the external volume, then delete this entry to use it.
                                        </span>
                                    {/if}
                                    {#if row.replacedHostPath}
                                        <span class="block text-xs text-amber-800 dark:text-amber-300/90">
                                            Stays in use, so its data does not move. The variable in the Compose file gives the host path '{row.replacedHostPath}'. Copy the data to that path, then delete this entry to use it.
                                        </span>
                                    {/if}
                                    {#if row.ignoresDriverOptions}
                                        <span class="block text-xs text-amber-800 dark:text-amber-300/90">
                                            Coolify does not apply the driver options of this volume because it was created before they were supported. To apply them: stop the resource, back up any data you need, delete this entry together with the Docker volume, then redeploy.
                                        </span>
                                    {/if}
                                </div>

                                {@render sourceCell(row)}

                                <div class="volumes-cell-dest min-w-0">
                                    <span class="volumes-mobile-label volumes-field-label">Destination Path</span>
                                    <span class="block min-w-0 truncate text-[13px] text-neutral-950 dark:text-fg" title={row.mountPath}>{row.mountPath}</span>
                                </div>

                                {#if table.supportsPreviewSuffix}
                                    <div class="volumes-col-pr min-w-0">
                                        {@render prLabel()}
                                        {#if block.canUpdate}
                                            {@render prSuffixListbox(row)}
                                        {:else}
                                            <span>{row.isPreviewSuffixEnabled ? 'Add suffix' : 'Share volume'}</span>
                                        {/if}
                                    </div>
                                {/if}

                                {@render backupBadge(row)}

                                {#if table.showBackupAction}
                                    <div class="volumes-col-actions volumes-cell-actions flex flex-nowrap items-center justify-end gap-1.5">
                                        {#if checkingVolume === row.id}
                                            <Loading compact aria-label="Checking volume usage" />
                                        {:else if block.canUpdate && !table.isComposeOrService && !row.canDeleteStale && !row.canDeleteToApplyDriverOptions}
                                            <button type="button" class="icon-button shrink-0" title="Configure volume backup"
                                                aria-label={`Configure backup for ${row.name}`} onclick={() => { backupRow = row; backupOpen = true; }}>
                                                <Reicon name="database" class="size-3.5" />
                                            </button>
                                        {:else if block.canUpdate || row.canDeleteStale || row.canDeleteToApplyDriverOptions}
                                            <RowActions label="Storage actions">
                                                {#if block.canUpdate}
                                                    <RowAction onclick={() => { backupRow = row; backupOpen = true; }}>Backup</RowAction>
                                                {/if}
                                                {#snippet danger()}
                                                    {#if row.canDeleteStale || row.canDeleteToApplyDriverOptions || (block.canUpdate && table.isComposeOrService)}
                                                        {#if row.canDeleteStale}
                                                            <RowAction disabled={checkingVolume !== null} onclick={() => confirmStaleRemoval(row)}>Delete stale entry</RowAction>
                                                        {/if}
                                                        {#if row.canDeleteToApplyDriverOptions}
                                                            <RowAction onclick={() => { driverRow = row; driverOpen = true; }}>Delete</RowAction>
                                                        {/if}
                                                        {#if !row.canDeleteStale && !row.canDeleteToApplyDriverOptions}
                                                            <button type="button" role="menuitem" aria-disabled="true" class="listbox-option justify-start! listbox-option-disabled"
                                                                data-tooltip="Remove this volume from the Docker Compose file first, then delete it here."
                                                                data-tooltip-wrap>Delete</button>
                                                        {/if}
                                                    {/if}
                                                {/snippet}
                                            </RowActions>
                                        {:else}
                                            <span class="text-neutral-400 dark:text-fg-faint">—</span>
                                        {/if}
                                    </div>
                                {/if}
                            </div>
                        </div>
                    {:else}
                        <form class="env-table-item" onsubmit={(event) => { event.preventDefault(); void submit([row]); }}>
                            <div class={['data-table-row', gridClass, table.hasSourcePaths && 'has-source']}>
                                <div class="volumes-cell-name min-w-0">
                                    <span class="volumes-mobile-label volumes-field-label">Storage Name</span>
                                    <div class="flex min-w-0 items-center gap-2">
                                        {#if row.isExternal}
                                            <span class="min-w-0 truncate text-[13px] font-medium text-neutral-950 dark:text-fg" title={row.name}>{row.name}</span>
                                            <Helper helper="Existing Docker volume. Coolify does not delete, rename, or copy it." />
                                        {:else}
                                            <div class="min-w-0 flex-1">
                                                <Input id={`forms.${row.id}.name`} required readonly={row.isShared} bind:value={form.name}
                                                    error={errors[row.id]?.name} />
                                            </div>
                                        {/if}
                                    </div>
                                    {#if row.sqlite}
                                        <a href={row.sqlite.href}
                                            class="block text-xs text-neutral-500 underline underline-offset-2 hover:text-black dark:text-fg-dim dark:hover:text-fg">SQLite
                                            database {row.sqlite.name}</a>
                                    {/if}
                                </div>

                                {@render sourceCell(row)}

                                <div class="volumes-cell-dest min-w-0">
                                    <span class="volumes-mobile-label volumes-field-label">Destination Path</span>
                                    <Input id={`forms.${row.id}.mountPath`} required placeholder="/path/in/container" bind:value={form.mountPath}
                                        error={errors[row.id]?.mountPath} />
                                </div>

                                {#if table.supportsPreviewSuffix}
                                    <div class="volumes-col-pr min-w-0">
                                        {@render prLabel()}
                                        {@render prSuffixListbox(row)}
                                    </div>
                                {/if}

                                {@render backupBadge(row)}

                                <div class="volumes-col-actions volumes-cell-actions flex flex-nowrap items-center justify-end gap-1.5">
                                    <button type="submit" class="sr-only" tabindex="-1" aria-hidden="true">Save</button>
                                    {#if row.isShared && !hasBackupAction(row)}
                                        <span class="data-table-cell-dash">-</span>
                                    {:else}
                                        <RowActions label="Storage actions">
                                            {#if block.canUpdate}
                                                {#if table.showBackupAction && !row.isShared}
                                                    <RowAction onclick={() => { backupRow = row; backupOpen = true; }}>Backup</RowAction>
                                                {:else if table.isBackupSolutionAvailable && table.databaseBackupUrl}
                                                    <RowAction onclick={() => (databaseBackupOpen = true)}>Backup</RowAction>
                                                {/if}
                                            {/if}
                                            {#snippet danger()}
                                                {#if !row.isShared}
                                                    <RowAction onclick={() => { deleteRow = row; deleteOpen = true; }}>Delete</RowAction>
                                                {/if}
                                            {/snippet}
                                        </RowActions>
                                    {/if}
                                </div>
                            </div>
                        </form>
                    {/if}
                {/if}
            {/each}
        </div>
    {/if}

    {#if block.canUpdate}
        <UnsavedBar {dirty} {saving} onsave={saveChanged} onreset={() => (forms = formsFrom(table.rows))} />
    {/if}
</div>

{#if block.backupCreate}
    <ModalInput title="Configure Volume Backup" bind:open={backupOpen} content={empty} onclose={() => (backupRow = null)}>
        {#if backupRow}
            {#key backupRow.id}
                <CreateSchedule create={block.backupCreate} lockedTarget={`volume:${backupRow.id}`} />
            {/key}
        {/if}
    </ModalInput>
{/if}

{#if table.databaseBackupUrl}
    <ModalInput title="New Scheduled Backup" bind:open={databaseBackupOpen} content={empty}>
        <form class="application-settings-form flex w-full flex-col gap-4" onsubmit={createDatabaseBackup}>
            <Input placeholder="0 0 * * * or daily" id="frequency" bind:value={frequency}
                helper="You can use every_minute, hourly, daily, weekly, monthly, yearly or a cron expression." label="Frequency" required />
            <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                <Button type="submit" isHighlighted>
                    Add schedule
                </Button>
            </div>
        </form>
    </ModalInput>
{/if}

<ModalConfirmation title="Confirm persistent storage deletion?" buttonFullWidth trigger={empty} bind:open={deleteOpen}
    actions={[
        'The volume mount will be removed from this resource.',
        deleteRow?.isExternal
            ? 'The existing Docker volume and its data stay on the server.'
            : 'The Docker volume and its data stay on the server. Delete the volume on the server if you no longer need it.',
    ]}
    warningMessage="The resource no longer has access to this volume after the next deployment."
    confirmationText={deleteRow?.name ?? ''}
    confirmationLabel="Please confirm the execution of the actions by entering the Storage Name below"
    shortConfirmationLabel="Storage Name" onsubmit={(payload) => remove(deleteRow, payload)} />

<ModalConfirmation title="Remove stale volume entry?" buttonFullWidth trigger={empty} bind:open={staleOpen}
    checkboxes={[{ id: 'deleteDockerVolume', label: 'Also permanently delete the Docker volume and all its data.', defaultWarning: 'The Docker volume and its data will not be deleted.' }]}
    actions={[
        'This removes only the stale volume entry from Coolify.',
        staleRow?.replacedExternalVolume ? `The next deployment uses the external volume '${staleRow.replacedExternalVolume}' instead of this volume.` : null,
        staleRow?.replacedHostPath ? `The next deployment mounts the host path '${staleRow.replacedHostPath}' instead of this volume. Coolify does not copy the data.` : null,
    ].filter((action): action is string => action !== null)}
    warningMessage={staleRow && staleRow.usedByContainers.length > 0
        ? `This volume is still in use by: ${staleRow.usedByContainers.join(', ')}. After you delete this entry, the next deployment starts the resource without the data in this volume. Back up the data first if you need it.`
        : null}
    confirmationText={staleRow?.name ?? ''}
    confirmationLabel="Please confirm by entering the Storage Name below"
    shortConfirmationLabel="Storage Name" onsubmit={(payload) => remove(staleRow, payload)} />

<ModalConfirmation title="Delete volume entry to apply driver options?" buttonFullWidth trigger={empty} bind:open={driverOpen}
    checkboxes={[{
        id: 'deleteDockerVolume',
        label: 'Permanently delete the Docker volume and all data in it. The next deployment creates the volume again with the driver options.',
        defaultWarning: 'The Docker volume and its data stay on the server. The driver options are not applied, because Docker keeps using the existing volume.',
    }]}
    actions={['Remove the storage entry from Coolify.']}
    warningMessage="Stop the resource first: Docker cannot delete a volume that a running container uses. If the volume contains data you need, use Backup before you delete it."
    confirmationText={driverRow?.name ?? ''}
    confirmationLabel="Please confirm by entering the Storage Name below"
    shortConfirmationLabel="Storage Name" onsubmit={(payload) => remove(driverRow, payload)} />

{#if pendingRename}
    {@const rename = pendingRename}
    <div use:portal class="fixed inset-0 z-99 flex min-h-full items-center justify-center overflow-y-auto p-4">
        <div class="absolute inset-0 bg-black/50 backdrop-blur-[2px]"></div>
        <div use:trap role="dialog" aria-modal="true"
            class="application-settings-form application-settings-section relative w-full lg:min-w-[36rem] lg:max-w-2xl"
            style="box-shadow: 0 0 0 1px var(--coollabs-hairline), var(--shadow-modal)">
            <header>
                <h3>Change the volume name?</h3>
                <button type="button" aria-label="Close" onclick={cancelRename}
                    class="flex size-7 items-center justify-center rounded-md text-neutral-500 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg">
                    <Reicon name="x" />
                </button>
            </header>
            <div class="application-settings-section-body">
                <Callout type="warning" title="The data does not move to the new volume" class="mb-4">
                    <ul class="mt-2 ml-4 list-disc">
                        <li>Changing the name does not rename or move the Docker volume.</li>
                        <li>After the next restart or deployment, the resource uses the Docker volume <strong>{rename.to}</strong>. If that volume does not exist, Docker creates it empty.</li>
                        <li>Your data stays in <strong>{rename.from}</strong>. Coolify does not copy it, and does not delete it when you delete this resource.</li>
                        <li>To keep your data, stop the resource and copy the data into the new volume before you start it again.</li>
                    </ul>
                </Callout>

                <div class="mt-4 flex flex-wrap justify-end gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                    <Button onclick={cancelRename}>
                        Cancel
                    </Button>
                    <Button isError onclick={() => {
                        const row = table.rows.find((item) => item.id === rename.storageId);
                        pendingRename = null;
                        if (row) {
                            void submit([row], rename);
                        }
                    }}>
                        Change Volume Name
                    </Button>
                </div>
            </div>
        </div>
    </div>
{/if}
