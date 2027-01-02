<script lang="ts">
    // livewire/project/database/import-form.blade.php (Livewire Project\Database\ImportForm): the restore options, the
    // command preview, the sources (a server path, an upload to Coolify or to the upload storage of the instance, a file
    // in a backup storage), the password-confirmed
    // restore, and the output of the running restore. The server (DatabaseImportController) validates every input
    // again; the checked file is client state here, like the entangled Alpine state of the Livewire form.
    import { untrack } from 'svelte';
    import ActivityLog from '@/components/server/ActivityLog.svelte';
    import { requestJson } from '@/lib/http';
    import { sectionRequest } from '@/components/resource/section';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ProcessDialog from '@/components/ui/ProcessDialog.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import type { ConfirmationPayload, ConfirmationResult } from '@/lib/confirmation';
    import { toast } from '@/lib/toast';
    import type { DatabaseImportForm, DatabaseImportOptions } from './types';
    import { uploadInChunks } from '../../../chunked-upload.js';
    import { uploadPartsToS3 } from '../../../s3-part-upload.js';

    let { form }: { form: DatabaseImportForm } = $props();

    const dbType = $derived(form.dbType);
    const canUpdate = $derived(form.canUpdate);

    // The restore options (ImportForm::$dumpAll, ...).
    let dumpAll = $state(false);
    let replaceExisting = $state(false);
    let keepOwners = $state(false);
    let restoreMysqlUsers = $state(false);
    let sqliteDatabase = $state<string | null>(untrack(() => form.sqliteDatabase));
    let postgresDatabase = $state('');
    let createDatabase = $state(false);
    const target = $derived(!dumpAll && ['standalone-postgresql', 'postgresql'].includes(dbType) ? postgresDatabase.trim() || null : null);
    const restoreActions = $derived(dumpAll
        ? ['The backup replaces all databases on this database server.']
        : [
            'The backup is restored into ' + (target || sqliteDatabase || 'the configured database') + '.',
            ...(target && createDatabase ? ['Coolify creates the database if it does not exist.'] : []),
            ...(replaceExisting ? ['The backup replaces existing data.'] : []),
        ]);
    let command = $state(untrack(() => form.command));
    let showCommand = $state(false);

    let restoreType = $state<'file' | 's3' | null>(null);

    // File: a server path, an upload to Coolify, or an upload to the upload storage of the instance (s3-upload).
    // fileSource is set only after a check or a completed upload.
    let customLocation = $state('');
    let fileSource = $state<'upload' | 's3-upload' | 'server' | null>(null);
    let filename = $state<string | null>(null);
    let filesize = $state<string | null>(null);
    let uploading = $state(false);
    let uploadProgress = $state(0);
    let uploadController: AbortController | null = null;
    // ImportForm::$s3UploadId: the upload to the upload storage that this form started.
    let s3UploadId: string | null = null;
    let error = $state(false);
    let checkingFile = $state(false);
    let dragging = $state(false);

    // Storage.
    let s3StorageId = $state<number | null>(null);
    let s3Path = $state('');
    let s3FileSize = $state<number | null>(null);
    let s3SizeText = $state('');
    let checkingS3 = $state(false);

    // The output of the running restore (x-process-dialog with the activity monitor).
    let processOpen = $state(false);
    let activityUrl = $state<string | null>(null);

    const storageOptions = $derived(form.storages.map((storage) => ({
        value: storage.id,
        label: (storage.name ?? '') + (storage.description ? ` - ${storage.description}` : ''),
    })));

    function options(): DatabaseImportOptions {
        return { dumpAll, replaceExisting, keepOwners, restoreMysqlUsers, sqliteDatabase, postgresDatabase: target, createDatabase: !!target && createDatabase };
    }

    // ImportForm::refreshRestoreCommandText() after each option change.
    let commandRequest = 0;
    async function refreshCommand(): Promise<void> {
        const request = ++commandRequest;
        const params = new URLSearchParams();
        for (const [key, value] of Object.entries(options())) {
            if (typeof value === 'boolean') {
                params.set(key, value ? '1' : '0');
            } else if (value !== null) {
                params.set(key, value);
            }
        }
        const body = await requestJson<{ command: string; sqliteDatabase: string | null }>(`${form.urls.command}?${params}`);
        if (body && request === commandRequest) {
            command = body.command;
            sqliteDatabase = body.sqliteDatabase;
        }
    }

    function setSqliteDatabase(value: string | null | undefined): void {
        if (value !== undefined && value !== null) {
            sqliteDatabase = value;
        }
        void refreshCommand();
    }

    // ImportForm::checkFile().
    async function checkFile(): Promise<void> {
        if (!customLocation) {
            return;
        }
        checkingFile = true;
        const path = customLocation;
        const result = await sectionRequest<{ ok?: boolean; sqliteDatabase?: string | null }>(form.urls.checkFile, { path }, { reload: [] });
        checkingFile = false;
        if (result.ok && result.body?.ok) {
            filename = path;
            fileSource = 'server';
            void discardS3Upload();
            setSqliteDatabase(result.body.sqliteDatabase);
        }
    }

    // ImportForm::discardS3Upload(): the upload to the upload storage that was not imported.
    async function discardS3Upload(): Promise<void> {
        const uploadId = s3UploadId;
        s3UploadId = null;
        if (uploadId) {
            await sectionRequest(form.urls.s3UploadAbort, { uploadId }, { reload: [] });
        }
    }

    // updatedCustomLocation(): a changed path must be checked again.
    function onCustomLocationInput(): void {
        if (fileSource === 'server') {
            fileSource = null;
        }
    }

    // The upload drop zone of the Livewire form: upload() picks the target like its Alpine upload().
    function upload(file: File | undefined): void {
        if (!file || uploading) {
            return;
        }
        void (form.uploadsToS3 ? uploadToS3(file) : uploadToServer(file));
    }

    // uploadToServer(): window.uploadInChunks to the route upload.backup, then selectUploadedFile().
    async function uploadToServer(file: File): Promise<void> {
        const controller = new AbortController();
        uploadController = controller;
        uploading = true;
        uploadProgress = 0;
        error = false;
        filename = null;
        filesize = null;
        customLocation = '';
        try {
            await uploadInChunks(form.urls.upload, file, {
                onProgress: (value: number) => (uploadProgress = value),
                signal: controller.signal,
            });
            filename = file.name;
            filesize = (file.size / 1024 / 1024).toFixed(2) + ' MB';
            const result = await sectionRequest<{ ok?: boolean; sqliteDatabase?: string | null }>(form.urls.selectUpload, { name: file.name }, { reload: [] });
            if (result.ok && result.body?.ok) {
                fileSource = 'upload';
                customLocation = '';
                void discardS3Upload();
                setSqliteDatabase(result.body.sqliteDatabase);
            } else {
                fileSource = null;
            }
        } catch (exception) {
            error = true;
            toast('error', 'Error', exception instanceof Error ? exception.message : 'Upload failed.');
        } finally {
            uploading = false;
            uploadController = null;
        }
    }

    // uploadToS3(): startS3Upload(), the parts to the presigned URLs, then completeS3Upload(), or abortS3Upload().
    async function uploadToS3(file: File): Promise<void> {
        const controller = new AbortController();
        uploadController = controller;
        uploading = true;
        uploadProgress = 0;
        error = false;
        filename = null;
        filesize = null;
        // startS3Upload() discards the previous upload and clears the selected file.
        const previousUploadId = s3UploadId;
        s3UploadId = null;
        fileSource = null;
        let started = false;
        try {
            const start = await sectionRequest<{ ok?: boolean; uploadId?: string; partSize?: number; parts?: { number: number; url: string }[] }>(
                form.urls.s3UploadStart, { filename: file.name, size: file.size, previousUploadId }, { reload: [] },
            );
            if (!start.ok || !start.body?.ok || !start.body.uploadId || !start.body.parts || !start.body.partSize) {
                if (Object.keys(start.errors).length) {
                    toast('error', 'Error', Object.values(start.errors)[0]);
                }
                return;
            }
            started = true;
            s3UploadId = start.body.uploadId;
            await uploadPartsToS3(file, { partSize: start.body.partSize, parts: start.body.parts }, {
                onProgress: (value: number) => (uploadProgress = value),
                signal: controller.signal,
            });
            const result = await sectionRequest<{ ok?: boolean; name?: string; sizeText?: string; sqliteDatabase?: string | null }>(
                form.urls.s3UploadComplete, { uploadId: s3UploadId }, { reload: [] },
            );
            if (result.ok && result.body?.ok) {
                fileSource = 's3-upload';
                filename = result.body.name ?? file.name;
                filesize = result.body.sizeText ?? null;
                customLocation = '';
                setSqliteDatabase(result.body.sqliteDatabase);
            } else {
                // completeS3Upload() discarded the upload.
                s3UploadId = null;
            }
        } catch (exception) {
            controller.abort();
            if (started) {
                await discardS3Upload();
            }
            toast('error', 'Error', exception instanceof Error ? exception.message : 'Upload failed.');
        } finally {
            uploading = false;
            uploadController = null;
        }
    }

    // updatedS3Path(): a non-empty path starts with a slash; a new path or storage must be checked again.
    function normalizeS3Path(): void {
        s3FileSize = null;
        const trimmed = s3Path.trim();
        if (trimmed !== '') {
            s3Path = trimmed.startsWith('/') ? trimmed : `/${trimmed}`;
        }
    }

    // ImportForm::checkS3File().
    async function checkS3File(): Promise<void> {
        normalizeS3Path();
        checkingS3 = true;
        const result = await sectionRequest<{ ok?: boolean; size?: number; sizeText?: string; sqliteDatabase?: string | null }>(
            form.urls.checkS3, { storageId: s3StorageId, path: s3Path }, { reload: [] },
        );
        checkingS3 = false;
        if (result.ok && result.body?.ok) {
            s3FileSize = result.body.size ?? null;
            s3SizeText = result.body.sizeText ?? '';
            setSqliteDatabase(result.body.sqliteDatabase);
        }
    }

    // runImport() and restoreFromS3(): the password confirmation, then the output of the restore.
    async function run(source: 'file' | 's3', payload: ConfirmationPayload): Promise<ConfirmationResult> {
        if (source === 'file' && fileSource === null) {
            toast('error', 'Error', 'Please select a file to import.');
            return true;
        }
        if (source === 's3' && s3FileSize === null) {
            toast('error', 'Error', 'Please check the file first by clicking "Check File".');
            return true;
        }
        // runImport() and restoreFromS3() discard an upload to the upload storage that is not imported.
        if (fileSource !== 's3-upload' || source === 's3') {
            void discardS3Upload();
        }
        const data = source === 'file'
            ? { source: fileSource, path: fileSource === 'server' ? customLocation : null, uploadId: fileSource === 's3-upload' ? s3UploadId : null }
            : { source: 's3', path: s3Path, storageId: s3StorageId };
        const result = await sectionRequest<{ ok?: boolean; activityId?: number; keepFile?: boolean }>(
            form.urls.run, { ...data, ...options(), password: payload.password }, { reload: [] },
        );
        if (result.errors.password) {
            return result.errors.password;
        }
        // A failed pre-check (container, server, file path) keeps the selected file, like ImportForm::runImport().
        if (source === 'file' && !result.body?.keepFile) {
            filename = null;
            if (fileSource === 's3-upload' && result.ok) {
                // The import cleanup deletes the file now.
                s3UploadId = null;
            }
            fileSource = null;
        }
        if (result.ok && result.body?.ok && result.body.activityId) {
            activityUrl = form.urls.activity.replace(/\/0$/, `/${result.body.activityId}`);
            processOpen = true;
        } else if (!result.ok && Object.keys(result.errors).length) {
            toast('error', 'Error', Object.values(result.errors)[0]);
        }

        return true;
    }

    const sourceCardClass = (active: boolean) => [
        'flex min-h-20 items-center gap-3 rounded-[10px] border p-3 text-left transition-colors',
        active
            ? 'border-coollabs/35 bg-coollabs/[0.06] text-coollabs dark:border-brand-light/30 dark:bg-brand/[0.08] dark:text-brand-light'
            : 'border-neutral-200 bg-white hover:border-neutral-300 dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]',
    ];
