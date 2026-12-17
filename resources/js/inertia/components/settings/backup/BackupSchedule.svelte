<script lang="ts" module>
    import type { ListboxOption } from '@/components/ui/Listbox.svelte';

    /** The endpoints of Web\Settings\BackupController that the instance backup page calls. */
    export type BackupPageUrls = {
        configure: string;
        description: string;
        beforeUpdate: string;
        schedule: string;
        toggle: string;
        toggleS3: string;
        backupNow: string;
        executions: string;
        cleanupFailed: string;
        cleanupDeleted: string;
        deleteExecution: string;
        download: string;
        downloadStatus: string;
        storages: string;
    };

    /** The saved fields of the schedule (BackupController::scheduleProps()), in the names that the endpoints take. */
    export type BackupScheduleFields = {
        enabled: boolean;
        frequency: string;
        database_backup_retention_amount_locally: number;
        database_backup_retention_days_locally: number;
        database_backup_retention_max_storage_locally: number;
        database_backup_retention_amount_s3: number;
        database_backup_retention_days_s3: number;
        database_backup_retention_max_storage_s3: number;
        save_s3: boolean;
        disable_local_backup: boolean;
        s3_storage_ids: number[];
        databases_to_backup: string | null;
        dump_all: boolean;
        timeout: number;
        missing_backup_notification_days: number;
    };

    export type BackupScheduleProps = BackupScheduleFields & {
        uuid: string;
        timezone: string;
        s3Storages: ListboxOption[];
        canManageBackups: boolean;
        canDelete: boolean;
        isRunning: boolean;
        s3Downloads: boolean;
    };

    /** What the optional `selection` snippet gets: the form, and the save of the whole form (instantSave()). */
    export type BackupScheduleSelectionContext = {
        form: BackupScheduleFields;
        save: () => Promise<void>;
        isFieldDirty: (key: keyof BackupScheduleFields) => boolean;
    };
</script>

<script lang="ts">
    // livewire/project/database/backup-edit/general.blade.php (with s3 and retention) for the instance database
    // (database_id 0: no database selection), and livewire/project/database/backup-now-button.blade.php.
    import { page, router, useForm } from '@inertiajs/svelte';
    import type { Snippet } from 'svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';

    let { backup, urls, selection }: {
        backup: BackupScheduleProps;
        urls: Pick<BackupPageUrls, 'schedule' | 'toggle' | 'toggleS3' | 'backupNow' | 'storages'>;
        /** The database selection of a team database (backup-edit/general.blade.php), above the schedule fields. */
        selection?: Snippet<[BackupScheduleSelectionContext]>;
    } = $props();

    const fieldsOf = (source: BackupScheduleFields): BackupScheduleFields => ({
        enabled: source.enabled,
        frequency: source.frequency,
        database_backup_retention_amount_locally: source.database_backup_retention_amount_locally,
        database_backup_retention_days_locally: source.database_backup_retention_days_locally,
        database_backup_retention_max_storage_locally: source.database_backup_retention_max_storage_locally,
        database_backup_retention_amount_s3: source.database_backup_retention_amount_s3,
        database_backup_retention_days_s3: source.database_backup_retention_days_s3,
        database_backup_retention_max_storage_s3: source.database_backup_retention_max_storage_s3,
        save_s3: source.save_s3,
        disable_local_backup: source.disable_local_backup,
        s3_storage_ids: [...source.s3_storage_ids],
        databases_to_backup: source.databases_to_backup,
        dump_all: source.dump_all,
        timeout: source.timeout,
        missing_backup_notification_days: source.missing_backup_notification_days,
    });

    // svelte-ignore state_referenced_locally (the values of mount())
    const form = useForm(fieldsOf(backup));
    // The values that the server last received (wire:dirty of the form).
    // svelte-ignore state_referenced_locally
    let synced = $state(fieldsOf(backup));
    let saving = $state(false);
    let toggling = $state(false);
    let queueing = $state(false);

    // Every save answers with the saved schedule. Livewire then shows the saved values (syncData() and
    // customValidate() can change save_s3, disable_local_backup, and the S3 storages) and nothing is dirty.
    function applySaved(keys: (keyof BackupScheduleFields)[] = ['enabled', 'save_s3', 'disable_local_backup', 's3_storage_ids']): void {
        const saved = fieldsOf(backup);
        for (const key of keys) {
            (form as unknown as Record<string, unknown>)[key] = saved[key];
            (synced as unknown as Record<string, unknown>)[key] = saved[key];
        }
    }

    // Field errors of the last save (the page answers with `errors`), like the error bag of BackupEdit.
    const errors = $derived((page.props.errors ?? {}) as Record<string, string>);
    const isDirty = $derived(JSON.stringify(form.data()) !== JSON.stringify(synced));
    const isFieldDirty = (key: keyof BackupScheduleFields): boolean => JSON.stringify(form[key]) !== JSON.stringify(synced[key]);

    function post(url: string, onFinish?: () => void): Promise<void> {
        const sent = { ...form.data(), s3_storage_ids: [...form.s3_storage_ids] };

        return new Promise((resolve) => {
            router.post(url, sent, {
                preserveScroll: true,
                preserveState: true,
                only: ['backup', 'errors'],
                onFinish: () => {
                    synced = { ...sent, s3_storage_ids: [...sent.s3_storage_ids] };
                    applySaved();
                    onFinish?.();
                    resolve();
                },
            });
        });
    }

    function submit(event?: SubmitEvent): void {
        event?.preventDefault();
        saving = true;
        post(urls.schedule, () => (saving = false));
    }

    function toggleEnabled(): void {
        toggling = true;
        router.post(urls.toggle, {}, {
            preserveScroll: true,
            preserveState: true,
            only: ['backup', 'errors'],
            onFinish: () => {
                applySaved(['enabled']);
                toggling = false;
            },
        });
    }

    function toggleS3(): void {
        toggling = true;
        post(urls.toggleS3, () => (toggling = false));
    }

    function backupNow(): void {
        queueing = true;
        router.post(urls.backupNow, {}, { preserveScroll: true, preserveState: true, only: ['backup', 'executions'], onFinish: () => (queueing = false) });
    }

    // wire:model.live of the S3 storages: updatedS3StorageIds() saves the form.
    function storagesChanged(value: ListboxValue): Promise<void> {
        form.s3_storage_ids = Array.isArray(value) ? value.map(Number) : [];

        return post(urls.schedule);
    }

    const localCopyOptions = [
        { value: 'false', label: 'Keep local backup' },
        { value: 'true', label: 'Delete after S3 upload' },
    ];
