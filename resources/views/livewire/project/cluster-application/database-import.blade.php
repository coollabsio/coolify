<div class="flex min-w-0 flex-col gap-6" x-data="{
    error: false,
    uploading: false,
    progress: 0,
    cancelUpload: null,
    restoreType: null,
    async upload(file) {
        if (! file || this.uploading) {
            return;
        }
        const controller = new AbortController();
        this.cancelUpload = () => controller.abort();
        this.uploading = true;
        this.progress = 0;
        this.error = false;
        try {
            await window.uploadInChunks(@js($uploadUrl), file, {
                onProgress: (progress) => this.progress = progress,
                signal: controller.signal,
            });
            await this.$wire.uploadFinished();
        } catch (error) {
            this.error = true;
            this.$wire.$dispatch('error', error.message);
        } finally {
            this.uploading = false;
            this.cancelUpload = null;
        }
    },
}">
    <div class="flex flex-col gap-4">
        <p class="text-sm text-neutral-500 dark:text-fg-dim">Restore a backup file into this database. The database must be running.</p>
        @if (! $nodeSupportsImport)
            <x-callout type="warning" title="Imports are not available">
                The server of this database does not support imports. Upgrade Sentinel on the server, then try again.
            </x-callout>
        @else
            <div class="flex flex-col gap-6">
                <x-callout type="danger" title="Restoring a backup changes database data">
                    Review the source before continuing. Existing objects can cause the import to fail.
                </x-callout>

                <section>
                    <h3 class="text-sm font-semibold text-black dark:text-fg">Restore configuration</h3>
                    <p class="mt-0.5 text-xs text-neutral-500 dark:text-fg-dim">Configure how the selected backup is applied to this database.</p>
                    <div class="mt-4 space-y-4">
                        @if ($isPostgres && $dumpAll)
                            <x-callout type="warning" title="Full restore runs as a superuser">
                                Restoring all databases needs a PostgreSQL superuser (it recreates databases and roles), so Coolify cannot restrict it. Only use a backup you trust.
                                <span class="mt-1 block">The backup also replaces PostgreSQL administrator role passwords, including the destination administrator password. If the administrator password changes, update it in the environment variables of this database after the restore.</span>
                            </x-callout>
                        @endif
                        @if ($hasDatabases)
                            <div class="max-w-sm">
                                <x-forms.listbox id="dumpAll" label="Backup contents" live
                                    helper="One database: the backup goes into the database of this resource. An archive of pg_dump --format=custom always holds one database."
                                    :options="[
                                        ['value' => true, 'label' => 'Backup contains all databases'],
                                        ['value' => false, 'label' => 'Backup contains one database'],
                                    ]" />
                            </div>
                        @endif
                        <p class="text-xs text-neutral-500 dark:text-fg-dim">Accepted files: {{ $accepted }} ZIP, TAR, BZ2, and XZ files are not supported. At most 10 GiB.</p>
                    </div>
                </section>

                <section class="border-t border-neutral-200 pt-6 dark:border-white/[0.06]">
                    <h3 class="text-sm font-semibold text-black dark:text-fg">Backup source</h3>
                    <p class="mt-0.5 text-xs text-neutral-500 dark:text-fg-dim">Choose a local file or a file in a backup storage.</p>
                    <div class="mt-4 grid gap-3 sm:grid-cols-2">
                        <button type="button" @click="restoreType = 'file'"
                            class="flex min-h-20 items-center gap-3 rounded-[10px] border p-3 text-left transition-colors"
                            :class="restoreType === 'file'
                                ? 'border-coollabs/35 bg-coollabs/[0.06] text-coollabs dark:border-brand-light/30 dark:bg-brand/[0.08] dark:text-brand-light'
                                : 'border-neutral-200 bg-white hover:border-neutral-300 dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]'">
                            <span class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 dark:bg-white/[0.06]">
                                <x-reicon name="file" class="size-4" />
                            </span>
                            <span>
                                <span class="block text-[13px] font-semibold">File</span>
                                <span class="mt-0.5 block text-[11px] text-neutral-500 dark:text-fg-faint">{{ $canUseServerFile && $nodeSupportsHostFile ? 'A file on the server, or an upload from this computer.' : 'Upload a backup from this computer.' }}</span>
                            </span>
                        </button>
                        @if (count($s3Storages) > 0)
                            <button type="button" @click="restoreType = 's3'"
                                class="flex min-h-20 items-center gap-3 rounded-[10px] border p-3 text-left transition-colors"
                                :class="restoreType === 's3'
                                    ? 'border-coollabs/35 bg-coollabs/[0.06] text-coollabs dark:border-brand-light/30 dark:bg-brand/[0.08] dark:text-brand-light'
                                    : 'border-neutral-200 bg-white hover:border-neutral-300 dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]'">
                                <span class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 dark:bg-white/[0.06]">
                                    <x-reicon name="storages" class="size-4" />
                                </span>
                                <span>
                                    <span class="block text-[13px] font-semibold">Storage</span>
                                    <span class="mt-0.5 block text-[11px] text-neutral-500 dark:text-fg-faint">Download a backup from an S3 storage.</span>
                                </span>
                            </button>
                        @endif
                    </div>

                    @can('update', $workload)
                        <div x-cloak x-show="restoreType === 'file'" class="mt-4">
                            @if ($canUseServerFile && $nodeSupportsHostFile)
                                <div class="flex flex-col gap-3 sm:flex-row sm:items-end">
                                    <div class="min-w-0 flex-1">
                                        <x-forms.input id="serverPath" label="File path on the server"
                                            helper="An absolute path on the server that runs the database. Sentinel reads the file there, so nothing is uploaded."
                                            placeholder="/home/user/backup.sql.gz" wire:model.blur="serverPath"
                                            wire:keydown.enter="checkServerFile" />
                                    </div>
                                    <x-forms.button wire:click="checkServerFile" x-bind:disabled="!$wire.serverPath">Check file</x-forms.button>
                                </div>
                                @if ($serverFileSize)
                                    <div class="mt-4 flex flex-col gap-3 rounded-lg border border-neutral-200 bg-white p-3 dark:border-white/[0.08] dark:bg-white/[0.03] sm:flex-row sm:items-center sm:justify-between">
                                        <div class="min-w-0">
                                            <p class="truncate text-[12px] font-medium">{{ $serverPath }}</p>
                                            <p class="mt-0.5 text-[11px] text-neutral-500 dark:text-fg-faint">{{ formatBytes($serverFileSize) }} · on the server</p>
                                        </div>
                                        <div class="shrink-0">
                                            <x-modal-confirmation title="Restore Database from Server File?" buttonTitle="Restore from server file"
                                                submitAction="restoreFromServer" isErrorButton :disabled="$importActive">
                                                <x-slot:button-title>
                                                    Restore from server file
                                                </x-slot:button-title>
                                                This will:
                                                <ul class="list-disc list-inside pt-2">
                                                    <li>Read the file on the server of the database</li>
                                                    <li>Execute the restore command of {{ $typeLabel }}</li>
                                                </ul>
                                                <p class="pt-2 font-semibold text-error">Existing objects can cause the import to fail.</p>
                                            </x-modal-confirmation>
                                        </div>
                                    </div>
                                @endif
                                <div class="my-4 flex items-center gap-3 text-[10px] font-medium uppercase tracking-wide text-neutral-400 dark:text-fg-faint">
                                    <span class="h-px flex-1 bg-neutral-200 dark:bg-white/[0.08]"></span>
                                    or upload
                                    <span class="h-px flex-1 bg-neutral-200 dark:bg-white/[0.08]"></span>
                                </div>
                            @endif
                            <x-upload-drop-zone onFile="upload" busy="uploading" message="Select or drop a backup file here."
                                hint="Maximum 10 GiB." />
                            <div x-cloak x-show="uploading" class="mt-3 flex items-center gap-3">
                                <div class="h-1.5 flex-1 overflow-hidden rounded-full bg-neutral-200 dark:bg-white/[0.08]">
                                    <div class="h-full rounded-full bg-coollabs dark:bg-brand" :style="`width: ${progress}%`"></div>
                                </div>
                                <span class="text-[11px] tabular-nums text-neutral-500 dark:text-fg-faint" x-text="`${progress}%`"></span>
                                <x-forms.button @click="cancelUpload && cancelUpload()">Cancel</x-forms.button>
                            </div>

                            @if ($upload !== null)
                                <div class="mt-4 flex flex-col gap-3 rounded-lg border border-neutral-200 bg-white p-3 dark:border-white/[0.08] dark:bg-white/[0.03] sm:flex-row sm:items-center sm:justify-between">
                                    <div class="min-w-0">
                                        <p class="truncate text-[12px] font-medium">{{ $upload['filename'] }}</p>
                                        <p class="mt-0.5 text-[11px] text-neutral-500 dark:text-fg-faint">
                                            {{ formatBytes($upload['size']) }} · {{ $upload['format'] === 'sql' ? 'SQL' : 'Archive' }}{{ $upload['compression'] !== 'none' ? ' · '.$upload['compression'] : '' }}
                                            · Coolify deletes the file after the import or after 24 hours.
                                        </p>
                                    </div>
                                    <div class="flex shrink-0 gap-2">
                                        <x-forms.button wire:click="discardUpload" :disabled="$importActive">Remove</x-forms.button>
                                        <x-modal-confirmation title="Restore Database from File?" buttonTitle="Restore from file"
                                            submitAction="runImport" isErrorButton :disabled="$importActive">
                                            <x-slot:button-title>
                                                Restore from file
                                            </x-slot:button-title>
                                            This will:
                                            <ul class="list-disc list-inside pt-2">
                                                <li>Send the backup file to the server of the database</li>
                                                <li>Execute the restore command of {{ $typeLabel }}</li>
                                            </ul>
                                            <p class="pt-2 font-semibold text-error">Existing objects can cause the import to fail.</p>
                                        </x-modal-confirmation>
                                    </div>
                                </div>
                            @endif
                        </div>

                        @if (count($s3Storages) > 0)
                            <div x-cloak x-show="restoreType === 's3'" class="mt-4">
                                <div class="grid gap-4 sm:grid-cols-2">
                                    <x-forms.listbox id="s3StorageId" label="Storage" :options="$s3Storages"
                                        placeholder="Select storage" live />
                                    <x-forms.input label="File path"
                                        helper="Path to the backup file in the storage, e.g., /database-backups/1/abc/app-20260101-000000.dump.zst"
                                        placeholder="/backups/database-backup.sql.gz" wire:model.blur="s3Path"
                                        wire:keydown.enter="checkS3File" />
                                </div>
                                <div class="mt-3 flex justify-end">
                                    <x-forms.button wire:click="checkS3File" x-bind:disabled="!$wire.s3StorageId || !$wire.s3Path">
                                        Check file
                                    </x-forms.button>
                                </div>
                                @if ($s3FileSize)
                                    <div class="mt-4 flex flex-col gap-3 rounded-lg border border-neutral-200 bg-white p-3 dark:border-white/[0.08] dark:bg-white/[0.03] sm:flex-row sm:items-center sm:justify-between">
                                        <div class="min-w-0">
                                            <p class="truncate text-[12px] font-medium">{{ $s3Path }}</p>
                                            <p class="mt-0.5 text-[11px] text-neutral-500 dark:text-fg-faint">{{ formatBytes($s3FileSize) }}</p>
                                        </div>
                                        <div class="shrink-0">
                                            <x-modal-confirmation title="Restore Database from Storage?" buttonTitle="Restore from storage"
                                                submitAction="restoreFromS3" isErrorButton :disabled="$importActive">
                                                <x-slot:button-title>
                                                    Restore from storage
                                                </x-slot:button-title>
                                                This will:
                                                <ul class="list-disc list-inside pt-2">
                                                    <li>Read the backup in the storage to check it</li>
                                                    <li>Let the server of the database download it from the storage</li>
                                                    <li>Execute the restore command of {{ $typeLabel }}</li>
                                                </ul>
                                                <p class="pt-2 font-semibold text-error">Existing objects can cause the import to fail.</p>
                                            </x-modal-confirmation>
                                        </div>
                                    </div>
                                @endif
                            </div>
                        @endif
                    @endcan
                </section>
            </div>
        @endif
    </div>
</div>
