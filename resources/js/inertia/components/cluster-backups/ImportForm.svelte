<script lang="ts">
    // livewire/project/cluster-application/database-import.blade.php: the "Import backup" dialog of a cluster database. The
    // source is a file on the server of the database, an upload in chunks to Coolify (NodeDatabaseUploadController), or a file
    // in an S3 storage of the team. The server checks every input again when the import starts.
    import { router } from '@inertiajs/svelte';
    import type { Snippet } from 'svelte';
    import { sectionRequest } from '@/components/resource/section';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import UploadDropZone from '@/components/ui/UploadDropZone.svelte';
    import { submitConfirmation, type ConfirmationPayload, type ConfirmationResult } from '@/lib/confirmation';
    import { toast } from '@/lib/toast';
    import { uploadInChunks } from '../../../chunked-upload.js';
    import type { ImportProps } from './types';

    let { form, onqueued }: { form: ImportProps; onqueued: () => void } = $props();

    type Source = 'upload' | 's3' | 'server';

    let restoreType = $state<'file' | 's3' | null>(null);
    let dumpAll = $state(false);
    let serverPath = $state('');
    let serverFileSize = $state<string | null>(null);
    let s3StorageId = $state<ListboxValue>(null);
    let s3Path = $state('');
    let s3FileSize = $state<string | null>(null);
    let busy = $state<'server' | 's3' | 'discard' | null>(null);
    let uploading = $state(false);
    let progress = $state(0);
    let cancelUpload: (() => void) | null = null;

    const usesServerFile = $derived(form.canUseServerFile && form.nodeSupportsHostFile);
    const restoreActions = $derived([
        form.isPostgres && dumpAll
            ? 'All databases and roles in the backup are restored on this database server.'
            : 'The backup is imported into this running database.',
        'Data in the backup can replace the current data.',
    ]);

    async function upload(file: File): Promise<void> {
        if (uploading) {
            return;
        }
        const controller = new AbortController();
        cancelUpload = () => controller.abort();
        uploading = true;
        progress = 0;
        try {
            await uploadInChunks(form.urls.upload, file, {
                onProgress: (value: number) => (progress = value),
                signal: controller.signal,
            });
            await sectionRequest(form.urls.uploaded);
        } catch (error) {
            toast('error', 'Error', error instanceof Error ? error.message : 'Upload failed.');
        } finally {
            uploading = false;
            cancelUpload = null;
        }
    }

    async function discardUpload(): Promise<void> {
        busy = 'discard';
        await sectionRequest(form.urls.discard);
        busy = null;
    }

    async function checkServerFile(): Promise<void> {
        serverPath = serverPath.trim();
        serverFileSize = null;
        busy = 'server';
        const result = await sectionRequest<{ size?: string }>(form.urls.checkServer, { serverPath }, { reload: [] });
        busy = null;
        serverFileSize = result.body?.size ?? null;
    }

    // DatabaseImport::updatedS3Path(): a path starts with a slash, and a changed path must be checked again.
    function normalizeS3Path(): void {
        const trimmed = s3Path.trim();
        s3Path = trimmed === '' || trimmed.startsWith('/') ? trimmed : `/${trimmed}`;
    }

    async function checkS3File(): Promise<void> {
        normalizeS3Path();
        s3FileSize = null;
        busy = 's3';
        const result = await sectionRequest<{ size?: string }>(form.urls.checkS3, { s3StorageId, s3Path }, { reload: [] });
        busy = null;
        s3FileSize = result.body?.size ?? null;
    }

    function start(source: Source, payload: ConfirmationPayload): Promise<ConfirmationResult> {
        return submitConfirmation(form.urls.start, payload, {
            data: { source, dumpAll, s3StorageId, s3Path, serverPath },
            reload: ({ toast: answer }) => {
                if (answer?.type === 'success') {
                    onqueued();
                    router.reload({ only: ['sectionProps'] });
                }
            },
        });
    }

    function onEnter(event: KeyboardEvent, check: () => Promise<void>): void {
        if (event.key === 'Enter') {
            event.preventDefault();
            void check();
        }
    }

    const sourceClass = (active: boolean): (string | false)[] => [
        'flex min-h-20 items-center gap-3 rounded-[10px] border p-3 text-left transition-colors',
        active
            ? 'border-coollabs/35 bg-coollabs/[0.06] text-coollabs dark:border-brand-light/30 dark:bg-brand/[0.08] dark:text-brand-light'
            : 'border-neutral-200 bg-white hover:border-neutral-300 dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]',
    ];
