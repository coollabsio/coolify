<script lang="ts">
    // livewire/settings-backup.blade.php: the backup of the Coolify database. Web\Settings\BackupController
    // serves it; the schedule form and the executions list are the embedded Livewire components
    // project.database.backup-edit and project.database.backup-executions.
    import { router, useForm } from '@inertiajs/svelte';
    import BackupExecutions, { type ExecutionsPage } from '@/components/settings/backup/BackupExecutions.svelte';
    import BackupSchedule, { type BackupPageUrls, type BackupScheduleProps } from '@/components/settings/backup/BackupSchedule.svelte';
    import SettingsLayout from '@/components/settings/SettingsLayout.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';

    let { serverFunctional, serverUrl, database, backup, isBackupBeforeUpdateEnabled, urls, executions }: {
        serverFunctional: boolean;
        serverUrl: string;
        database: { name: string; uuid: string; user: string | null; description: string | null } | null;
        backup: BackupScheduleProps | null;
        isBackupBeforeUpdateEnabled: boolean;
        urls: BackupPageUrls;
        executions?: ExecutionsPage;
    } = $props();

    // svelte-ignore state_referenced_locally (the value of mount())
    const descriptionForm = useForm({ description: database?.description ?? '' });
    // svelte-ignore state_referenced_locally
    let syncedDescription = $state(database?.description ?? '');
    let configuring = $state(false);

    // After "Configure backup" the page gets the database: the form starts from its description.
    // svelte-ignore state_referenced_locally
    let configuredFor = $state(database?.uuid ?? null);
    $effect(() => {
        if (database && database.uuid !== configuredFor) {
            configuredFor = database.uuid;
            descriptionForm.description = database.description ?? '';
            syncedDescription = database.description ?? '';
        }
    });

    function saveDescription(event?: SubmitEvent): void {
        event?.preventDefault();
        const sent = descriptionForm.description;
        descriptionForm.post(urls.description, {
            preserveScroll: true,
            preserveState: true,
            only: ['database'],
            onFinish: () => (syncedDescription = sent),
        });
    }

    function configure(): void {
        configuring = true;
        router.post(urls.configure, {}, { preserveScroll: true, onFinish: () => (configuring = false) });
    }

    function saveBeforeUpdate(value: ListboxValue): Promise<void> {
        return new Promise((resolve) => {
            router.post(urls.beforeUpdate, { enabled: value === 'true' }, {
                preserveScroll: true,
                preserveState: true,
                only: ['isBackupBeforeUpdateEnabled'],
                onFinish: () => resolve(),
            });
        });
    }

    const enabledOptions = [
        { value: 'true', label: 'Enabled' },
        { value: 'false', label: 'Disabled' },
    ];
</script>

<SettingsLayout>
    <div class="application-settings-form mx-auto flex w-full max-w-none min-w-0 flex-col gap-6">
        {#if serverFunctional}
            {#if database && backup}
                <form onsubmit={saveDescription}>
                    <!-- Excludes is_backup_before_update_enabled (instantSave) so the bar does not flash. -->
                    <UnsavedBar dirty={descriptionForm.description !== syncedDescription} saving={descriptionForm.processing}
                        onsave={() => saveDescription()} />

                    <SettingsSection title="Instance database">
                        <div class="grid gap-4 lg:grid-cols-2">
                            <Input label="Name" readonly value={database.name} />
                            <Input label="Description" id="description" bind:value={descriptionForm.description}
                                dirty={descriptionForm.description !== syncedDescription} />
                            <div class="lg:col-span-2">
                                <Input label="UUID" readonly value={database.uuid} />
                            </div>
                            {#if database.user !== null}
                                <Input label="User" readonly value={database.user} />
                            {/if}
                        </div>
                    </SettingsSection>
                </form>

                {#key backup.uuid}
                    <BackupSchedule {backup} {urls} />
                {/key}

                <SettingsSection title="Backup before update"
                    description="Back up the Coolify database before an update is installed. If the backup fails, the update is not installed.">
                    <div class="max-w-md">
                        <Listbox id="is_backup_before_update_enabled" label="Database backup" options={enabledOptions}
                            value={String(isBackupBeforeUpdateEnabled)} onchange={saveBeforeUpdate}
                            helper="Runs this backup once before every manual or automatic update, in addition to the schedule. It does not run when the backup schedule is disabled." />
                    </div>
                </SettingsSection>

                {#if executions}
                    <BackupExecutions initial={executions} {urls} s3Downloads={backup.s3Downloads} />
                {/if}
            {:else}
                <SettingsSection title="Instance backup">
                    <Empty title="Backup is not configured"
                        description="Coolify needs an internal database resource to create automatic backups."
                        iconName="database" size="sm">
                        <Button onclick={configure} loading={configuring} isHighlighted>
                            Configure backup
                        </Button>
                    </Empty>
                </SettingsSection>
            {/if}
        {:else}
            <SettingsSection title="Instance backup">
                <Callout type="danger" title="Localhost is not ready">
                    Validate the localhost connection before configuring instance backups.
                    <AppLink href={serverUrl} class="font-medium underline">Open server settings</AppLink>
                </Callout>
            </SettingsSection>
        {/if}
    </div>
</SettingsLayout>