</script>

<div class="flex flex-col gap-6">
    <form onsubmit={submit} class="flex flex-col gap-6">
        <UnsavedBar dirty={isDirty} {saving} onsave={() => submit()} />

        <SettingsSection title="Backup schedule" description="Choose what to back up, when it runs, and how long it may run.">
            {#snippet actions()}
                <div class="flex items-center gap-2">
                    {#if !form.enabled}
                        <Button onclick={toggleEnabled} disabled={toggling} isHighlighted>
                            Enable backup
                        </Button>
                    {:else}
                        <Button onclick={toggleEnabled} disabled={toggling}>
                            Disable backup
                        </Button>
                    {/if}
                    <div>
                        <Button onclick={backupNow} loading={queueing} disabled={!backup.isRunning}
                            tooltip={!backup.isRunning ? 'The database must be running to start a backup.' : null}>Back up now</Button>
                    </div>
                </div>
            {/snippet}

            <div class="space-y-5">
                {@render selection?.({ form, save: () => post(urls.schedule), isFieldDirty })}
                <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
                    <Input label="Frequency" id="frequency" error={errors.frequency} required bind:value={form.frequency} dirty={isFieldDirty('frequency')} />
                    <Input label="Timezone" id="timezone" disabled value={backup.timezone}
                        helper="Uses the deployment server timezone, or the instance timezone when none is configured." required />
                    <Input label="Timeout" id="timeout" error={errors.timeout} type="number" min="60" bind:value={form.timeout} dirty={isFieldDirty('timeout')}
                        helper="Maximum runtime in seconds of the complete backup run: the dumps and S3 uploads of all databases." required />
                    <Input label="Missing backup alert after" id="missingBackupNotificationDays" error={errors.missing_backup_notification_days} type="number" min="0" max="365"
                        bind:value={form.missing_backup_notification_days} dirty={isFieldDirty('missing_backup_notification_days')}
                        disabled={!backup.canManageBackups}
                        helper="Notify through backup failure channels after this many days without an execution. Use 0 to disable." required />
                </div>
            </div>
        </SettingsSection>

        {#if backup.s3Storages.length === 0}
            <SettingsSection title="S3 storage" description="Send backup archives to a validated object storage destination." flush>
                <Empty title="No validated S3 storage"
                    description="Add and validate an S3 storage destination before enabling remote backups."
                    iconName="storages">
                    <AppLink class="button" href={urls.storages}>Open S3 storage</AppLink>
                </Empty>
            </SettingsSection>
        {:else}
            <SettingsSection title="S3 storage" description="Choose where remote backups are stored and whether local copies are retained.">
                {#snippet actions()}
                    {#if !form.save_s3}
                        <Button onclick={toggleS3} disabled={toggling} isHighlighted>Enable S3</Button>
                    {:else}
                        <Button onclick={toggleS3} disabled={toggling}>Disable S3</Button>
                    {/if}
                {/snippet}
                <div class="grid gap-4 sm:grid-cols-2">
                    <Listbox id="s3StorageIds" error={errors.s3_storage_ids} label="S3 storages" multiple portal
                        helper="Each backup is uploaded to every selected storage." placeholder="Select S3 storages"
                        options={backup.s3Storages} value={form.s3_storage_ids} onchange={storagesChanged} />
                    <Listbox id="disableLocalBackup" label="Local copy" portal disabled={!form.save_s3}
                        options={localCopyOptions} value={String(form.disable_local_backup)}
                        onchange={(value) => { form.disable_local_backup = value === 'true'; }} />
                </div>
            </SettingsSection>
        {/if}

        <SettingsSection title="Retention" description="The first reached limit removes the oldest backup. Use 0 for unlimited retention.">
            <div class="space-y-6">
                <div>
                    <h4 class="mb-2 text-xs! font-medium! text-neutral-500! dark:text-fg-dim!">Local backups</h4>
                    <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
                        <Input label="Backups to keep" id="databaseBackupRetentionAmountLocally" error={errors.database_backup_retention_amount_locally} type="number" min="0"
                            bind:value={form.database_backup_retention_amount_locally} dirty={isFieldDirty('database_backup_retention_amount_locally')}
                            helper="Maximum number of recent local backups of each database." required />
                        <Input label="Days to keep" id="databaseBackupRetentionDaysLocally" error={errors.database_backup_retention_days_locally} type="number" min="0"
                            bind:value={form.database_backup_retention_days_locally} dirty={isFieldDirty('database_backup_retention_days_locally')}
                            helper="Remove local backups older than this many days, counted from the newest backup of the same database." required />
                        <Input label="Maximum storage (GB)" id="databaseBackupRetentionMaxStorageLocally" error={errors.database_backup_retention_max_storage_locally} type="number" min="0" step="any"
                            bind:value={form.database_backup_retention_max_storage_locally} dirty={isFieldDirty('database_backup_retention_max_storage_locally')}
                            helper="Remove oldest local backups after the backups of all databases reach this total size. The newest backup of each database stays." required />
                    </div>
                </div>

                <div>
                    <h4 class="mb-2 text-xs! font-medium! text-neutral-500! dark:text-fg-dim!">S3 backups</h4>
                    <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
                        <Input label="Backups to keep" id="databaseBackupRetentionAmountS3" error={errors.database_backup_retention_amount_s3} type="number" min="0"
                            bind:value={form.database_backup_retention_amount_s3} dirty={isFieldDirty('database_backup_retention_amount_s3')}
                            helper="Maximum number of recent S3 backups of each database." required />
                        <Input label="Days to keep" id="databaseBackupRetentionDaysS3" error={errors.database_backup_retention_days_s3} type="number" min="0"
                            bind:value={form.database_backup_retention_days_s3} dirty={isFieldDirty('database_backup_retention_days_s3')}
                            helper="Remove S3 backups older than this many days, counted from the newest backup of the same database." required />
                        <Input label="Maximum storage (GB)" id="databaseBackupRetentionMaxStorageS3" error={errors.database_backup_retention_max_storage_s3} type="number" min="0" step="any"
                            bind:value={form.database_backup_retention_max_storage_s3} dirty={isFieldDirty('database_backup_retention_max_storage_s3')}
                            helper="Remove oldest S3 backups after the backups of all databases reach this total size. The newest backup of each database stays." required />
                    </div>
                </div>
            </div>
        </SettingsSection>
    </form>
</div>
