<script lang="ts">
    // livewire/project/shared/storages/volume-backups/general.blade.php (with s3 and retention) of Livewire
    // Project\Shared\Storages\VolumeBackups: the schedule, archive, S3, and retention settings of one volume or
    // directory backup. With `actionsInHeader` (the application schedule page) Enable/Disable and "Back up now" of the
    // section header show only below xl; ScheduleHeaderActions puts them into the top bar.
    import { untrack } from 'svelte';
    import { sectionRequest } from '@/components/resource/section';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { backupNow, toggleSchedule } from './actions';
    import type { ScheduleFields, ScheduleProps } from './types';

    let {
        schedule,
        actionsInHeader = false,
        reload = ['schedule'],
    }: {
        schedule: ScheduleProps;
        actionsInHeader?: boolean;
        /** The props that a save reloads. */
        reload?: string[];
    } = $props();

    const copy = (fields: ScheduleFields): ScheduleFields => ({ ...fields, s3StorageIds: [...fields.s3StorageIds] });

    // svelte-ignore state_referenced_locally (the values of mount())
    let form = $state<ScheduleFields>(copy(schedule.fields));
    // The values that the server last received (wire:dirty).
    // svelte-ignore state_referenced_locally
    let synced = $state<ScheduleFields>(copy(schedule.fields));
    let errors = $state<Record<string, string>>({});
    let saving = $state(false);
    let toggling = $state(false);
    let togglingS3 = $state(false);

    // A reload brings the saved schedule: like Livewire after a request, the saved values replace the sent ones.
    // svelte-ignore state_referenced_locally
    let lastFields = schedule.fields;
    $effect(() => {
        const fields = schedule.fields;
        untrack(() => {
            if (fields !== lastFields) {
                lastFields = fields;
                form.enabled = fields.enabled;
                form.saveToS3 = fields.saveToS3;
                form.disableLocalBackup = fields.disableLocalBackup;
                form.s3StorageIds = [...fields.s3StorageIds];
                synced = { ...copy(synced), enabled: fields.enabled, saveToS3: fields.saveToS3, disableLocalBackup: fields.disableLocalBackup, s3StorageIds: [...fields.s3StorageIds] };
            }
        });
    });

    const dirty = $derived(JSON.stringify(form) !== JSON.stringify(synced));
    const fieldDirty = (key: keyof ScheduleFields): boolean => JSON.stringify(form[key]) !== JSON.stringify(synced[key]);

    async function send(url: string, extra: Record<string, unknown> = {}): Promise<boolean> {
        const sent = { ...copy(form), ...extra };
        const result = await sectionRequest(url, sent, { reload });
        errors = result.errors;
        if (result.ok || Object.keys(result.errors).length > 0) {
            synced = copy(sent as ScheduleFields);
        }
        return result.ok;
    }

    async function save(event?: SubmitEvent): Promise<void> {
        event?.preventDefault();
        saving = true;
        try {
            await send(schedule.urls.save);
        } finally {
            saving = false;
        }
    }

    async function toggleEnabled(): Promise<void> {
        toggling = true;
        try {
            if (await toggleSchedule(schedule, reload)) {
                form.enabled = !form.enabled;
                synced.enabled = form.enabled;
            }
        } finally {
            toggling = false;
        }
    }

    async function toggleS3(): Promise<void> {
        togglingS3 = true;
        try {
            await send(schedule.urls.toggleS3);
        } finally {
            togglingS3 = false;
        }
    }

    // wire:model.live of the S3 storages: updatedS3StorageIds() saves the form.
    function storagesChanged(value: ListboxValue): Promise<boolean> {
        form.s3StorageIds = Array.isArray(value) ? value.map(Number) : [];
        return send(schedule.urls.save, { s3StoragesChanged: true });
    }

    // The "Archive behavior" listbox saves the form (onChange="instantSave").
    function archiveChanged(value: ListboxValue): Promise<void> {
        form.stopDuringBackup = value === 'true';
        return save();
    }

    const canUpdate = $derived(schedule.canUpdate);
</script>

