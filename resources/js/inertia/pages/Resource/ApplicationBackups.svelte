<script lang="ts">
    // livewire/project/application/backup/index.blade.php (Livewire Project\Application\Backup\Index): the storage
    // backup schedules of an application inside the resource layout, with the "New scheduled backup" dialog
    // (Backup\Create). A Docker Compose application also has the schedules of its database containers: "Add database
    // backup" (Project\Database\CreateScheduledBackup), their dialog (BackupEdit, ?backup_uuid= like the #[Url]
    // property: components/database-backups/ScheduleDialog.svelte), and the executions of every schedule
    // (Project\Service\BackupExecutions). The list refreshes on BackupCreated and ServiceStatusChanged.
    import { router } from '@inertiajs/svelte';
    import ScheduleDialog from '@/components/database-backups/ScheduleDialog.svelte';
    import type { ScheduleDialogProps } from '@/components/database-backups/types';
    import ResourceLayout from '@/components/resource/ResourceLayout.svelte';
    import type { ResourceLayoutData } from '@/components/resource/types';
    import type { ListboxOption } from '@/components/ui/Listbox.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import CreateDatabaseSchedule from '@/components/volume-backups/CreateDatabaseSchedule.svelte';
    import CreateSchedule from '@/components/volume-backups/CreateSchedule.svelte';
    import ScheduleTable from '@/components/volume-backups/ScheduleTable.svelte';
    import ServiceExecutions from '@/components/volume-backups/ServiceExecutions.svelte';
    import type { CreateProps, ScheduleRow, ServiceExecutionsPage } from '@/components/volume-backups/types';
    import { onTeamEvent } from '@/lib/realtime';

    let { layout, backups, search, isCompose, create, addStorageUrl, databaseCreate, executions, executionUrls, backup }: {
        layout: ResourceLayoutData;
        backups: ScheduleRow[];
        search: string;
        isCompose: boolean;
        create: CreateProps | null;
        /** Set when the application has nothing to back up: the page that adds a volume. */
        addStorageUrl: string | null;
        databaseCreate: { options: ListboxOption[]; url: string } | null;
        executions: ServiceExecutionsPage;
        executionUrls: { list: string; download: string; downloadStatus: string };
        backup: (ScheduleDialogProps & { databaseName: string }) | null;
    } = $props();

    onTeamEvent('BackupCreated', ['backups']);
    onTeamEvent('ServiceStatusChanged', ['backups']);

    const enabledCount = $derived(backups.filter((backup) => backup.enabled).length);
    const executionCount = $derived(backups.reduce((sum, backup) => sum + backup.executions, 0));

    let databaseCreateOpen = $state(false);
    let opening = $state(false);
    // The dialog of a database schedule; a dialog of ?backup_uuid= on page load keeps the focus on the close button.
    // svelte-ignore state_referenced_locally
    let backupOpen = $state(backup !== null);
    // svelte-ignore state_referenced_locally
    let backupOpenedOnLoad = $state(backup !== null);
    // A boolean: a reload of the rows must not open a dialog again that the user just closed.
    const hasBackup = $derived(backup !== null);
    $effect(() => {
        backupOpen = hasBackup;
    });

    function urlWith(backupUuid: string | null): string {
        const url = new URL(window.location.href);
        url.searchParams.delete('backup_uuid');
        if (backupUuid) {
            url.searchParams.set('backup_uuid', backupUuid);
        }
        return url.pathname + url.search;
    }

    // openSchedule() of a database schedule row.
    function openSchedule(row: ScheduleRow): void {
        backupOpenedOnLoad = false;
        opening = true;
        router.visit(urlWith(row.uuid), {
            only: ['backup', 'errors'], preserveState: true, preserveScroll: true, replace: true,
            onFinish: () => (opening = false),
        });
    }

    // closeScheduleModal() (modalClosed).
    function closeSchedule(): void {
        router.visit(urlWith(null), { only: ['backup', 'backups', 'errors'], preserveState: true, preserveScroll: true, replace: true });
    }
</script>

{#snippet stat(label: string, value: number)}
    <div>
        <p class="text-xs font-medium text-neutral-500 dark:text-fg-dim">{label}</p>
        <p class="mt-1 text-xl font-semibold tabular-nums text-neutral-950 dark:text-fg">{value}</p>
    </div>
{/snippet}

<ResourceLayout {layout}>
    {#if backup}
        {#key backup.uuid}
            <ScheduleDialog {backup} databaseName={backup.databaseName} bind:open={backupOpen} focusFirstField={!backupOpenedOnLoad}
                onclose={closeSchedule} />
        {/key}
    {/if}

    <div class="application-settings-form flex min-w-0 flex-col gap-6">
        {#snippet createActions()}
            {#if create}
                <ModalInput title="New scheduled backup">
                    {#snippet content()}
                        <button type="button" class="button button-highlighted">
                            <Reicon name="plus" class="size-3.5" />
                            Add
                        </button>
                    {/snippet}
                    <CreateSchedule {create} />
                </ModalInput>
            {/if}
            {#if databaseCreate}
                <ModalInput title="New database backup" bind:open={databaseCreateOpen}>
                    {#snippet content()}
                        <button type="button" class="button">
                            <Reicon name="database" class="size-3.5" />
                            Add database backup
                        </button>
                    {/snippet}
                    <CreateDatabaseSchedule options={databaseCreate.options} url={databaseCreate.url} resourceKind="application"
                        onsubmit={() => (databaseCreateOpen = false)} />
                </ModalInput>
            {/if}
        {/snippet}
        <SettingsSection actions={create || databaseCreate ? createActions : undefined} title={isCompose ? 'Backups' : 'Storage backups'}
            helper={isCompose
                ? 'Schedule backups for the databases, persistent volumes, and directory mounts of this application.'
                : 'Schedule backups for persistent volumes and directory mounts attached to this application.'}>

            <div class="grid gap-4 sm:grid-cols-3">
                {@render stat('Schedules', backups.length)}
                {@render stat('Enabled', enabledCount)}
                {@render stat('Total executions', executionCount)}
            </div>
        </SettingsSection>

        <ScheduleTable variant="application" rows={backups} {search}
            helper="Database, persistent volume, and directory backup schedules for this application."
            emptyDescription="Add a database, persistent volume, or directory backup schedule to protect application data."
            {addStorageUrl} onopen={openSchedule} {opening} />

        <ServiceExecutions {executions} urls={executionUrls} resourceKind="application" />
    </div>
</ResourceLayout>
