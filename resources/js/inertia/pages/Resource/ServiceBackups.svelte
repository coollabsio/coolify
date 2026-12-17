<script lang="ts">
    // livewire/project/service/volume-backup/index.blade.php (Livewire Project\Service\VolumeBackup\Index): the
    // database and storage backup schedules of a service, the "Edit backup schedule" dialog (?backup_uuid=, like the
    // #[Url] property), and the executions of every schedule (Project\Service\BackupExecutions). A database schedule
    // opens the dialog of the database backup pages (BackupEdit: components/database-backups/ScheduleDialog.svelte),
    // and "Database backup" is Project\Database\CreateScheduledBackup of the service; both call the endpoints of
    // Web\Database\DatabaseBackupsController.
    import { router } from '@inertiajs/svelte';
    import ScheduleDialog from '@/components/database-backups/ScheduleDialog.svelte';
    import DatabaseImport from '@/components/database-import/DatabaseImport.svelte';
    import type { ScheduleDialogProps } from '@/components/database-backups/types';
    import ResourceLayout from '@/components/resource/ResourceLayout.svelte';
    import type { ResourceLayoutData } from '@/components/resource/types';
    import { sectionRequest } from '@/components/resource/section';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import type { ListboxOption } from '@/components/ui/Listbox.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import CreateSchedule from '@/components/volume-backups/CreateSchedule.svelte';
    import ScheduleDanger from '@/components/volume-backups/ScheduleDanger.svelte';
    import ScheduleSettings from '@/components/volume-backups/ScheduleSettings.svelte';
    import ScheduleTable from '@/components/volume-backups/ScheduleTable.svelte';
    import ServiceExecutions from '@/components/volume-backups/ServiceExecutions.svelte';
    import type { CreateProps, ScheduleProps, ScheduleRow, ServiceExecutionsPage } from '@/components/volume-backups/types';
    import { onTeamEvent } from '@/lib/realtime';

    type DialogSchedule = { kind: 'storage'; subtitle: string } & ScheduleProps;

    let { layout, backups, search, canUpdate, databaseCreate, import: importProps, create, runUrl, executions, executionUrls, schedule, backup }: {
        layout: ResourceLayoutData;
        backups: ScheduleRow[];
        search: string;
        canUpdate: boolean;
        databaseCreate: { options: ListboxOption[]; url: string } | null;
        import: { options: ListboxOption[]; url: string } | null;
        create: CreateProps | null;
        runUrl: string;
        executions: ServiceExecutionsPage;
        executionUrls: { list: string; download: string; downloadStatus: string };
        schedule: DialogSchedule | null;
        backup: (ScheduleDialogProps & { databaseName: string }) | null;
    } = $props();

    onTeamEvent('BackupCreated', ['backups']);
    onTeamEvent('ServiceChecked', ['backups']);
    onTeamEvent('ServiceStatusChanged', ['backups']);

    let dropdownOpen = $state(false);
    let createOpen = $state(false);
    let activeSection = $state<'general' | 'danger'>('general');
    let scheduleOpen = $state(false);
    let opening = $state(false);
    $effect(() => {
        scheduleOpen = schedule !== null;
    });
    // The dialog of a database schedule; a dialog of ?backup_uuid= on page load keeps the focus on the close button.
    // svelte-ignore state_referenced_locally
    let backupOpen = $state(backup !== null);
    // svelte-ignore state_referenced_locally
    let backupOpenedOnLoad = $state(backup !== null);
    $effect(() => {
        backupOpen = backup !== null;
    });

    const enabledCount = $derived(backups.filter((backup) => backup.enabled).length);
    const executionCount = $derived(backups.reduce((sum, backup) => sum + backup.executions, 0));

    function urlWith(backupUuid: string | null): string {
        const url = new URL(window.location.href);
        url.searchParams.delete('backup_uuid');
        if (backupUuid) {
            url.searchParams.set('backup_uuid', backupUuid);
        }
        return url.pathname + url.search;
    }

    // openSchedule(): the dialog of a storage schedule (`schedule`) or of a database schedule (`backup`).
    function openSchedule(row: ScheduleRow): void {
        activeSection = 'general';
        backupOpenedOnLoad = false;
        opening = true;
        router.visit(urlWith(row.uuid), {
            only: ['schedule', 'backup', 'errors'], preserveState: true, preserveScroll: true, replace: true,
            onFinish: () => (opening = false),
        });
    }

    // closeScheduleModal() (modalClosed).
    function closeSchedule(): void {
        router.visit(urlWith(null), { only: ['schedule', 'backup', 'backups', 'errors'], preserveState: true, preserveScroll: true, replace: true });
    }

    function backupNow(row: ScheduleRow): void {
        void sectionRequest(runUrl, { type: row.kind, uuid: row.uuid }, { reload: ['backups'] });
    }

    // Project\Service\ImportBackup: one compatible database is selected on mount(), several need a pick.
    // svelte-ignore state_referenced_locally
    let importDatabaseUuid = $state<string | null>(importProps?.options.length === 1 ? (importProps.options[0].value as string) : null);

    // Project\Database\CreateScheduledBackup of the service: the first database is selected (mount()).
    let databaseCreateOpen = $state(false);
    // svelte-ignore state_referenced_locally
    let selectedDatabaseUuid = $state<string | null>((databaseCreate?.options[0]?.value as string | undefined) ?? null);
    let databaseFrequency = $state('');
    let databaseErrors = $state<Record<string, string>>({});

    async function createDatabaseSchedule(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (!databaseCreate) {
            return;
        }
        const sent = databaseFrequency;
        // @click="modalOpen=false" on the submit button, and `finally { $this->frequency = '' }`.
        databaseCreateOpen = false;
        databaseFrequency = '';
        if (!selectedDatabaseUuid) {
            databaseErrors = { selectedDatabaseUuid: 'Select a database owned by this service.' };
            return;
        }
        const result = await sectionRequest<{ redirect?: string }>(
            databaseCreate.url.replace('__database__', encodeURIComponent(selectedDatabaseUuid)), { frequency: sent }, { reload: [] },
        );
        databaseErrors = result.errors;
        if (result.ok && result.body?.redirect) {
            router.visit(result.body.redirect);
        }
    }
