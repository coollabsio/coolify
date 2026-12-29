<div wire:init="refreshBackupExecutions" x-on:open-backup-download.window="window.location.href = $event.detail.url">
    @if (count($pendingDownloads) > 0)
        <div wire:poll.3s="checkDownloads" class="hidden"></div>
    @endif
    @isset($backup)
        <section class="application-settings-section overflow-hidden">
            <div class="application-settings-section-header">
                <div>
                    <h2>Executions</h2>
                </div>
                <div class="flex flex-wrap items-center gap-2">
                    <x-table.row-actions button>
                        <x-slot:danger>
                            <x-modal-confirmation title="Cleanup Failed Backup Entries?" isErrorButton buttonFullWidth
                                submitAction="cleanupFailed()" :actions="[
                                    'Permanently delete the execution records of failed backups, with their error messages.',
                                    'Backup files are not changed.',
                                ]"
                                confirmationText="cleanup failed backups"
                                confirmationLabel="Type cleanup failed backups to confirm."
                                shortConfirmationLabel="Confirmation" :confirmWithPassword="false" step2ButtonText="Delete entries">
                                <x-slot:trigger>
                                    <x-table.row-action>Clean failed backups</x-table.row-action>
                                </x-slot:trigger>
                            </x-modal-confirmation>
                            <x-modal-confirmation title="Cleanup Deleted Backup Entries?" isErrorButton buttonFullWidth
                                submitAction="cleanupDeleted()" :actions="[
                                    'Permanently delete execution records already removed from local storage.',
                                    'Actual backup files are not changed.',
                                ]"
                                confirmationText="cleanup deleted backups"
                                confirmationLabel="Type cleanup deleted backups to confirm."
                                shortConfirmationLabel="Confirmation" :confirmWithPassword="false" step2ButtonText="Delete entries">
                                <x-slot:trigger>
                                    <x-table.row-action>Clean deleted entries</x-table.row-action>
                                </x-slot:trigger>
                            </x-modal-confirmation>
                        </x-slot:danger>
                    </x-table.row-actions>
                </div>
            </div>

            <div @if (! $skip) wire:poll.5000ms="refreshBackupExecutions" @endif
                class="application-settings-section-body p-0!">
                @if ($executions_count === 0)
                    <div class="p-4">
                        <x-empty size="sm" title="No backup executions"
                            description="Execution history appears here after the schedule runs."
                            icon-name="browser-terminal" />
                    </div>
                @else
                    <div class="data-table deployment-table-scroll backup-executions-table-scroll">
                        <div
                            class="data-table-header backup-executions-table-grid h-auto rounded-none px-4 py-2.5 text-[11px]">
                            <span>Status</span>
                            <span>Database</span>
                            <span>Archive</span>
                            <span>Time</span>
                            <span>Size</span>
                            <span>Availability</span>
                            <span class="text-right">Actions</span>
                        </div>
                        @php
                            $server = $this->server();
                        @endphp
                        @foreach ($executions as $execution)
                            @php
                                $executionStatus = data_get($execution, 'status');
                                [$executionStatusLabel, $executionStatusType] = match ($executionStatus) {
                                    'success' => data_get($execution, 's3_uploaded') === false
                                        ? ['S3 warning', 'warning']
                                        : ['Success', 'success'],
                                    'running' => ['In progress', 'warning'],
                                    'failed' => ['Failed', 'error'],
                                    default => [str($executionStatus)->headline(), 'neutral'],
                                };
                                $finishedAt = \Carbon\Carbon::parse(data_get($execution, 'finished_at') ?? data_get($execution, 'updated_at'));
                                $s3Replicas = $execution->s3Replicas;
                                $hasLiveS3Copies = $s3Replicas->isNotEmpty()
                                    ? $s3Replicas->contains(fn ($replica) => $replica->s3_uploaded === true && ! $replica->s3_storage_deleted)
                                    : data_get($execution, 's3_uploaded') === true && ! data_get($execution, 's3_storage_deleted', false);
                                $executionCheckboxes = [];
                                $deleteActions = [];

                                if (! data_get($execution, 'local_storage_deleted', false)) {
                                    $deleteActions[] = 'This backup will be permanently deleted from local storage.';
                                }

                                if ($hasLiveS3Copies) {
                                    $executionCheckboxes[] = [
                                        'id' => 'delete_backup_s3',
                                        'label' => 'Delete the selected backup permanently from every S3 storage',
                                    ];
                                }

                                if (empty($deleteActions)) {
                                    $deleteActions[] = 'This backup execution record will be deleted.';
                                }
                            @endphp
                            <div wire:key="{{ data_get($execution, 'id') }}"
                                class="backup-execution-row border-b border-neutral-200 dark:border-white/[0.06]">
                                <div class="data-table-row backup-executions-table-grid min-h-14 px-4 py-2.5">
                                    <div class="flex items-center gap-2">
                                        <x-status-badge :status="$executionStatusLabel"
                                            :type="$executionStatusType" :pulse="$executionStatus === 'running'" />
                                    </div>
                                    <div class="truncate text-[12px] font-medium text-black dark:text-fg">
                                        {{ data_get($execution, 'database_name') ?: ($backup->dump_all ? 'All databases' : '-') }}
                                    </div>
                                    <div class="flex min-w-0 items-center gap-1">
                                        @if (filled(data_get($execution, 'filename')))
                                            <span class="truncate font-mono text-[12px] text-black dark:text-fg"
                                                title="{{ data_get($execution, 'filename') }}">{{ basename(data_get($execution, 'filename')) }}</span>
                                            <x-copy-button :value="data_get($execution, 'filename')" label="Copy archive path" />
                                        @else
                                            <span class="text-neutral-500 dark:text-fg-faint">-</span>
                                        @endif
                                    </div>
                                    <div class="text-[11px] text-neutral-500 dark:text-fg-faint"
                                        title="Started: {{ formatDateInServerTimezone(data_get($execution, 'created_at'), $server) }}@if ($executionStatus !== 'running')&#10;Ended: {{ formatDateInServerTimezone(data_get($execution, 'finished_at'), $server) }}@endif">
                                        @if ($executionStatus === 'running')
                                            Running for {{ calculateDuration(data_get($execution, 'created_at'), now()) }}
                                        @else
                                            <div class="text-black dark:text-fg">
                                                {{ formatDateInServerTimezone($finishedAt, $server) }}
                                            </div>
                                            <div>{{ $finishedAt->diffForHumans() }} · {{ calculateDuration(data_get($execution, 'created_at'), $finishedAt) }}</div>
                                        @endif
                                    </div>
                                    <div class="tabular-nums text-neutral-500 dark:text-fg-dim">
                                        {{ data_get($execution, 'size') ? formatBytes(data_get($execution, 'size')) : '-' }}
                                    </div>
                                    <div class="flex flex-wrap items-center gap-1.5">
                                        <x-status-badge
                                            :status="data_get($execution, 'local_storage_deleted', false) ? 'Local deleted' : 'Local'"
                                            :type="data_get($execution, 'local_storage_deleted', false) ? 'neutral' : 'success'" />
                                        @foreach ($s3Replicas as $replica)
                                            <x-status-badge wire:key="database-backup-replica-{{ $replica->id }}"
                                                :label="$replica->s3?->name ?? 'Removed S3 storage'"
                                                :status="$replica->s3_storage_deleted
                                                    ? 'deleted'
                                                    : match ($replica->s3_uploaded) {
                                                        true => null,
                                                        false => 'failed',
                                                        default => $executionStatus === 'running' ? 'pending' : 'not uploaded',
                                                    }"
                                                :type="$replica->s3_storage_deleted || $replica->s3_uploaded === null
                                                    ? 'neutral'
                                                    : ($replica->s3_uploaded ? 'success' : 'error')"
                                                :title="$this->canReadOutput() ? $replica->message : null" />
                                        @endforeach
                                        @if ($s3Replicas->isEmpty() && data_get($execution, 's3_uploaded') !== null)
                                            <x-status-badge
                                                :status="data_get($execution, 's3_storage_deleted', false)
                                                    ? 'S3 deleted'
                                                    : (data_get($execution, 's3_uploaded') ? 'S3' : 'S3 failed')"
                                                :type="data_get($execution, 's3_storage_deleted', false)
                                                    ? 'neutral'
                                                    : (data_get($execution, 's3_uploaded') ? 'success' : 'error')" />
                                        @endif
                                    </div>
                                    <div class="flex items-center justify-end gap-1">
                                        @if ($executionStatus === 'success')
                                            <button type="button" class="icon-button shrink-0"
                                                x-on:click="download_file('{{ data_get($execution, 'id') }}')"
                                                title="Download backup" aria-label="Download backup">
                                                <x-reicon name="upload" class="size-3.5 rotate-180" />
                                            </button>
                                        @endif
                                        <x-modal-confirmation title="Confirm Backup Deletion?" isErrorButton
                                            submitAction="deleteBackup({{ data_get($execution, 'id') }})"
                                            :checkboxes="$executionCheckboxes" :actions="$deleteActions"
                                            confirmationText="{{ data_get($execution, 'filename') }}"
                                        confirmationLabel="Enter the backup filename to confirm."
                                        shortConfirmationLabel="Backup Filename">
                                            <x-slot:trigger>
                                                <button type="button"
                                                    class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                                    title="Delete backup" aria-label="Delete backup">
                                                    <x-reicon name="trash" class="size-3.5" />
                                                </button>
                                            </x-slot:trigger>
                                        </x-modal-confirmation>
                                    </div>
                                </div>
                                @php($executionMessage = $this->executionMessage($execution))
                                @if ($executionMessage)
                                    <div class="px-4 pb-3">
                                        <pre @class([
                                            'max-h-48 overflow-auto whitespace-pre-wrap break-words font-mono text-[11px] leading-5',
                                            'text-red-600 dark:text-red-400' => $executionStatus === 'failed',
                                            'text-neutral-500 dark:text-fg-faint' => $executionStatus !== 'failed',
                                        ])>{{ $executionMessage }}</pre>
                                    </div>
                                @endif
                            </div>
                        @endforeach
                        </div>

                    <div
                        class="flex min-h-11 items-center justify-between border-t border-neutral-200 px-4 text-[11px] text-neutral-500 dark:border-white/[0.08] dark:text-fg-faint">
                        <span>
                            {{ $skip + 1 }}-{{ min($skip + $defaultTake, $executions_count) }} of
                            {{ $executions_count }}
                        </span>
                        <div class="flex items-center gap-1">
                            <button type="button" class="icon-button" @disabled(! $showPrev)
                                wire:click="previousPage('{{ $defaultTake }}')" aria-label="Previous page">
                                <x-reicon name="arrow-right" class="size-3.5 rotate-180" />
                            </button>
                            <button type="button" class="icon-button" @disabled(! $showNext)
                                wire:click="nextPage('{{ $defaultTake }}')" aria-label="Next page">
                                <x-reicon name="arrow-right" class="size-3.5" />
                            </button>
                        </div>
                    </div>
                @endif
            </div>
        </section>
    @endisset
</div>

@script
    <script>
        window.download_file = function(executionId) {
            @if ($s3Downloads)
                $wire.download_file(executionId);
            @else
                window.open('/download/backup/' + executionId, '_blank');
            @endif
        }
    </script>
@endscript
