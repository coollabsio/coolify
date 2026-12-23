<form wire:submit="submit" class="flex flex-col gap-6">
    <x-unsaved-bar action="submit" />

    <x-application.settings-section title="Backup schedule"
        description="Choose what to back up, when it runs, and how long it may run.">
        <x-slot:actions>
            <div class="flex items-center gap-2">
                @if (! $backupEnabled)
                    <x-forms.button type="button" wire:click="toggleEnabled" wire:loading.attr="disabled"
                        wire:target="toggleEnabled" isHighlighted>
                        Enable backup
                    </x-forms.button>
                @else
                    <x-forms.button type="button" wire:click="toggleEnabled" wire:loading.attr="disabled"
                        wire:target="toggleEnabled">
                        Disable backup
                    </x-forms.button>
                @endif
                <livewire:project.database.backup-now-button :backup="$backup"
                    :key="'backup-now-'.$backup->uuid" />
            </div>
        </x-slot:actions>

        <div class="space-y-5">
            @php
                $isServiceSqlDatabase = $backup->database instanceof \App\Models\ServiceDatabase
                    && str($backup->database->databaseType())->contains(['postgres', 'mysql', 'mariadb']);
            @endphp
            @if ($backup->database_type === 'App\Models\StandalonePostgresql' && $backup->database_id !== 0
                    || $backup->database_type === 'App\Models\StandaloneMysql'
                    || $backup->database_type === 'App\Models\StandaloneMariadb'
                    || $isServiceSqlDatabase)
                <div class="grid w-full gap-4">
                    <x-forms.listbox id="dumpAll" label="Database selection" onChange="instantSave" :options="[
                        ['value' => true, 'label' => 'All databases'],
                        ['value' => false, 'label' => 'Specific databases'],
                    ]" />
                    @if (! $backup->dump_all)
                        <div class="w-full" x-data="{
                            value: @entangle('databasesToBackup'),
                            draft: '',
                            get databases() {
                                return (this.value || '').split(',').map(name => name.trim()).filter(Boolean);
                            },
                            addDatabase() {
                                const names = this.draft.split(',').map(name => name.trim()).filter(Boolean);
                                if (names.length === 0) return;
                                this.value = [...new Set([...this.databases, ...names])].join(',');
                                this.draft = '';
                            },
                            removeDatabase(index) {
                                this.value = this.databases.filter((_, itemIndex) => itemIndex !== index).join(',');
                            },
                        }">
                            <label for="{{ $this->getId() }}-databases-to-back-up" class="mb-1.5 block text-sm font-medium">Databases to back up</label>
                            <div class="chip-input">
                                <template x-for="(database, index) in databases" :key="database">
                                    <span class="chip font-mono">
                                        <span x-text="database"></span>
                                        <button type="button" @click="removeDatabase(index)"
                                            class="chip-remove"
                                            :aria-label="`Remove ${database}`">
                                            <x-reicon name="x" class="size-3" />
                                        </button>
                                    </span>
                                </template>
                                <input id="{{ $this->getId() }}-databases-to-back-up" x-model="draft" @keydown.enter.prevent="addDatabase()"
                                    @keydown="if ($event.key === ',') { $event.preventDefault(); addDatabase(); }"
                                    @blur="addDatabase()" type="text"
                                    placeholder="Type a database and press Enter" />
                            </div>
                            <p class="mt-1.5 text-xs text-neutral-500 dark:text-fg-dim">
                                @if ($isServiceSqlDatabase)
                                    Add one or more database names. Leave empty to back up the database that the container env names.
                                @else
                                    Add one or more database names. Leave empty to include the default database.
                                @endif
                            </p>
                        </div>
                    @endif
                </div>
            @elseif ($backup->database_type === 'App\Models\StandaloneMongodb')
                <x-forms.input label="Databases to include"
                    helper="Use database:collection1,collection2|database2 to exclude selected collections. Leave empty to include all databases and collections."
                    id="databasesToBackup" />
            @elseif ($backup->database_type === 'App\Models\StandaloneClickhouse')
                <x-forms.input label="Databases to back up"
                    helper="Comma-separated database names. Leave empty to include the default database."
                    id="databasesToBackup" />
            @elseif ($backup->database_type === 'App\Models\StandaloneInfluxdb')
                <x-forms.input label="Bucket to back up"
                    helper="The InfluxDB bucket name. Leave empty to back up the default bucket."
                    id="databasesToBackup" />
            @elseif ($backup->database instanceof \App\Models\ServiceDatabase && str($backup->database->databaseType())->contains('cassandra'))
                <x-forms.input label="Keyspaces to back up"
                    helper="Comma-separated keyspace names. Leave empty to back up every keyspace except the system keyspaces."
                    id="databasesToBackup" />
            @elseif ($backup->database_type === 'App\Models\StandaloneSqlite')
                <x-forms.input label="Database files to back up"
                    helper="Comma-separated file names inside the data volume. Leave empty to back up every configured file."
                    id="databasesToBackup" />
            @endif

            <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
                <x-forms.input label="Frequency" id="frequency" required />
                <x-forms.input label="Timezone" id="timezone" disabled
                    helper="Uses the deployment server timezone, or the instance timezone when none is configured."
                    required />
                <x-forms.input label="Timeout" id="timeout" type="number" min="60"
                    helper="Maximum runtime in seconds of the complete backup run: the dumps and S3 uploads of all databases." required />
                <x-forms.input label="Missing backup alert after" id="missingBackupNotificationDays" type="number"
                    min="0" max="365" suffix="days" canGate="manageBackups" :canResource="$backup->database"
                    helper="Notify through backup failure channels after this many days without an execution. Use 0 to disable." required />
            </div>
        </div>
    </x-application.settings-section>

    @include('livewire.project.database.backup-edit.s3')
    @include('livewire.project.database.backup-edit.retention')
</form>
