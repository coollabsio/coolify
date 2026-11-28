<div class="flex min-w-0 flex-col gap-6" @if ($importActive) wire:poll.3000ms @endif x-data="{
    error: false,
    isUploading: false,
    progress: 0,
    restoreType: null,
    mountDropzone(element) {
        const wire = this.$wire;
        const component = this;
        const attach = () => {
            window.Dropzone.autoDiscover = false;
            if (element.dropzone) {
                return;
            }
            new window.Dropzone(element, {
                chunking: true,
                forceChunking: true,
                method: 'POST',
                maxFilesize: 10240,
                chunkSize: 10000000,
                createImageThumbnails: false,
                disablePreviews: true,
                parallelChunkUploads: false,
                retryChunks: false,
                dictDefaultMessage: 'Select or drop a backup file here.',
                init() {
                    this.on('sending', (file, xhr, formData) => {
                        formData.append('_token', document.querySelector('meta[name=csrf-token]').getAttribute('content'));
                    });
                    this.on('addedfile', () => {
                        component.error = false;
                        component.isUploading = true;
                        component.progress = 0;
                    });
                    this.on('uploadprogress', (file, progress) => {
                        component.progress = progress;
                    });
                    this.on('success', () => {
                        wire.uploadFinished();
                    });
                    this.on('complete', (file) => {
                        component.isUploading = false;
                        this.removeFile(file);
                    });
                    this.on('error', (file, message) => {
                        component.error = true;
                        wire.$dispatch('error', typeof message === 'string' ? message : (message.error ?? 'The upload failed.'));
                    });
                },
            });
        };
        if (window.Dropzone) {
            attach();
            return;
        }
        let script = document.querySelector('script[data-dropzone]');
        if (! script) {
            script = document.createElement('script');
            script.src = @js(URL::asset('js/dropzone.js'));
            script.dataset.dropzone = '';
            document.head.appendChild(script);
        }
        script.addEventListener('load', attach, { once: true });
    },
}">
    @if (($import['state'] ?? null) !== null)
        @php
            [$importTitle, $importType] = match ($import['state']) {
                'queued' => ['Import queued', 'info'],
                'running' => ['Import in progress', 'warning'],
                'succeeded' => ['Import finished', 'success'],
                default => ['Import failed', 'danger'],
            };
        @endphp
        <x-callout :type="$importType" :title="$importTitle">
            {{ $import['file'] ?? 'The file' }}
            @if (in_array($import['state'], ['queued', 'running'], true) && ($import['bytes_total'] ?? 0) > 0)
                · {{ formatBytes((int) ($import['bytes_done'] ?? 0)) }} of {{ formatBytes((int) $import['bytes_total']) }} sent to the server
            @endif
            @if (filled($import['updated_at'] ?? null))
                · {{ \Illuminate\Support\Carbon::parse($import['updated_at'])->diffForHumans() }}
            @endif
            @if (filled($import['error'] ?? null))
                <pre class="mt-2 max-h-32 overflow-y-auto text-[11px] break-words whitespace-pre-wrap">{{ $import['error'] }}</pre>
            @endif
        </x-callout>
    @endif

    <x-application.settings-section title="Import backup"
        description="Restore a backup file into this database. The database must be running.">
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
                                <span class="mt-0.5 block text-[11px] text-neutral-500 dark:text-fg-faint">Upload a backup from this computer.</span>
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
                            <form action="{{ $uploadUrl }}"
                                class="dropzone rounded-lg! border! border-dashed! border-neutral-300! bg-white! dark:border-white/[0.12]! dark:bg-white/[0.05]!"
                                x-init="mountDropzone($el)" wire:ignore>
                                @csrf
                            </form>
                            <div x-show="isUploading" class="mt-3 h-1.5 overflow-hidden rounded-full bg-neutral-200 dark:bg-white/[0.08]">
                                <div class="h-full rounded-full bg-coollabs dark:bg-brand" :style="`width: ${progress}%`"></div>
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
    </x-application.settings-section>
</div>
