<div class="flex min-w-0 flex-col gap-6">
    @if ($backup === null)
        <div class="flex min-w-0 flex-col gap-6" x-data="{
            search: '',
            typeFilter: 'all',
            sortBy: 'target_asc',
            backups: @js($schedules->map(fn ($schedule) => [
                'id' => (string) $schedule->id,
                'name' => strtolower($schedule->targetName()),
                'type' => strtolower($schedule->targetType()),
                'frequency' => strtolower($schedule->frequency),
                'status' => match ($schedule->latestExecution?->status) {
                    'running' => 'in progress',
                    'success' => 'success',
                    'failed' => 'failed',
                    default => $schedule->enabled ? 'waiting' : 'disabled',
                },
                's3' => $schedule->s3 ? 1 : 0,
                'lastRunAt' => $schedule->latestExecution?->finished_at?->timestamp ?? ($schedule->latestExecution?->status === 'running' ? now()->timestamp : 0),
                'executions' => $schedule->executions_count,
            ])->values()),
            filterOptions: @js(collect([['value' => 'all', 'label' => 'All targets']])->merge(
                $schedules->map(fn ($schedule) => ['value' => strtolower($schedule->targetType()), 'label' => $schedule->targetType()])->unique('value')->values()
            )->values()),
            get filteredBackups() {
                const query = this.search.toLowerCase();
                const filtered = this.backups.filter((backup) => {
                    const matchesSearch = !query || backup.name.includes(query) || backup.type.includes(query) || backup.frequency.includes(query);
                    const matchesType = this.typeFilter === 'all' || backup.type === this.typeFilter;
                    return matchesSearch && matchesType;
                });
                const [column, direction] = this.sortBy.split('_');
                const sortValues = {
                    target: (backup) => backup.name,
                    type: (backup) => backup.type,
                    schedule: (backup) => backup.frequency,
                    status: (backup) => backup.status,
                    s3: (backup) => backup.s3,
                    lastrun: (backup) => backup.lastRunAt,
                    executions: (backup) => backup.executions,
                };
                const sortValue = sortValues[column] || sortValues.target;
                const order = direction === 'desc' ? -1 : 1;
                return filtered.sort((left, right) => {
                    const leftValue = sortValue(left);
                    const rightValue = sortValue(right);
                    return order * (typeof leftValue === 'number' ? leftValue - rightValue : leftValue.localeCompare(rightValue)) ||
                        left.name.localeCompare(right.name);
                });
            },
            isVisible(id) {
                return this.filteredBackups.some((backup) => backup.id === String(id));
            },
            backupOrder(id) {
                return this.filteredBackups.findIndex((backup) => backup.id === String(id));
            },
        }">
        <x-application.settings-section title="Storage backups"
            helper="Schedule backups of the volumes of this application to S3. Each backup is a full copy of the volume.">
            @can('update', $workload)
                <x-slot:actions>
                    @if ($newVolumeOptions !== [])
                        <x-modal-input title="New scheduled backup" :wireIgnore="false">
                            <x-slot:content>
                                <button type="button" class="button button-highlighted">
                                    <x-reicon name="plus" class="size-3.5" />
                                    Add
                                </button>
                            </x-slot:content>
                            <form wire:submit="createSchedule" class="application-settings-form flex flex-col gap-4">
                                <x-forms.listbox id="newVolumeUuid" htmlId="cluster-volume-backup-volume" label="Volume"
                                    placeholder="Select a volume" :options="$newVolumeOptions" portal required />
                                <x-forms.input id="newFrequency" label="Frequency" required
                                    helper="Use every_minute, hourly, daily, weekly, monthly, yearly, or a cron expression." />
                                @if ($s3Options === [])
                                    <x-callout type="warning" title="No validated S3 storage">
                                        Add and validate an S3 storage of the team first.
                                        <a class="underline" {{ wireNavigate() }} href="{{ route('storage.index') }}">Open S3 storage</a>
                                    </x-callout>
                                @else
                                    <x-forms.listbox id="newS3StorageId" htmlId="cluster-volume-backup-s3" label="S3 storage"
                                        placeholder="Select an S3 storage" :options="$s3Options" portal required />
                                @endif
                                <div class="flex justify-end pt-2">
                                    <x-forms.button type="submit" isHighlighted :disabled="$s3Options === []">Save</x-forms.button>
                                </div>
                            </form>
                        </x-modal-input>
                    @endif
                </x-slot:actions>
            @endcan

            <div class="grid gap-4 sm:grid-cols-3">
                <div>
                    <p class="text-xs font-medium text-neutral-500 dark:text-fg-dim">Schedules</p>
                    <p class="mt-1 text-xl font-semibold tabular-nums text-neutral-950 dark:text-fg">{{ $schedules->count() }}</p>
                </div>
                <div>
                    <p class="text-xs font-medium text-neutral-500 dark:text-fg-dim">Enabled</p>
                    <p class="mt-1 text-xl font-semibold tabular-nums text-neutral-950 dark:text-fg">{{ $schedules->where('enabled', true)->count() }}</p>
                </div>
                <div>
                    <p class="text-xs font-medium text-neutral-500 dark:text-fg-dim">Total executions</p>
                    <p class="mt-1 text-xl font-semibold tabular-nums text-neutral-950 dark:text-fg">{{ $schedules->sum('executions_count') }}</p>
                </div>
            </div>
        </x-application.settings-section>

        <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <div class="relative w-full sm:max-w-sm">
                <x-reicon name="search"
                    class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                <input type="search" x-model="search" placeholder="Search backups" aria-label="Search backups"
                    class="input h-8! w-full py-0! pr-8! pl-8!" />
                <button x-cloak x-show="search" x-on:click="search = ''" type="button"
                    class="absolute top-1/2 right-2 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg"
                    aria-label="Clear search">
                    <span class="text-sm leading-none">×</span>
                </button>
            </div>

            <div class="flex items-center gap-2">
                <x-table.dropdown panel-class="w-48!">
                    <x-slot:trigger><button type="button" class="button" aria-haspopup="listbox" :aria-expanded="open">
                        <svg class="size-3.5 opacity-65" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                            <path d="M4 6h16M7 12h10M10 18h4" stroke="currentColor" stroke-width="1.7"
                                stroke-linecap="round" />
                        </svg>
                        Filter
                    </button></x-slot:trigger>
                    <template x-for="option in filterOptions" :key="option.value">
                        <button type="button" class="listbox-option" x-on:click="typeFilter = option.value; close()">
                            <span class="flex-1" x-text="option.label"></span>
                            <svg x-show="typeFilter === option.value" class="size-3.5 text-black dark:text-fg"
                                viewBox="0 0 12 12" fill="none" aria-hidden="true">
                                <path d="m2.5 6.25 2.1 2.1 4.9-5" stroke="currentColor" stroke-width="1.4"
                                    stroke-linecap="round" stroke-linejoin="round" />
                            </svg>
                        </button>
                    </template>
                </x-table.dropdown>
            </div>
        </div>

        <x-application.settings-section title="Schedules" helper="Volume backup schedules of this application."
            :flush="$schedules->isNotEmpty()">
            <div x-cloak x-show="backups.length > 0 && filteredBackups.length === 0">
                <x-empty size="sm" title="No backups found" description="No scheduled backups match your search." />
            </div>
            @if ($schedules->isNotEmpty())
                <div class="data-table flex w-full flex-col overflow-x-auto" x-show="filteredBackups.length > 0">
                    <div class="data-table-header backup-table-grid">
                        <x-table.sort-header label="Target" asc="target_asc" desc="target_desc" />
                        <x-table.sort-header label="Type" asc="type_asc" desc="type_desc" />
                        <x-table.sort-header label="Schedule" asc="schedule_asc" desc="schedule_desc" />
                        <x-table.sort-header label="Status" asc="status_asc" desc="status_desc" />
                        <x-table.sort-header label="S3" asc="s3_asc" desc="s3_desc" />
                        <x-table.sort-header label="Last run" asc="lastrun_asc" desc="lastrun_desc" first="desc" />
                        <x-table.sort-header label="Executions" asc="executions_asc" desc="executions_desc" first="desc"
                            class="justify-self-end" />
                    </div>
                    @foreach ($schedules as $schedule)
                        @php
                            $latestExecution = $schedule->latestExecution;
                            $status = $latestExecution?->status;
                        @endphp
                        <a wire:key="cluster-volume-backup-{{ $schedule->uuid }}"
                            x-show="isVisible(@js((string) $schedule->id))"
                            x-bind:style="{ order: backupOrder(@js((string) $schedule->id)) }"
                            href="{{ route('project.cluster-application.backup.show', [...$routeParameters, 'backup_uuid' => $schedule->uuid]) }}"
                            {{ wireNavigate() }}
                            class="data-table-row backup-table-grid text-[13px] text-neutral-700 dark:text-fg-dim">
                            <span class="min-w-0 truncate font-medium text-neutral-950 dark:text-fg" title="{{ $schedule->targetName() }}">
                                {{ $schedule->targetName() }}
                            </span>
                            <span class="min-w-0">
                                <span role="button" tabindex="0" class="table-filter-value"
                                    title="Filter by {{ $schedule->targetType() }}"
                                    x-on:click.prevent.stop="typeFilter = typeFilter === @js(strtolower($schedule->targetType())) ? 'all' : @js(strtolower($schedule->targetType()))"
                                    x-on:keydown.enter.prevent.stop="$el.click()">{{ $schedule->targetType() }}</span>
                            </span>
                            <span>{{ $schedule->frequency }}</span>
                            <span>
                                <x-status-badge :status="match ($status) {
                                    'running' => 'In progress',
                                    'success' => 'Success',
                                    'failed' => 'Failed',
                                    default => $schedule->enabled ? 'Waiting' : 'Disabled',
                                }" :type="match ($status) {
                                    'running' => 'warning',
                                    'success' => 'success',
                                    'failed' => 'error',
                                    default => 'neutral',
                                }" />
                            </span>
                            <span class="min-w-0">
                                <x-backup-s3-storage :enabled="true" :names="collect([$schedule->s3?->name])->filter()"
                                    :tooltip="$schedule->s3 ? 'S3 storage: '.$schedule->s3->name : 'S3 storage: Unavailable'" />
                            </span>
                            <span>{{ $latestExecution?->finished_at?->diffForHumans() ?? ($status === 'running' ? 'Running now' : 'Never') }}</span>
                            <span class="text-right tabular-nums text-neutral-950 dark:text-fg">{{ $schedule->executions_count }}</span>
                        </a>
                    @endforeach
                </div>
            @elseif (! $hasVolumes)
                <x-empty size="sm" title="No volume to back up"
                    description="Backups copy the volumes of this application to S3. Add a volume in Persistent Storage first."
                    icon-name="storages">
                    <x-slot:contents>
                        <a href="{{ route('project.cluster-application.storage', $routeParameters) }}" {{ wireNavigate() }} class="button">
                            Open Persistent Storage
                        </a>
                    </x-slot:contents>
                </x-empty>
            @else
                <x-empty size="sm" title="No scheduled backups"
                    description="Add a volume backup schedule to protect the data of this application."
                    icon-name="storages" />
            @endif
        </x-application.settings-section>
        </div>
    @else
        <div class="flex items-center gap-2 text-[13px]">
            <a class="text-neutral-500 hover:text-black dark:text-fg-dim dark:hover:text-fg" {{ wireNavigate() }}
                href="{{ route('project.cluster-application.backups', $routeParameters) }}">Backups</a>
            <span class="text-neutral-400 dark:text-fg-faint">/</span>
            <span class="font-medium text-black dark:text-fg">{{ $backup->targetName() }}</span>
        </div>

        @unless ($nodeSupportsBackups)
            <x-callout type="warning" title="The server cannot run backups">
                The server of this volume does not report volume.backup.v1. Upgrade Sentinel on it. Scheduled backups are skipped until then.
            </x-callout>
        @endunless

        <form wire:submit="save" class="application-settings-form flex flex-col gap-6">
            <x-application.settings-section title="Backup schedule"
                description="Choose when this volume is archived and how long each backup may run.">
                @can('update', $workload)
                    <x-slot:actions>
                        <div class="flex items-center gap-2">
                            @if (! $backup->enabled)
                                <x-forms.button type="button" wire:click="toggleEnabled" wire:loading.attr="disabled"
                                    wire:target="toggleEnabled" isHighlighted>Enable backup</x-forms.button>
                            @else
                                <x-forms.button type="button" wire:click="toggleEnabled" wire:loading.attr="disabled"
                                    wire:target="toggleEnabled">Disable backup</x-forms.button>
                            @endif
                            <x-forms.button type="button" wire:click="backupNow" wire:loading.attr="disabled"
                                wire:target="backupNow">Back up now</x-forms.button>
                        </div>
                    </x-slot:actions>
                @endcan

                <div class="mb-4 flex items-center justify-between gap-3 rounded-lg bg-neutral-50 px-3 py-2.5 ring-1 ring-neutral-200 dark:bg-white/[0.05] dark:ring-white/[0.07]">
                    <span class="text-[12px] text-neutral-500 dark:text-fg-dim">{{ $backup->targetType() }}</span>
                    <span class="truncate text-[12px] font-medium text-neutral-900 dark:text-fg">
                        {{ $backup->targetName() }} · {{ $backup->backupable?->mount_path }} · {{ $backup->backupable?->node?->name ?? 'not created yet' }}
                    </span>
                </div>

                <x-callout type="warning" title="File-level consistency">
                    A backup of a running application reads the files one after another, so it is not a snapshot of one point in time. Files that the application changes during the backup can be inconsistent with each other. Stopping the container during the backup is safer, but briefly interrupts the application.
                    @if ($workload->isDatabase())
                        <span class="mt-2 block">For a database, use database backups on the Backups page: a dump is the safe backup of a running database.</span>
                    @endif
                    <div class="mt-4">
                        <x-forms.listbox id="stopDuringBackup" label="Archive behavior" live onChange="instantSave"
                            canGate="update" :canResource="$workload" :options="[
                                ['value' => false, 'label' => 'Keep the container running'],
                                ['value' => true, 'label' => 'Stop the container during the backup'],
                            ]" />
                    </div>
                </x-callout>

                <div class="mt-4 grid gap-4 lg:grid-cols-2">
                    <x-forms.input id="frequency" label="Frequency" required canGate="update" :canResource="$workload"
                        helper="Use every_minute, hourly, daily, weekly, monthly, yearly, or a cron expression." />
                    <x-forms.input id="timezone" label="Timezone" disabled
                        helper="Cluster backups use the instance timezone." />
                    <x-forms.input id="timeout" type="number" min="60" max="36000" label="Timeout" required
                        canGate="update" :canResource="$workload" helper="Maximum backup runtime in seconds." />
                    <x-forms.input label="Missing backup alert after" id="missingBackupNotificationDays" type="number"
                        min="0" max="365" suffix="days" required canGate="update" :canResource="$workload"
                        helper="Notify through backup failure channels after this many days without an execution. Use 0 to disable." />
                </div>
            </x-application.settings-section>

            <x-application.settings-section title="S3 storage"
                description="The volume is streamed from its server to this storage. The server gets only presigned URLs, never the S3 key.">
                <div class="grid gap-4 sm:grid-cols-2">
                    <x-forms.listbox id="s3StorageId" htmlId="cluster-volume-backup-schedule-s3" label="S3 storage"
                        placeholder="Select an S3 storage" :options="$s3Options" portal required
                        canGate="update" :canResource="$workload" />
                </div>
            </x-application.settings-section>

            <x-application.settings-section title="Retention"
                description="The first reached limit removes the oldest archive. Use 0 for unlimited retention.">
                <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
                    <x-forms.input label="Backups to keep" id="retentionAmountS3" type="number" min="0" required
                        canGate="update" :canResource="$workload" helper="Maximum number of recent S3 backups." />
                    <x-forms.input label="Days to keep" id="retentionDaysS3" type="number" min="0" required
                        canGate="update" :canResource="$workload" helper="Remove S3 backups older than this many days." />
                    <x-forms.input label="Maximum storage (GB)" id="retentionMaxStorageS3" type="number" min="0" step="any" required
                        canGate="update" :canResource="$workload" helper="Remove the oldest S3 backups after this total size is reached." />
                </div>
            </x-application.settings-section>

            @can('update', $workload)
                <div class="flex justify-end">
                    <x-forms.button type="submit" isHighlighted>Save</x-forms.button>
                </div>
            @endcan
        </form>

        @php
            $executionCount = $executions->total();
            $hasRunning = $executions->getCollection()->contains('status', 'running');
        @endphp
        <div @if ($hasRunning) wire:poll.5000ms @endif>
            <x-application.settings-section title="Executions"
                description="Archives in S3, with their size and SHA-256 checksum." flush>
                @if ($executionCount > 0)
                    <div class="data-table w-full overflow-x-auto">
                        <div class="data-table-header grid grid-cols-[6.5rem_minmax(11rem,1fr)_9.5rem_5rem_8rem_4.5rem] border-b border-neutral-200 bg-neutral-50 dark:border-white/[0.08] dark:bg-white/[0.05]">
                            <span>Status</span>
                            <span>Archive</span>
                            <span>Time</span>
                            <span>Size</span>
                            <span>Availability</span>
                            <span class="text-right">Actions</span>
                        </div>
                        @foreach ($executions as $execution)
                            @php
                                $finishedAt = $execution->finished_at ?? $execution->updated_at;
                                $live = $execution->status === 'success' && $execution->s3_uploaded === true && ! $execution->s3_storage_deleted;
                            @endphp
                            <div wire:key="cluster-volume-backup-execution-{{ $execution->id }}"
                                class="data-table-row grid grid-cols-[6.5rem_minmax(11rem,1fr)_9.5rem_5rem_8rem_4.5rem] min-h-16 items-center gap-x-3 border-b border-neutral-200 text-[12px] last:border-b-0 dark:border-white/[0.07]">
                                <span>
                                    <x-status-badge :status="$execution->status === 'running' ? 'In progress' : str($execution->status)->headline()->toString()"
                                        :type="match ($execution->status) { 'running' => 'warning', 'success' => 'success', 'failed' => 'error', default => 'neutral' }"
                                        :pulse="$execution->status === 'running'" />
                                </span>
                                <span class="min-w-0">
                                    <x-forms.copy-input :text="$execution->filename ?? 'No archive name'" />
                                    @if ($execution->sha256)
                                        <span class="mt-1 block truncate font-mono text-[10px] text-neutral-500 dark:text-fg-faint" title="SHA-256 {{ $execution->sha256 }}">sha256 {{ $execution->sha256 }}</span>
                                    @endif
                                </span>
                                <span class="text-[11px] text-neutral-500 dark:text-fg-faint">
                                    @if ($execution->status === 'running')
                                        Running for {{ calculateDuration($execution->created_at, now()) }}
                                    @else
                                        <span class="block text-black dark:text-fg">{{ $finishedAt->format('Y-m-d H:i:s') }}</span>
                                        {{ $finishedAt->diffForHumans() }} · {{ calculateDuration($execution->created_at, $finishedAt) }}
                                    @endif
                                </span>
                                <span class="tabular-nums text-neutral-500 dark:text-fg-dim">{{ $execution->size > 0 ? formatBytes($execution->size) : '-' }}</span>
                                <span class="flex flex-wrap gap-1">
                                    @foreach ($execution->s3Replicas as $replica)
                                        <x-status-badge wire:key="cluster-volume-backup-replica-{{ $replica->id }}"
                                            :label="$replica->s3?->name ?? 'Removed S3 storage'"
                                            :status="$replica->s3_storage_deleted ? 'deleted' : match ($replica->s3_uploaded) {
                                                true => null,
                                                false => 'failed',
                                                default => $execution->status === 'running' ? 'pending' : 'not uploaded',
                                            }"
                                            :type="$replica->s3_storage_deleted || $replica->s3_uploaded === null ? 'neutral' : ($replica->s3_uploaded ? 'success' : 'error')" />
                                    @endforeach
                                </span>
                                <span class="flex items-center justify-end gap-1">
                                    @if ($execution->status !== 'running')
                                        <x-modal-confirmation title="Confirm Backup Deletion?" isErrorButton canGate="delete" :canResource="$workload"
                                            submitAction="deleteBackup({{ $execution->id }})"
                                            :checkboxes="$live ? [['id' => 'delete_backup_s3', 'label' => 'Delete the archive permanently from S3']] : []"
                                            :actions="['This backup execution record will be deleted.']"
                                            confirmationText="{{ $execution->filename ?? $execution->uuid }}"
                                            confirmationLabel="Please confirm the execution of the actions by entering the Backup Filename below"
                                            shortConfirmationLabel="Backup Filename">
                                            <x-slot:trigger>
                                                <button type="button" class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                                    title="Delete backup" aria-label="Delete backup">
                                                    <x-reicon name="trash" class="size-3.5" />
                                                </button>
                                            </x-slot:trigger>
                                        </x-modal-confirmation>
                                    @endif
                                </span>
                                @if ($execution->message)
                                    <pre class="volume-backup-execution-message col-span-6 min-w-0 max-w-full max-h-20 overflow-y-auto overflow-x-hidden bg-transparent py-2 text-[11px] break-words whitespace-pre-wrap text-neutral-600 dark:text-fg-dim">{{ $execution->message }}</pre>
                                @endif
                            </div>
                        @endforeach
                        <x-table-pagination :from="$executions->firstItem() ?? 0" :to="$executions->lastItem() ?? 0"
                            :total="$executionCount" :current-page="$executions->currentPage()" :last-page="$executions->lastPage()"
                            wire-target="previousPage,nextPage" previous-action="previousPage" next-action="nextPage" />
                    </div>
                @else
                    <x-empty size="sm" title="No executions" description="Run the backup schedule to create its first execution."
                        icon-name="storages" />
                @endif
            </x-application.settings-section>
        </div>

        @can('delete', $workload)
            <x-application.settings-section title="Danger zone" description="Delete this backup schedule.">
                <x-modal-confirmation title="Confirm Backup Schedule Deletion?" isErrorButton buttonTitle="Delete backup schedule"
                    submitAction="deleteSchedule"
                    :checkboxes="[['id' => 'delete_associated_backups_s3', 'label' => 'Delete all S3 archives created by this schedule.']]"
                    :actions="['The backup schedule will be deleted.']"
                    confirmationText="{{ $backup->targetName() }}"
                    confirmationLabel="Please confirm the execution of the actions by entering the volume name below"
                    shortConfirmationLabel="Volume name" />
            </x-application.settings-section>
        @endcan
    @endif
</div>