{#snippet scheduleActions()}
    {#if !form.enabled}
        <Button onclick={toggleEnabled} disabled={toggling} isHighlighted>Enable backup</Button>
    {:else}
        <Button onclick={toggleEnabled} disabled={toggling}>Disable backup</Button>
    {/if}
    <Button onclick={() => backupNow(schedule)}>Back up now</Button>
{/snippet}

<form onsubmit={save} class="application-settings-form flex flex-col gap-6">
    <UnsavedBar {dirty} {saving} onsave={() => save()} />

    <SettingsSection title="Backup schedule" description="Choose when this storage is archived and how long each backup may run.">
        {#snippet actions()}
            <!-- Below xl the header bar is hidden, so keep the buttons here. -->
            <div class={['flex items-center gap-2', actionsInHeader && 'xl:hidden']}>
                {@render scheduleActions()}
            </div>
        {/snippet}

        <div class="mb-4 flex items-center justify-between gap-3 rounded-lg bg-neutral-50 px-3 py-2.5 ring-1 ring-neutral-200 dark:bg-white/[0.05] dark:ring-white/[0.07]">
            <span class="text-[12px] text-neutral-500 dark:text-fg-dim">{schedule.targetType}</span>
            <span class="truncate text-[12px] font-medium text-neutral-900 dark:text-fg">{schedule.targetName}</span>
        </div>

        <Callout type="warning" title="File-level consistency">
            Archives created while the application writes to this storage can be inconsistent. Stopping containers
            during the archive is safer, but briefly interrupts the application.
            <div class="mt-4">
                <Listbox id="stopDuringBackup" label="Archive behavior" value={String(form.stopDuringBackup)} onchange={archiveChanged}
                    options={[
                        { value: 'false', label: 'Keep containers running' },
                        { value: 'true', label: 'Stop containers during archive' },
                    ]} />
            </div>
        </Callout>

        <div class="mt-4 grid gap-4 lg:grid-cols-2">
            <Input id="frequency" label="Frequency" required bind:value={form.frequency} error={errors.frequency} dirty={fieldDirty('frequency')}
                helper="Use every_minute, hourly, daily, weekly, monthly, yearly, or a cron expression." />
            <Input id="timezone" label="Timezone" disabled value={schedule.timezone}
                helper="Uses the backup server timezone, or the instance timezone when none is configured." required />
            <Input id="timeout" type="number" min="60" max="36000" label="Timeout" bind:value={form.timeout} error={errors.timeout} dirty={fieldDirty('timeout')}
                helper="Maximum backup runtime in seconds." required />
            <Input label="Missing backup alert after" id="missingBackupNotificationDays" type="number" min="0" max="365"
                bind:value={form.missingBackupNotificationDays} error={errors.missingBackupNotificationDays} dirty={fieldDirty('missingBackupNotificationDays')}
                helper="Notify through backup failure channels after this many days without an execution. Use 0 to disable." required />
        </div>
    </SettingsSection>

    {#if schedule.s3Storages.length === 0}
        <SettingsSection title="S3 storage" description="Send volume backup archives to a validated object storage destination." flush>
            <Empty title="No validated S3 storage"
                description="Add and validate an S3 storage destination before enabling remote backups."
                iconName="storages">
                <AppLink class="button" href={schedule.urls.storages}>Open S3 storage</AppLink>
            </Empty>
        </SettingsSection>
    {:else}
        <SettingsSection title="S3 storage" description="Choose where remote copies are stored and whether local archives are retained.">
            {#snippet actions()}
                {#if !form.saveToS3}
                    <Button onclick={toggleS3} disabled={togglingS3} isHighlighted authDisabled={!canUpdate}>Enable S3</Button>
                {:else}
                    <Button onclick={toggleS3} disabled={togglingS3} authDisabled={!canUpdate}>Disable S3</Button>
                {/if}
            {/snippet}
            <div class="grid gap-4 sm:grid-cols-2">
                <Listbox id="s3StorageIds" label="S3 storages" multiple portal disabled={!canUpdate} error={errors.s3StorageIds}
                    helper="Each backup is uploaded to every selected storage." placeholder="Select S3 storages"
                    options={schedule.s3Storages} value={form.s3StorageIds} onchange={storagesChanged} />
                <Listbox id="disableLocalBackup" label="Local copy" disabled={!form.saveToS3 || !canUpdate}
                    value={String(form.disableLocalBackup)} onchange={(value) => { form.disableLocalBackup = value === 'true'; }}
                    options={[
                        { value: 'false', label: 'Keep local backup' },
                        { value: 'true', label: 'Delete after S3 upload' },
                    ]} />
            </div>
        </SettingsSection>
    {/if}

    <SettingsSection title="Retention" description="The first reached limit removes the oldest archive. Use 0 for unlimited retention.">
        <div>
            <h3 class="mb-3 text-sm font-semibold text-black dark:text-fg">Local backups</h3>
            <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
                <Input label="Backups to keep" id="retentionAmountLocally" type="number" min="0" disabled={!canUpdate}
                    bind:value={form.retentionAmountLocally} error={errors.retentionAmountLocally} dirty={fieldDirty('retentionAmountLocally')}
                    helper="Maximum number of recent local backups." required />
                <Input label="Days to keep" id="retentionDaysLocally" type="number" min="0" disabled={!canUpdate}
                    bind:value={form.retentionDaysLocally} error={errors.retentionDaysLocally} dirty={fieldDirty('retentionDaysLocally')}
                    helper="Remove local backups older than this many days." required />
                <Input label="Maximum storage (GB)" id="retentionMaxStorageLocally" type="number" min="0" step="any" disabled={!canUpdate}
                    bind:value={form.retentionMaxStorageLocally} error={errors.retentionMaxStorageLocally} dirty={fieldDirty('retentionMaxStorageLocally')}
                    helper="Remove the oldest local backups after this total size is reached." required />
            </div>
        </div>

        <div class="mt-6 border-t border-neutral-200 pt-6 dark:border-white/[0.06]">
            <h3 class="mb-3 text-sm font-semibold text-black dark:text-fg">S3 backups</h3>
            <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
                <Input label="Backups to keep" id="retentionAmountS3" type="number" min="0" disabled={!canUpdate}
                    bind:value={form.retentionAmountS3} error={errors.retentionAmountS3} dirty={fieldDirty('retentionAmountS3')}
                    helper="Maximum number of recent S3 backups." required />
                <Input label="Days to keep" id="retentionDaysS3" type="number" min="0" disabled={!canUpdate}
                    bind:value={form.retentionDaysS3} error={errors.retentionDaysS3} dirty={fieldDirty('retentionDaysS3')}
                    helper="Remove S3 backups older than this many days." required />
                <Input label="Maximum storage (GB)" id="retentionMaxStorageS3" type="number" min="0" step="any" disabled={!canUpdate}
                    bind:value={form.retentionMaxStorageS3} error={errors.retentionMaxStorageS3} dirty={fieldDirty('retentionMaxStorageS3')}
                    helper="Remove the oldest S3 backups after this total size is reached." required />
            </div>
        </div>
    </SettingsSection>
</form>
