<div x-data="{ search: '' }" class="application-settings-form">
    <x-application.settings-section title="Backup schedules"
        description="Schedules currently writing backup data to this storage." flush>
        @if ($groupedBackups->count() === 0 && $volumeBackups->count() === 0)
            <x-empty title="No backup schedules use this storage"
                description="Select this storage from a database or volume backup schedule to see it here."
                icon-name="storages" size="sm" />
        @else
            <div class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
                <div class="relative w-full max-w-sm">
                    <x-reicon name="search"
                        class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                    <input x-model.debounce.150ms="search" type="search" placeholder="Search backup schedules"
                        class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-3! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
                </div>
            </div>

            <div class="overflow-x-auto">
                <div
                    class="grid min-w-[780px] grid-cols-[minmax(12rem,1fr)_9rem_7rem_minmax(12rem,1.2fr)_4.5rem] border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                    <div>Backup target</div>
                    <div>Frequency</div>
                    <div>Status</div>
                    <div>Storage</div>
                    <div class="text-right">Actions</div>
                </div>
                @foreach ($groupedBackups as $backups)
                    @php
                        $firstBackup = $backups->first();
                        $database = $firstBackup->database;
                        $databaseName = $database?->name ?? 'Deleted database';
                        $resourceLink = null;
                        $backupParams = null;
                        if ($database instanceof \App\Models\ServiceDatabase && $database->isOfApplication()) {
                            $application = $database->application;
                            $environment = $application?->environment;
                            $project = $environment?->project;
                            if ($project && $environment) {
                                $resourceLink = route('project.application.backup.index', [
                                    'project_uuid' => $project->uuid,
                                    'environment_uuid' => $environment->uuid,
                                    'application_uuid' => $application->uuid,
                                ]);
                            }
                        } elseif ($database && $database instanceof \App\Models\ServiceDatabase) {
                            $service = $database->service;
                            if ($service) {
                                $environment = $service->environment;
                                $project = $environment?->project;
                                if ($project && $environment) {
                                    $resourceLink = route('project.service.configuration', [
                                        'project_uuid' => $project->uuid,
                                        'environment_uuid' => $environment->uuid,
                                        'service_uuid' => $service->uuid,
                                    ]);
                                }
                            }
                        } elseif ($database instanceof \App\Models\StandalonePostgresql && $database->id === 0) {
                            $resourceLink = route('settings.backup');
                        } elseif ($database) {
                            $environment = $database->environment;
                            $project = $environment?->project;
                            if ($project && $environment) {
                                $resourceLink = route('project.database.backup.index', [
                                    'project_uuid' => $project->uuid,
                                    'environment_uuid' => $environment->uuid,
                                    'database_uuid' => $database->uuid,
                                ]);
                                $backupParams = [
                                    'project_uuid' => $project->uuid,
                                    'environment_uuid' => $environment->uuid,
                                    'database_uuid' => $database->uuid,
                                ];
                            }
                        }
                    @endphp
                    @foreach ($backups as $backup)
                        @php
                            $backupLink = $backupParams
                                ? route('project.database.backup.index', [
                                    ...$backupParams,
                                    'schedule' => $backup->uuid,
                                ])
                                : null;
                            $storageOptions = $allStorages->map(fn ($s3) => [
                                'value' => $s3->id,
                                'label' => $s3->name.($s3->is_usable ? '' : ' (unusable)'),
                                'disabled' => ! $s3->is_usable,
                            ])->values()->all();
                        @endphp
                        <div wire:key="database-backup-{{ $backup->id }}"
                            class="grid min-h-14 min-w-[780px] grid-cols-[minmax(12rem,1fr)_9rem_7rem_minmax(12rem,1.2fr)_4.5rem] items-center border-b border-neutral-200 px-4 py-2.5 text-[12px] last:border-b-0 dark:border-white/[0.07]"
                            x-show="search === '' || '{{ strtolower(addslashes($databaseName)) }}'.includes(search.toLowerCase()) || '{{ strtolower(addslashes($backup->frequency)) }}'.includes(search.toLowerCase())">
                            <div class="min-w-0">
                                @if ($resourceLink)
                                    <a class="truncate font-medium text-black hover:underline dark:text-fg"
                                        {{ wireNavigate() }} href="{{ $resourceLink }}">{{ $databaseName }}</a>
                                @else
                                    <span class="truncate font-medium text-black dark:text-fg">{{ $databaseName }}</span>
                                @endif
                            </div>
                            <div>
                                @if ($backupLink)
                                    <a class="text-neutral-500 hover:underline dark:text-fg-dim" {{ wireNavigate() }}
                                        href="{{ $backupLink }}">{{ $backup->frequency }}</a>
                                @else
                                    <span class="text-neutral-500 dark:text-fg-dim">{{ $backup->frequency }}</span>
                                @endif
                            </div>
                            <div class="flex items-center">
                                <x-status-badge :status="$backup->enabled ? 'Enabled' : 'Disabled'"
                                    :type="$backup->enabled ? 'success' : 'warning'" />
                            </div>
                            <div class="flex items-end gap-2">
                                <x-forms.listbox id="selectedStorages.{{ $backup->id }}" :options="$storageOptions"
                                    portal />
                                <button type="button" class="button shrink-0"
                                    wire:click="moveBackup({{ $backup->id }})">Move</button>
                            </div>
                            <div class="flex justify-end" wire:key="disableS3-{{ $backup->id }}">
                                <x-modal-confirmation title="Remove this storage from the backup schedule?"
                                    submitAction="disableS3({{ $backup->id }})" :confirmWithText="false"
                                    :confirmWithPassword="false" step2ButtonText="Remove storage"
                                    :actions="['Backups from this schedule will no longer be uploaded to this storage. S3 backup turns off when no other storage remains.']">
                                    <x-slot:trigger>
                                        <button type="button"
                                            class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                            title="Disable storage" aria-label="Remove this storage from the backup schedule">
                                            <x-reicon name="trash" class="size-3.5" />
                                        </button>
                                    </x-slot:trigger>
                                </x-modal-confirmation>
                            </div>
                        </div>
                    @endforeach
                @endforeach
                @foreach ($volumeBackups as $backup)
                    @php
                        $targetName = $backup->targetName();
                        $targetType = $backup->targetType();
                        $resource = $backup->targetResource();
                        $resourceName = $resource?->human_name ?? $resource?->name;
                        $storageOptions = $allStorages->map(fn ($s3) => [
                            'value' => $s3->id,
                            'label' => $s3->name.($s3->is_usable ? '' : ' (unusable)'),
                            'disabled' => ! $s3->is_usable,
                        ])->values()->all();
                    @endphp
                    <div wire:key="volume-backup-{{ $backup->id }}"
                        class="grid min-h-14 min-w-[780px] grid-cols-[minmax(12rem,1fr)_9rem_7rem_minmax(12rem,1.2fr)_4.5rem] items-center border-b border-neutral-200 px-4 py-2.5 text-[12px] last:border-b-0 dark:border-white/[0.07]"
                        x-show="search === '' || '{{ strtolower(addslashes($targetName)) }}'.includes(search.toLowerCase()) || '{{ strtolower(addslashes($targetType)) }}'.includes(search.toLowerCase()) || '{{ strtolower(addslashes($resourceName ?? '')) }}'.includes(search.toLowerCase()) || '{{ strtolower(addslashes($backup->frequency)) }}'.includes(search.toLowerCase())">
                        <div class="min-w-0">
                            <div class="truncate font-medium text-black dark:text-fg">{{ $targetName }}</div>
                            <div class="truncate text-neutral-500 dark:text-fg-dim">
                                {{ $targetType }}@if ($resourceName) · {{ $resourceName }} @endif
                            </div>
                        </div>
                        <div class="text-neutral-500 dark:text-fg-dim">{{ $backup->frequency }}</div>
                        <div class="flex items-center">
                            <x-status-badge :status="$backup->enabled ? 'Enabled' : 'Disabled'"
                                :type="$backup->enabled ? 'success' : 'warning'" />
                        </div>
                        <div class="flex items-end gap-2">
                            <x-forms.listbox id="selectedVolumeStorages.{{ $backup->id }}" :options="$storageOptions"
                                portal />
                            <button type="button" class="button shrink-0"
                                wire:click="moveVolumeBackup({{ $backup->id }})">Move</button>
                        </div>
                        <div class="flex justify-end" wire:key="disableVolumeS3-{{ $backup->id }}">
                            <x-modal-confirmation title="Remove this storage from the backup schedule?"
                                submitAction="disableVolumeS3({{ $backup->id }})" :confirmWithText="false"
                                :confirmWithPassword="false" step2ButtonText="Remove storage"
                                :actions="['Backups from this schedule will no longer be uploaded to this storage. S3 backup turns off when no other storage remains.']">
                                <x-slot:trigger>
                                    <button type="button"
                                        class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                        title="Disable storage" aria-label="Remove this storage from the backup schedule">
                                        <x-reicon name="trash" class="size-3.5" />
                                    </button>
                                </x-slot:trigger>
                            </x-modal-confirmation>
                        </div>
                    </div>
                @endforeach
            </div>
        @endif
    </x-application.settings-section>
</div>
