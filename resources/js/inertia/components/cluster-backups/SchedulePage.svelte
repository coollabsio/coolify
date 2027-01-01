<script lang="ts">
    // One schedule of livewire/project/cluster-application/{database-backups,volume-backups}.blade.php: the settings, the
    // executions, and the danger zone.
    import { untrack } from 'svelte';
    import { sectionRequest, type SectionRefresh } from '@/components/resource/section';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { submitConfirmation } from '@/lib/confirmation';
    import Executions from './Executions.svelte';
    import type { Schedule, ScheduleForm } from './types';

    let { schedule, isDatabase, canUpdate, canDelete, indexHref, refresh }: {
        schedule: Schedule;
        /** The volume belongs to a database. */
        isDatabase: boolean;
        canUpdate: boolean;
        canDelete: boolean;
        indexHref: string;
        refresh: SectionRefresh;
    } = $props();

    // The form keeps its values when a poll replaces the props. `synced` holds the values that the server last received, like
    // the Livewire snapshot: it marks a changed field (wire:dirty).
    let form = $state<ScheduleForm>(untrack(() => ({ ...schedule.form })));
    let synced = $state<ScheduleForm>(untrack(() => ({ ...schedule.form })));
    let errors = $state<Record<string, string>>({});
    let busy = $state<'save' | 'toggle' | 'run' | null>(null);

    const isDump = $derived(schedule.kind === 'database');
    const dirty = (key: keyof ScheduleForm): boolean => form[key] !== synced[key];

    async function send(action: 'save' | 'toggle' | 'run', data: Record<string, unknown> = {}): Promise<void> {
        busy = action;
        synced = { ...form };
        const result = await sectionRequest(schedule.urls[action], data);
        busy = null;
        errors = result.errors;
    }

    const save = (): Promise<void> => send('save', { ...form });

    function setStopDuringBackup(value: ListboxValue): Promise<void> {
        form.stopDuringBackup = value === 'true';
        return save();
    }
</script>

<div class="flex items-center gap-2 text-[13px]">
    <AppLink class="text-neutral-500 hover:text-black dark:text-fg-dim dark:hover:text-fg" href={indexHref}>Backups</AppLink>
    <span class="text-neutral-400 dark:text-fg-faint">/</span>
    <span class="font-medium text-black dark:text-fg">{schedule.title}</span>
</div>