</script>

{#snippet stat(label: string, value: number)}
    <div>
        <p class="text-xs font-medium text-neutral-500 dark:text-fg-dim">{label}</p>
        <p class="mt-1 text-xl font-semibold tabular-nums text-neutral-950 dark:text-fg">{value}</p>
    </div>
{/snippet}

<ResourceLayout {layout}>
    <!-- The dialogs render into body (portal); the triggers are the table rows and the "Add backup" menu. -->
    <div class="hidden">
    {#if create}
        <ModalInput title="New storage backup" bind:open={createOpen}>
            {#snippet content()}<span></span>{/snippet}
            <CreateSchedule {create} />
        </ModalInput>
    {/if}
    {#if schedule}
        <ModalInput title="Edit backup schedule" subtitle={schedule.subtitle} bind:open={scheduleOpen} isLarge fixedHeight focusFirstField={false}
            onclose={closeSchedule}>
            {#snippet content()}<span></span>{/snippet}
            <div class="modal-flat-sections flex min-w-0 flex-col gap-6">
                <nav aria-label="Backup sections" class="flex min-w-0 flex-wrap gap-1 border-b border-neutral-200 pb-2 dark:border-white/[0.08]">
                    {#each [['general', 'General'], ['danger', 'Danger Zone']] as [key, label] (key)}
                        <button type="button" onclick={() => (activeSection = key as 'general' | 'danger')}
                            class={['inline-flex h-8 shrink-0 cursor-pointer items-center rounded-md px-3 text-[13px] font-medium transition-colors',
                                activeSection === key
                                    ? 'bg-coollabs/10 text-coollabs ring-1 ring-coollabs/25 dark:bg-brand/15 dark:text-brand-light dark:ring-brand-light/25'
                                    : 'text-neutral-500 hover:bg-black/5 hover:text-neutral-900 dark:text-fg-dim dark:hover:bg-white/[0.06] dark:hover:text-fg']}>
                            {label}
                        </button>
                    {/each}
                </nav>
                {#key schedule.uuid}
                    <div class={activeSection === 'general' ? '' : 'hidden'}>
                        <ScheduleSettings {schedule} reload={['schedule', 'backups']} />
                    </div>
                    <div class={activeSection === 'danger' ? '' : 'hidden'}>
                        <ScheduleDanger {schedule} />
                    </div>
                {/key}
            </div>
        </ModalInput>
    {/if}
    {#if backup}
        {#key backup.uuid}
            <ScheduleDialog {backup} databaseName={backup.databaseName} bind:open={backupOpen} focusFirstField={!backupOpenedOnLoad}
                onclose={closeSchedule} />
        {/key}
    {/if}
    {#if databaseCreate}
        <ModalInput title="New database backup" bind:open={databaseCreateOpen}>
            {#snippet content()}<span></span>{/snippet}
            <form class="application-settings-form flex w-full flex-col gap-4" onsubmit={createDatabaseSchedule}>
                <Listbox id="selectedDatabaseUuid" label="Database" options={databaseCreate.options} bind:value={selectedDatabaseUuid}
                    emptyText="No databases in this service support scheduled backups." required />
                {#if databaseErrors.selectedDatabaseUuid}
                    <p class="text-xs text-error">{databaseErrors.selectedDatabaseUuid}</p>
                {/if}
                <Input placeholder="0 0 * * * or daily" id="frequency" bind:value={databaseFrequency}
                    helper="You can use every_minute, hourly, daily, weekly, monthly, yearly or a cron expression." label="Frequency"
                    required />
                <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                    <Button type="submit" isHighlighted>
                        Add schedule
                    </Button>
                </div>
            </form>
        </ModalInput>
    {/if}
    </div>

    <div class="application-settings-form flex min-w-0 flex-col gap-6">
        <SettingsSection title="Backups" helper="Manage database, persistent volume, and directory backup schedules for this service.">
            {#snippet actions()}
                {#if canUpdate}
                    <ModalInput title="Import backup" buttonTitle="Import backup">
                        <div class="flex flex-col gap-6">
                            {#if !importProps || importProps.options.length === 0}
                                <Empty title="No compatible databases"
                                    description="This service does not contain a database that supports backup imports."
                                    iconName="database" size="sm" />
                            {:else}
                                {#if importProps.options.length > 1}
                                    <div class="max-w-sm">
                                        <Listbox id="selectedDatabaseUuid" label="Database" required placeholder="Select a database"
                                            options={importProps.options} bind:value={importDatabaseUuid} />
                                    </div>
                                {/if}
                                {#if importDatabaseUuid}
                                    {#key importDatabaseUuid}
                                        <DatabaseImport url={importProps.url.replace('__database__', encodeURIComponent(importDatabaseUuid))} />
                                    {/key}
                                {/if}
                            {/if}
                        </div>
                    </ModalInput>
                    <div class="relative">
                        <Button class="button-highlighted" onclick={() => (dropdownOpen = !dropdownOpen)} aria-haspopup="menu" aria-expanded={dropdownOpen}>
                            <Reicon name="plus" class="size-3.5" />
                            Add backup
                            <Reicon name="chevron-down" class="size-3 opacity-55" />
                        </Button>
                        {#if dropdownOpen}
                            <!-- svelte-ignore a11y_no_static_element_interactions -->
                            <div class="fixed inset-0 z-[89]" onclick={() => (dropdownOpen = false)} onkeydown={() => {}}></div>
                            <div role="menu" class="listbox-panel left-0! right-auto! z-[90]! w-52! min-w-52! sm:left-auto! sm:right-0!">
                                <button type="button" role="menuitem" class="listbox-option justify-start! gap-2.5!"
                                    onclick={() => { dropdownOpen = false; createOpen = true; }}>
                                    <Reicon name="storages" class="size-3.5" />
                                    Storage backup
                                </button>
                                {#if databaseCreate}
                                    <button type="button" role="menuitem" class="listbox-option justify-start! gap-2.5!"
                                        onclick={() => { dropdownOpen = false; databaseCreateOpen = true; }}>
                                        <Reicon name="database" class="size-3.5" />
                                        Database backup
                                    </button>
                                {/if}
                            </div>
                        {/if}
                    </div>
                {/if}
            {/snippet}

            <div class="grid gap-4 sm:grid-cols-3">
                {@render stat('Schedules', backups.length)}
                {@render stat('Enabled', enabledCount)}
                {@render stat('Total executions', executionCount)}
            </div>
        </SettingsSection>

        <ScheduleTable variant="service" rows={backups} {search} {canUpdate}
            helper="Database, persistent volume, and directory backup schedules for this service."
            emptyDescription="Add a database, persistent volume, or directory backup schedule to protect service data."
            onopen={openSchedule} onbackup={backupNow} {opening} />

        <ServiceExecutions {executions} urls={executionUrls} />
    </div>
</ResourceLayout>