</script>

{#snippet sourceCard(type: 'file' | 's3', icon: string, title: string, text: string)}
    <button type="button" onclick={() => (restoreType = type)} class={sourceClass(restoreType === type)}>
        <span class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 dark:bg-white/[0.06]">
            <Reicon name={icon} class="size-4" />
        </span>
        <span>
            <span class="block text-[13px] font-semibold">{title}</span>
            <span class="mt-0.5 block text-[11px] text-neutral-500 dark:text-fg-faint">{text}</span>
        </span>
    </button>
{/snippet}

{#snippet fileCard(name: string, text: string, actions: Snippet)}
    <div class="mt-4 flex flex-col gap-3 rounded-lg border border-neutral-200 bg-white p-3 dark:border-white/[0.08] dark:bg-white/[0.03] sm:flex-row sm:items-center sm:justify-between">
        <div class="min-w-0">
            <p class="truncate text-[12px] font-medium">{name}</p>
            <p class="mt-0.5 text-[11px] text-neutral-500 dark:text-fg-faint">{text}</p>
        </div>
        {@render actions()}
    </div>
{/snippet}

<div class="flex min-w-0 flex-col gap-6">
    <div class="flex flex-col gap-4">
        <p class="text-sm text-neutral-500 dark:text-fg-dim">Restore a backup file into this database. The database must be running.</p>
        {#if !form.nodeSupportsImport}
            <Callout type="warning" title="Imports are not available">
                The server of this database does not support imports. Upgrade Sentinel on the server, then try again.
            </Callout>
        {:else}
            <div class="flex flex-col gap-6">
                <Callout type="danger" title="Restoring a backup changes database data">
                    Review the source before continuing. Existing objects can cause the import to fail.
                </Callout>

                <section>
                    <h3 class="text-sm font-semibold text-black dark:text-fg">Restore configuration</h3>
                    <p class="mt-0.5 text-xs text-neutral-500 dark:text-fg-dim">Configure how the selected backup is applied to this database.</p>
                    <div class="mt-4 space-y-4">
                        {#if form.isPostgres && dumpAll}
                            <Callout type="warning" title="Full restore runs as a superuser">
                                Restoring all databases needs a PostgreSQL superuser (it recreates databases and roles), so Coolify cannot restrict it. Only use a backup you trust.
                                <span class="mt-1 block">The backup also replaces PostgreSQL administrator role passwords, including the destination administrator password. If the administrator password changes, update it in the environment variables of this database after the restore.</span>
                            </Callout>
                        {/if}
                        {#if form.hasDatabases}
                            <div class="max-w-sm">
                                <Listbox id="dumpAll" label="Backup contents" value={String(dumpAll)}
                                    onchange={(value) => { dumpAll = value === 'true'; }}
                                    helper="One database: the backup goes into the database of this resource. An archive of pg_dump --format=custom always holds one database."
                                    options={[
                                        { value: 'true', label: 'Backup contains all databases' },
                                        { value: 'false', label: 'Backup contains one database' },
                                    ]} />
                            </div>
                        {/if}
                        <p class="text-xs text-neutral-500 dark:text-fg-dim">Accepted files: {form.accepted} ZIP, TAR, BZ2, and XZ files are not supported. At most 10 GiB.</p>
                    </div>
                </section>

                <section class="border-t border-neutral-200 pt-6 dark:border-white/[0.06]">
                    <h3 class="text-sm font-semibold text-black dark:text-fg">Backup source</h3>
                    <p class="mt-0.5 text-xs text-neutral-500 dark:text-fg-dim">Choose a local file or a file in a backup storage.</p>
                    <div class="mt-4 grid gap-3 sm:grid-cols-2">
                        {@render sourceCard('file', 'file', 'File', usesServerFile ? 'A file on the server, or an upload from this computer.' : 'Upload a backup from this computer.')}
                        {#if form.s3Storages.length > 0}
                            {@render sourceCard('s3', 'storages', 'Storage', 'Download a backup from an S3 storage.')}
                        {/if}
                    </div>

                    <div class={['mt-4', restoreType !== 'file' && 'hidden']}>
                        {#if usesServerFile}
                            <div class="flex flex-col gap-3 sm:flex-row sm:items-end">
                                <div class="min-w-0 flex-1">
                                    <Input id="serverPath" label="File path on the server" bind:value={serverPath}
                                        helper="An absolute path on the server that runs the database. Sentinel reads the file there, so nothing is uploaded."
                                        placeholder="/home/user/backup.sql.gz" oninput={() => { serverFileSize = null; }}
                                        onkeydown={(event) => onEnter(event, checkServerFile)} />
                                </div>
                                <Button onclick={checkServerFile} disabled={!serverPath} loading={busy === 'server'}>Check file</Button>
                            </div>
                            {#if serverFileSize}
                                {#snippet serverActions()}
                                    <div class="shrink-0">
                                        <ModalConfirmation title="Restore Database from Server File?" buttonTitle="Restore from server file"
                                            isErrorButton actions={restoreActions} disabled={form.importActive} onsubmit={(payload) => start('server', payload)} />
                                    </div>
                                {/snippet}
                                {@render fileCard(serverPath, `${serverFileSize} · on the server`, serverActions)}
                            {/if}
                            <div class="my-4 flex items-center gap-3 text-[10px] font-medium uppercase tracking-wide text-neutral-400 dark:text-fg-faint">
                                <span class="h-px flex-1 bg-neutral-200 dark:bg-white/[0.08]"></span>
                                or upload
                                <span class="h-px flex-1 bg-neutral-200 dark:bg-white/[0.08]"></span>
                            </div>
                        {/if}
                        <UploadDropZone onfile={upload} busy={uploading} message="Select or drop a backup file here." hint="Maximum 10 GiB." />
                        {#if uploading}
                            <div class="mt-3 flex items-center gap-3">
                                <div class="h-1.5 flex-1 overflow-hidden rounded-full bg-neutral-200 dark:bg-white/[0.08]">
                                    <div class="h-full rounded-full bg-coollabs dark:bg-brand" style:width={`${progress}%`}></div>
                                </div>
                                <span class="text-[11px] tabular-nums text-neutral-500 dark:text-fg-faint">{progress}%</span>
                                <Button onclick={() => cancelUpload?.()}>Cancel</Button>
                            </div>
                        {/if}

                        {#if form.upload}
                            {#snippet uploadActions()}
                                <div class="flex shrink-0 gap-2">
                                    <Button onclick={discardUpload} disabled={form.importActive} loading={busy === 'discard'}>Remove</Button>
                                    <ModalConfirmation title="Restore Database from File?" buttonTitle="Restore from file" isErrorButton actions={restoreActions}
                                        disabled={form.importActive} onsubmit={(payload) => start('upload', payload)} />
                                </div>
                            {/snippet}
                            {@render fileCard(form.upload.filename, `${form.upload.summary} · Coolify deletes the file after the import or after 24 hours.`, uploadActions)}
                        {/if}
                    </div>

                    {#if form.s3Storages.length > 0}
                        <div class={['mt-4', restoreType !== 's3' && 'hidden']}>
                            <div class="grid gap-4 sm:grid-cols-2">
                                <Listbox id="s3StorageId" label="Storage" options={form.s3Storages} placeholder="Select storage"
                                    bind:value={s3StorageId} onchange={() => { s3FileSize = null; }} />
                                <Input id="s3Path" label="File path" bind:value={s3Path}
                                    helper="Path to the backup file in the storage, e.g., /database-backups/1/abc/app-20260101-000000.dump.zst"
                                    placeholder="/backups/database-backup.sql.gz" oninput={() => { s3FileSize = null; }} onblur={normalizeS3Path}
                                    onkeydown={(event) => onEnter(event, checkS3File)} />
                            </div>
                            <div class="mt-3 flex justify-end">
                                <Button onclick={checkS3File} disabled={!s3StorageId || !s3Path} loading={busy === 's3'}>Check file</Button>
                            </div>
                            {#if s3FileSize}
                                {#snippet s3Actions()}
                                    <div class="shrink-0">
                                        <ModalConfirmation title="Restore Database from Storage?" buttonTitle="Restore from storage" isErrorButton actions={restoreActions}
                                            disabled={form.importActive} onsubmit={(payload) => start('s3', payload)} />
                                    </div>
                                {/snippet}
                                {@render fileCard(s3Path, s3FileSize, s3Actions)}
                            {/if}
                        </div>
                    {/if}
                </section>
            </div>
        {/if}
    </div>
</div>