{#if !schedule.nodeSupportsBackups}
    {#if isDump}
        <Callout type="warning" title="The server cannot run dump backups">
            The server of this database does not report database.dump.v1 and database.restore.v1, or the database is not deployed. Upgrade Sentinel on it. Scheduled backups are skipped until then.
        </Callout>
    {:else}
        <Callout type="warning" title="The server cannot run backups">
            The server of this volume does not report volume.backup.v1. Upgrade Sentinel on it. Scheduled backups are skipped until then.
        </Callout>
    {/if}
{/if}

{#snippet scheduleActions()}
    <div class="flex items-center gap-2">
        <Button onclick={() => send('toggle')} disabled={busy === 'toggle'} isHighlighted={!schedule.enabled}>
            {schedule.enabled ? 'Disable backup' : 'Enable backup'}
        </Button>
        <Button onclick={() => send('run')} disabled={busy === 'run'}>{isDump ? 'Backup now' : 'Back up now'}</Button>
    </div>
{/snippet}

{#snippet numberFields()}
    <Input id="timeout" type="number" min="60" max="36000" label="Timeout" required disabled={!canUpdate}
        bind:value={form.timeout} error={errors.timeout} dirty={dirty('timeout')} helper="Maximum backup runtime in seconds." />
    <Input label="Missing backup alert after" id="missingBackupNotificationDays" type="number" min="0" max="365" required
        disabled={!canUpdate} bind:value={form.missingBackupNotificationDays} error={errors.missingBackupNotificationDays}
        dirty={dirty('missingBackupNotificationDays')}
        helper="Notify through backup failure channels after this many days without an execution. Use 0 to disable." />
{/snippet}

<form onsubmit={(event) => { event.preventDefault(); void save(); }} class="application-settings-form flex flex-col gap-6">
    <SettingsSection title="Backup schedule" actions={canUpdate ? scheduleActions : undefined}
        description="Choose when {isDump ? 'the database is dumped' : 'this volume is archived'} and how long each backup may run.">
        {#if schedule.target}
            <div class="mb-4 flex items-center justify-between gap-3 rounded-lg bg-neutral-50 px-3 py-2.5 ring-1 ring-neutral-200 dark:bg-white/[0.05] dark:ring-white/[0.07]">
                <span class="text-[12px] text-neutral-500 dark:text-fg-dim">{schedule.target.type}</span>
                <span class="truncate text-[12px] font-medium text-neutral-900 dark:text-fg">
                    {schedule.target.summary}
                </span>
            </div>

            <Callout type="warning" title="File-level consistency">
                A backup of a running application reads the files one after another, so it is not a snapshot of one point in time. Files that the application changes during the backup can be inconsistent with each other. Stopping the container during the backup is safer, but briefly interrupts the application.
                {#if isDatabase}
                    <span class="mt-2 block">For a database, use database backups on the Backups page: a dump is the safe backup of a running database.</span>
                {/if}
                <div class="mt-4">
                    <Listbox id="stopDuringBackup" label="Archive behavior" value={String(form.stopDuringBackup)} disabled={!canUpdate}
                        error={errors.stopDuringBackup} onchange={setStopDuringBackup}
                        options={[
                            { value: 'false', label: 'Keep the container running' },
                            { value: 'true', label: 'Stop the container during the backup' },
                        ]} />
                </div>
            </Callout>
        {/if}

        <div class={['grid gap-4 lg:grid-cols-2', !isDump && 'mt-4']}>
            <Input id="frequency" label="Frequency" required disabled={!canUpdate} bind:value={form.frequency}
                error={errors.frequency} dirty={dirty('frequency')}
                helper="Use every_minute, hourly, daily, weekly, monthly, yearly, or a cron expression." />
            <Input id="timezone" label="Timezone" disabled value={schedule.timezone} helper="Cluster backups use the instance timezone." />
            {#if isDump && schedule.hasDatabases}
                <Input id="databasesToBackup" label="Databases to backup" disabled={!canUpdate || synced.dumpAll}
                    bind:value={form.databasesToBackup} error={errors.databasesToBackup} dirty={dirty('databasesToBackup')}
                    helper="Comma separated list of databases. Empty: the initial database of the container." />
                <div class="flex items-end">
                    <Checkbox id="dumpAll" label="Backup all databases" disabled={!canUpdate} bind:checked={form.dumpAll}
                        helper="Dump every database of the instance into one archive." />
                </div>
            {/if}
            {@render numberFields()}
        </div>
    </SettingsSection>

    <SettingsSection title="S3 storage"
        description={isDump
            ? 'Sentinel streams the dump from the server of the database to this storage. The server gets only presigned URLs, never the S3 key.'
            : 'The volume is streamed from its server to this storage. The server gets only presigned URLs, never the S3 key.'}>
        <div class="grid gap-4 sm:grid-cols-2">
            <Listbox id="cluster-{schedule.kind}-backup-schedule-s3" label="S3 storage" placeholder="Select an S3 storage"
                options={schedule.s3Options} portal required disabled={!canUpdate} error={errors.s3StorageId}
                value={form.s3StorageId} onchange={(value) => { form.s3StorageId = String(value); }} />
        </div>
    </SettingsSection>

    <SettingsSection title="Retention"
        description="The first reached limit removes the oldest {isDump ? 'backup' : 'archive'}. Use 0 for unlimited retention.">
        <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            <Input label="Backups to keep" id="retentionAmountS3" type="number" min="0" required disabled={!canUpdate}
                bind:value={form.retentionAmountS3} error={errors.retentionAmountS3} dirty={dirty('retentionAmountS3')}
                helper="Maximum number of recent S3 backups." />
            <Input label="Days to keep" id="retentionDaysS3" type="number" min="0" required disabled={!canUpdate}
                bind:value={form.retentionDaysS3} error={errors.retentionDaysS3} dirty={dirty('retentionDaysS3')}
                helper="Remove S3 backups older than this many days." />
            <Input label="Maximum storage (GB)" id="retentionMaxStorageS3" type="number" min="0" step="any" required disabled={!canUpdate}
                bind:value={form.retentionMaxStorageS3} error={errors.retentionMaxStorageS3} dirty={dirty('retentionMaxStorageS3')}
                helper="Remove the oldest S3 backups after this total size is reached." />
        </div>
    </SettingsSection>

    {#if canUpdate}
        <div class="flex justify-end">
            <Button type="submit" isHighlighted loading={busy === 'save'}>Save</Button>
        </div>
    {/if}
</form>

<Executions {schedule} {refresh} />

{#if canDelete}
    <SettingsSection title="Danger zone" description="Delete this backup schedule.">
        <ModalConfirmation title="Confirm Backup Schedule Deletion?" isErrorButton buttonTitle="Delete backup schedule"
            checkboxes={[{ id: 'delete_associated_backups_s3', label: 'Delete all S3 archives created by this schedule.' }]}
            actions={['The backup schedule will be deleted.']}
            confirmationText={schedule.deleteConfirmation}
            confirmationLabel="Please confirm the execution of the actions by entering the {isDump ? 'Database Name' : 'volume name'} below"
            shortConfirmationLabel={isDump ? 'Database Name' : 'Volume name'}
            onsubmit={(payload) => submitConfirmation(schedule.urls.delete, payload, { only: ['sectionProps'] })} />
    </SettingsSection>
{/if}