</script>

<div>
    <div class="flex flex-col gap-6">
        <Callout type="danger" title="Restoring a backup changes database data">
            Review the source and import command before continuing. Existing objects can cause the import to fail unless replacement is enabled.
        </Callout>

        <section>
            <h3 class="text-sm font-semibold text-black dark:text-fg">Restore configuration</h3>
            <p class="mt-0.5 text-xs text-neutral-500 dark:text-fg-dim">Configure how the selected backup is applied to this database.</p>
            <div class="mt-4 space-y-4">
                {#if dbType === 'standalone-postgresql' && dumpAll}
                    <Callout type="warning" title="Full restore runs as a superuser">
                        Restoring all databases needs a PostgreSQL superuser (it recreates databases and roles), so Coolify cannot restrict it. Only use a backup you trust.
                        <span class="mt-1 block">The backup also replaces PostgreSQL administrator role passwords, including the destination administrator password. If the administrator password changes, update it in Coolify's database configuration after the restore.</span>
                    </Callout>
                {/if}
                {#if dbType === 'standalone-influxdb'}
                    <Callout type="warning" title="The restore replaces the bucket">
                        Coolify restores the backup into a temporary bucket first. When that succeeds, it deletes the configured bucket and renames the temporary bucket to its name. If the restore fails, the current bucket stays unchanged.
                    </Callout>
                {/if}
                {#if dbType === 'standalone-cassandra'}
                    <Callout type="warning" title="The restore replaces the keyspaces of the backup">
                        Coolify drops each keyspace that the backup contains, creates its schema again, and imports the data with nodetool. Other keyspaces stay unchanged. Cassandra keeps an automatic snapshot of each dropped keyspace in its data directory.
                    </Callout>
                {/if}
                {#if !['standalone-sqlite', 'standalone-influxdb', 'standalone-cassandra'].includes(dbType)}
                    <div class="max-w-sm">
                        <Listbox id="dumpAll" label="Backup contents" value={dumpAll ? 1 : 0} disabled={!canUpdate}
                            options={[
                                { value: 1, label: 'Backup contains all databases' },
                                { value: 0, label: 'Backup contains one database' },
                            ]}
                            onchange={(value) => { dumpAll = value === 1; void refreshCommand(); }} />
                    </div>
                {/if}
                {#if ['standalone-postgresql', 'postgresql'].includes(dbType) && !dumpAll}
                    <div class="max-w-sm">
                        <Input id="postgresDatabase" label="Restore into database" placeholder="POSTGRES_DB"
                            bind:value={postgresDatabase} disabled={!canUpdate} onchange={() => void refreshCommand()} />
                    </div>
                    {#if target}
                        <Checkbox id="createDatabase" label="Create the database if it does not exist" checked={createDatabase} disabled={!canUpdate}
                            onchange={(checked) => { createDatabase = checked; void refreshCommand(); }} />
                    {/if}
                    <div class="max-w-sm">
                        <Checkbox id="replaceExisting" label="Replace objects that already exist" checked={replaceExisting} disabled={!canUpdate}
                            helper="Archive backups: drops matching tables, functions, types, and other PostgreSQL objects before restoring them. SQL backups: recreates the database before the restore."
                            onchange={(checked) => { replaceExisting = checked; void refreshCommand(); }} />
                    </div>
                    <div class="max-w-sm">
                        <Checkbox id="keepOwners" label="Keep owners and privileges" checked={keepOwners} disabled={!canUpdate}
                            helper="Archive backups: restores object owners and GRANTs from the backup. Leave this off for backups from another server (for example Amazon RDS): its roles usually do not exist here, and the whole restore would be rolled back."
                            onchange={(checked) => { keepOwners = checked; void refreshCommand(); }} />
                    </div>
                {/if}
                {#if ['standalone-mysql', 'standalone-mariadb', 'mysql', 'mariadb'].includes(dbType) && dumpAll}
                    <div class="max-w-sm">
                        <Checkbox id="restoreMysqlUsers" label="Restore users and privileges (mysql system database)" checked={restoreMysqlUsers} disabled={!canUpdate}
                            helper="Off: the system databases (mysql, sys) of the backup are skipped, so this database keeps its own users and passwords. On: the users, passwords, and privileges of the backup replace the current ones."
                            onchange={(checked) => { restoreMysqlUsers = checked; void refreshCommand(); }} />
                    </div>
                    {#if restoreMysqlUsers}
                        <Callout type="warning" title="Restoring users changes passwords">
                            The backup replaces all users, passwords, and privileges, including the root password. After the next restart of the database, the passwords from the backup apply, so the credentials Coolify stores for this database, and its health check, may stop working.
                            <span class="mt-1 block">Update the passwords in Coolify's database configuration after the restore.</span>
                        </Callout>
                    {/if}
                {/if}
                {#if dbType === 'standalone-sqlite' && form.sqliteFiles.length > 0}
                    <div class="max-w-sm">
                        <Listbox id="sqliteDatabase" label="Restore into" value={sqliteDatabase} disabled={!canUpdate}
                            helper="The database file the backup replaces. Coolify preselects the file named in the backup file name."
                            options={form.sqliteFiles.map((file) => ({ value: file, label: file }))}
                            onchange={(value) => setSqliteDatabase(typeof value === 'string' ? value : null)} />
                    </div>
                {/if}
                {#if dbType === 'standalone-mongodb'}
                    <div class="max-w-sm">
                        <Input id="postgresDatabase" label="Restore into database" placeholder="POSTGRES_DB"
                            bind:value={postgresDatabase} disabled={!canUpdate} onchange={() => void refreshCommand()} />
                    </div>
                    {#if target}
                        <Checkbox id="createDatabase" label="Create the database if it does not exist" checked={createDatabase} disabled={!canUpdate}
                            onchange={(checked) => { createDatabase = checked; void refreshCommand(); }} />
                    {/if}
                    <div class="max-w-sm">
                        <Checkbox id="replaceExisting" label="Replace collections that already exist" checked={replaceExisting} disabled={!canUpdate}
                            helper="Drops each collection from the backup before restoring it. Without this option, documents that already exist are skipped."
                            onchange={(checked) => { replaceExisting = checked; void refreshCommand(); }} />
                    </div>
                {/if}
                <div>
                    <button type="button" onclick={() => (showCommand = !showCommand)} aria-expanded={showCommand}
                        class="inline-flex cursor-pointer items-center gap-1.5 text-xs font-medium text-neutral-500 hover:text-black dark:text-fg-dim dark:hover:text-fg">
                        <Reicon name="chevron-down" class={['size-3.5 transition-transform', showCommand ? '' : '-rotate-90']} />
                        <span>{showCommand ? 'Hide import command' : 'Show import command'}</span>
                    </button>
                    {#if showCommand}
                        <div class="mt-3">
                            <Textarea id="restoreCommandText" rows={10} readonly label="Import command" value={command} disabled={!canUpdate}
                                helper="Coolify detects the backup format (SQL, archive, gzip, bz2, xz, zip, or tar) before it changes the database." />
                        </div>
                    {/if}
                </div>
            </div>
        </section>

        <section class="border-t border-neutral-200 pt-6 dark:border-white/[0.06]">
            <h3 class="text-sm font-semibold text-black dark:text-fg">Backup source</h3>
            <p class="mt-0.5 text-xs text-neutral-500 dark:text-fg-dim">Choose a local file or a file in a backup storage.</p>
            <div class="mt-4 grid gap-3 sm:grid-cols-2">
                <button type="button" onclick={() => (restoreType = 'file')} class={sourceCardClass(restoreType === 'file')}>
                    <span class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 dark:bg-white/[0.06]">
                        <Reicon name="file" />
                    </span>
                    <span>
                        <span class="block text-[13px] font-semibold">File</span>
                        <span class="mt-0.5 block text-[11px] text-neutral-500 dark:text-fg-faint">Upload a
                            backup or use a server path.</span>
                    </span>
                </button>

                {#if form.storages.length > 0}
                    <button type="button" onclick={() => (restoreType = 's3')} class={sourceCardClass(restoreType === 's3')}>
                        <span class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 dark:bg-white/[0.06]">
                            <Reicon name="storages" />
                        </span>
                        <span>
                            <span class="block text-[13px] font-semibold">Storage</span>
                            <span class="mt-0.5 block text-[11px] text-neutral-500 dark:text-fg-faint">Download
                                a backup from a backup storage.</span>
                        </span>
                    </button>
                {/if}
            </div>

            {#if canUpdate && restoreType === 'file'}
                <div class="mt-4">
                    <form class="flex flex-col gap-3 sm:flex-row sm:items-end" onsubmit={(event) => { event.preventDefault(); void checkFile(); }}>
                        <div class="min-w-0 flex-1">
                            <Input id="customLocation" label="File path on the server" placeholder="/home/user/backup.sql.gz"
                                bind:value={customLocation} oninput={onCustomLocationInput} />
                        </div>
                        <Button type="submit" disabled={!customLocation} loading={checkingFile}>Check file</Button>
                    </form>

                    <div class="my-4 flex items-center gap-3 text-[10px] font-medium uppercase tracking-wide text-neutral-400 dark:text-fg-faint">
                        <span class="h-px flex-1 bg-neutral-200 dark:bg-white/[0.08]"></span>
                        or upload
                        <span class="h-px flex-1 bg-neutral-200 dark:bg-white/[0.08]"></span>
                    </div>

                    <div>
                        <!-- x-upload-drop-zone: a click or a drop selects the file. -->
                        <label class={['relative flex min-h-24 cursor-pointer flex-col items-center justify-center gap-1 rounded-lg border border-dashed border-neutral-300 bg-white p-4 text-center text-sm transition-colors has-[:focus-visible]:ring-1 has-[:focus-visible]:ring-accent dark:border-white/[0.12] dark:bg-white/[0.05]', uploading && 'pointer-events-none opacity-60', dragging && 'border-coollabs! dark:border-brand!']}
                            ondragover={(event) => { event.preventDefault(); dragging = true; }}
                            ondragleave={(event) => { event.preventDefault(); dragging = false; }}
                            ondrop={(event) => { event.preventDefault(); dragging = false; upload(event.dataTransfer?.files[0]); }}>
                            <span>Select or drop a backup file here.</span>
                            <span class="text-[11px] text-neutral-500 dark:text-fg-faint">{form.uploadsToS3 ? 'Maximum 10 GiB. Coolify deletes the uploaded file after the import, or after one day when it is not imported.' : 'Maximum 10 GiB.'}</span>
                            <input type="file" class="sr-only" aria-label="Backup file" disabled={uploading}
                                onchange={(event) => { upload(event.currentTarget.files?.[0]); event.currentTarget.value = ''; }} />
                        </label>
                        {#if uploading}
                            <div class="mt-3 flex items-center gap-3">
                                <div class="h-1.5 flex-1 overflow-hidden rounded-full bg-neutral-200 dark:bg-white/[0.08]">
                                    <div class="h-full rounded-full bg-coollabs dark:bg-brand" style:width={`${uploadProgress}%`}></div>
                                </div>
                                <span class="text-[11px] tabular-nums text-neutral-500 dark:text-fg-faint">{uploadProgress}%</span>
                                <Button onclick={() => uploadController?.abort()}>Cancel</Button>
                            </div>
                        {/if}
                    </div>

                    {#if filename && !error}
                        <div class="mt-4 flex flex-col gap-3 rounded-lg border border-neutral-200 bg-white p-3 dark:border-white/[0.08] dark:bg-white/[0.03] sm:flex-row sm:items-center sm:justify-between">
                            <div class="min-w-0">
                                <p class="truncate text-[12px] font-medium">{filename ?? 'N/A'}</p>
                                {#if filesize}
                                    <p class="mt-0.5 text-[11px] text-neutral-500 dark:text-fg-faint">{filesize}</p>
                                {/if}
                            </div>
                            <div class="shrink-0">
                                <ModalConfirmation title="Restore Database from File?" buttonTitle="Restore from file" isErrorButton actions={restoreActions}
                                    onsubmit={(payload) => run('file', payload)} />
                            </div>
                        </div>
                    {/if}
                </div>
            {/if}

            {#if canUpdate && form.storages.length > 0 && restoreType === 's3'}
                <div class="mt-4">
                    <div class="grid gap-4 sm:grid-cols-2">
                        <Listbox id="s3StorageId" label="Storage" options={storageOptions} placeholder="Select storage" value={s3StorageId}
                            onchange={(value) => { s3StorageId = typeof value === 'number' ? value : Number(value) || null; s3FileSize = null; }} />

                        <Input id="s3Path" label="File path"
                            helper="Path to the backup file in the storage, e.g., /backups/database-2025-01-15.gz"
                            placeholder="/backups/database-backup.gz" bind:value={s3Path}
                            onblur={normalizeS3Path}
                            onkeydown={(event) => { if (event.key === 'Enter') { event.preventDefault(); void checkS3File(); } }} />
                    </div>

                    <div class="mt-3 flex justify-end">
                        <Button disabled={!s3StorageId || !s3Path} loading={checkingS3} onclick={() => void checkS3File()}>
                            Check file
                        </Button>
                    </div>

                    {#if s3FileSize}
                        <div class="mt-4 flex flex-col gap-3 rounded-lg border border-neutral-200 bg-white p-3 dark:border-white/[0.08] dark:bg-white/[0.03] sm:flex-row sm:items-center sm:justify-between">
                            <div class="min-w-0">
                                <p class="truncate text-[12px] font-medium">{s3Path}</p>
                                <p class="mt-0.5 text-[11px] text-neutral-500 dark:text-fg-faint">{s3SizeText}</p>
                            </div>
                            <div class="shrink-0">
                                <ModalConfirmation title="Restore Database from Storage?" buttonTitle="Restore from storage" isErrorButton actions={restoreActions}
                                    onsubmit={(payload) => run('s3', payload)} />
                            </div>
                        </div>
                    {/if}
                </div>
            {/if}
        </section>
    </div>

    <ProcessDialog title="Database Restore Output" closeWithX size="xl" bind:open={processOpen} onclose={() => (activityUrl = null)}>
        {#snippet content()}
            <div class="flex h-full min-h-0 flex-col">
                <ActivityLog url={activityUrl} fullHeight />
            </div>
        {/snippet}
    </ProcessDialog>
</div>
