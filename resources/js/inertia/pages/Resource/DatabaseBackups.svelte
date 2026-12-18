<script lang="ts">
    // livewire/project/database/backup/index.blade.php in the resource layout: the summary with "Import backup" and
    // "+ Add" (create-scheduled-backup.blade.php, import.blade.php), the schedules (ScheduleList, ScheduleDialog), and
    // the executions (ExecutionHistory). Server: App\Http\Controllers\Web\Database\DatabaseBackupsController.
    import { page, router } from '@inertiajs/svelte';
    import ResourceLayout from '@/components/resource/ResourceLayout.svelte';
    import type { ResourceLayoutData } from '@/components/resource/types';
    import { sectionRequest } from '@/components/resource/section';
    import DatabaseImport from '@/components/database-import/DatabaseImport.svelte';
    import ExecutionHistory from '@/components/database-backups/ExecutionHistory.svelte';
    import ScheduleDialog from '@/components/database-backups/ScheduleDialog.svelte';
    import ScheduleList from '@/components/database-backups/ScheduleList.svelte';
    import type {
        DatabaseBackupsCan,
        DatabaseBackupsDatabase,
        DatabaseBackupsUrls,
        ExecutionsPage,
        ImportState,
        ScheduleDialogProps,
        ScheduleRow,
    } from '@/components/database-backups/types';
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { onDestroy } from 'svelte';
    import { getEcho } from '@/lib/echo';
    import { onTeamEvent } from '@/lib/realtime';

    let { layout, database, can, schedules, executions, backup, urls, import: importState }: {
        layout: ResourceLayoutData;
        database: DatabaseBackupsDatabase;
        can: DatabaseBackupsCan;
        schedules: ScheduleRow[];
        executions: ExecutionsPage;
        backup: ScheduleDialogProps | null;
        urls: DatabaseBackupsUrls;
        import: ImportState;
    } = $props();

    const enabledCount = $derived(schedules.filter((schedule) => schedule.enabled).length);
    const executionCount = $derived(schedules.reduce((sum, schedule) => sum + schedule.executionsCount, 0));

    // ScheduledBackups listens to BackupCreated ($refresh).
    onTeamEvent('BackupCreated', ['schedules']);

    // BackupNowButton::refreshStatus() on DatabaseStatusChanged (user channel), ServiceChecked, and ServiceStatusChanged:
    // the open schedule dialog reloads the running state of "Back up now".
    const auth = (page.props.auth ?? {}) as { user?: { id: number } | null; team?: { id: number } | null };
    const echo = getEcho();
    if (echo) {
        const reloadRunning = () => {
            if (backup !== null) {
                router.reload({ only: ['backup'] });
            }
        };
        const userChannel = auth.user ? echo.private(`user.${auth.user.id}`) : null;
        const teamChannel = auth.team ? echo.private(`team.${auth.team.id}`) : null;
        userChannel?.listen('.DatabaseStatusChanged', reloadRunning);
        teamChannel?.listen('.ServiceChecked', reloadRunning);
        teamChannel?.listen('.ServiceStatusChanged', reloadRunning);
        onDestroy(() => {
            userChannel?.stopListening('.DatabaseStatusChanged', reloadRunning);
            teamChannel?.stopListening('.ServiceChecked', reloadRunning);
            teamChannel?.stopListening('.ServiceStatusChanged', reloadRunning);
        });
    }

    // The schedule dialog: ?schedule=<uuid> selects it, like ScheduledBackups::mount() and openSchedule().
    // svelte-ignore state_referenced_locally (a dialog of ?schedule= on page load)
    let dialogOpen = $state(backup !== null);
    // svelte-ignore state_referenced_locally
    let openedOnLoad = $state(backup !== null);

    function pageUrlWith(schedule: string | null): string {
        const url = new URL(page.url, window.location.origin);
        if (schedule) {
            url.searchParams.set('schedule', schedule);
        } else {
            url.searchParams.delete('schedule');
        }

        return url.pathname + url.search;
    }

    function openSchedule(uuid: string): void {
        openedOnLoad = false;
        router.get(pageUrlWith(uuid), {}, {
            only: ['backup', 'errors'],
            preserveState: true,
            preserveScroll: true,
            replace: true,
            onSuccess: () => (dialogOpen = backup !== null),
        });
    }

    // closeScheduleModal(): the list shows the saved schedule, and a reload must not open the dialog again.
    function closeSchedule(): void {
        router.get(pageUrlWith(null), {}, { only: ['backup', 'schedules', 'errors'], preserveState: true, preserveScroll: true, replace: true });
    }

    let frequency = $state('');
    let createOpen = $state(false);

    async function createSchedule(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        const sent = frequency;
        // @click="modalOpen=false" on the submit button, and `finally { $this->frequency = '' }`.
        createOpen = false;
        frequency = '';
        const result = await sectionRequest<{ redirect?: string }>(urls.create, { frequency: sent }, { reload: [] });
        if (result.ok && result.body?.redirect) {
            router.visit(result.body.redirect);
        }
    }
</script>

<ResourceLayout {layout} sectionClass="application-settings-workspace mt-4 w-full max-w-none min-w-0 lg:mt-0">
    <div class="application-settings-form flex min-w-0 flex-col gap-6">
        <SettingsSection title="Database backups"
            description="Automate database backups and track the latest execution for each schedule."
            actions={can.update ? summaryActions : undefined}>
            <div class="grid gap-4 sm:grid-cols-3">
                <div>
                    <p class="text-xs font-medium text-neutral-500 dark:text-fg-dim">Schedules</p>
                    <p class="mt-1 text-xl font-semibold tabular-nums text-neutral-950 dark:text-fg">
                        {schedules.length}
                    </p>
                </div>
                <div>
                    <p class="text-xs font-medium text-neutral-500 dark:text-fg-dim">Enabled</p>
                    <p class="mt-1 text-xl font-semibold tabular-nums text-neutral-950 dark:text-fg">
                        {enabledCount}
                    </p>
                </div>
                <div>
                    <p class="text-xs font-medium text-neutral-500 dark:text-fg-dim">Total executions</p>
                    <p class="mt-1 text-xl font-semibold tabular-nums text-neutral-950 dark:text-fg">
                        {executionCount}
                    </p>
                </div>
            </div>
        </SettingsSection>

        <ScheduleList {database} {schedules} {can} {urls} onopen={openSchedule}>
            {#snippet dialog()}
                {#if backup}
                    {#key backup.uuid}
                        <ScheduleDialog {backup} databaseName={database.name} bind:open={dialogOpen} focusFirstField={!openedOnLoad} onclose={closeSchedule} />
                    {/key}
                {/if}
            {/snippet}
        </ScheduleList>
        <ExecutionHistory initial={executions} {can} {urls} />
    </div>
</ResourceLayout>

{#snippet summaryActions()}
    <ModalInput title="Import backup" buttonTitle="Import backup">
        <DatabaseImport url={importState.url} />
    </ModalInput>
    <ModalInput title="New Scheduled Backup" isHighlightedButton buttonTitle="+ Add" bind:open={createOpen}>
        <form class="application-settings-form flex w-full flex-col gap-4" onsubmit={createSchedule}>
            <Input placeholder="0 0 * * * or daily" id="frequency" bind:value={frequency}
                helper="You can use every_minute, hourly, daily, weekly, monthly, yearly or a cron expression." label="Frequency"
                required />
            <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                <Button type="submit" isHighlighted>
                    Add schedule
                </Button>
            </div>
        </form>
    </ModalInput>
{/snippet}
