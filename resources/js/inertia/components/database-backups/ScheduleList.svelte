<script lang="ts">
    // livewire/project/database/scheduled-backups.blade.php: the search, the schedules table, and the database type
    // form of a migrated service database. A row opens the schedule dialog (ScheduleDialog.svelte).
    import type { Snippet } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import { sectionRequest } from '@/components/resource/section';
    import S3StorageLabel from './S3StorageLabel.svelte';
    import type { DatabaseBackupsCan, DatabaseBackupsDatabase, DatabaseBackupsUrls, ScheduleRow } from './types';

    let { database, schedules, can, urls, onopen, dialog }: {
        database: DatabaseBackupsDatabase;
        schedules: ScheduleRow[];
        can: DatabaseBackupsCan;
        urls: DatabaseBackupsUrls;
        onopen: (uuid: string) => void;
        /** The schedule dialog, first in the list like the modal of the Livewire component. */
        dialog?: Snippet;
    } = $props();

    let search = $state('');
    let customType = $state('mysql');
    let settingType = $state(false);

    const query = $derived(search.toLowerCase());
    const matches = (row: ScheduleRow): boolean => query === ''
        || database.name.toLowerCase().includes(query)
        || row.frequency.toLowerCase().includes(query)
        || row.s3.names.join(', ').toLowerCase().includes(query);
    const hasMatches = $derived(schedules.some(matches));

    async function setCustomType(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        settingType = true;
        await sectionRequest(urls.customType, { custom_type: customType }, { reload: ['database', 'schedules'] });
        settingType = false;
    }

    function backupNow(row: ScheduleRow): void {
        void sectionRequest(urls.backupNow.replace('__backup__', row.uuid), {}, { reload: ['schedules', 'executions'] });
    }

    function onRowKeydown(event: KeyboardEvent, row: ScheduleRow): void {
        if (event.key === 'Enter' && event.target === event.currentTarget) {
            onopen(row.uuid);
        }
    }
</script>

<div class="flex min-w-0 flex-col gap-6">
    {@render dialog?.()}
    {#if database.needsCustomType}
        <form onsubmit={setCustomType} class="grid gap-4 p-5 sm:grid-cols-[minmax(0,1fr)_auto] sm:items-end">
            <div>
                <Listbox id="custom_type" label="Database type" bind:value={customType} options={[
                    { value: 'mysql', label: 'MySQL' },
                    { value: 'mariadb', label: 'MariaDB' },
                    { value: 'postgresql', label: 'PostgreSQL' },
                    { value: 'mongodb', label: 'MongoDB' },
                ]} />
                <p class="mt-2 text-xs text-neutral-500 dark:text-fg-dim">
                    Select the database engine before enabling automated backups.
                </p>
            </div>
            <Button type="submit" loading={settingType}>Set database type</Button>
        </form>
    {:else}
        {#if schedules.length > 0}
            <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                <div class="relative max-w-sm">
                    <Reicon name="search"
                        class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                    <input type="search" bind:value={search} aria-label="Search backups"
                        class="input h-8! w-full pl-8! text-[13px]!" placeholder="Search backups" />
                </div>
            </div>
        {/if}

        <SettingsSection title="Schedules" helper="Backup schedules of this database." flush={schedules.length > 0}>
            {#if schedules.length === 0}
                <Empty size="sm" title="No scheduled backups"
                    description="Create a schedule to start protecting this database."
                    iconName="storages" />
            {:else}
                <!-- Always in the DOM (x-cloak x-show): the table must not become the first child of the body. -->
                <div style:display={search !== '' && !hasMatches ? undefined : 'none'}>
                    <Empty size="sm" title="No matching backup schedules"
                        description="Try another database name, frequency, or storage name." />
                </div>
                <div class="data-table w-full overflow-x-auto" style:display={search === "" || hasMatches ? undefined : "none"}>
                    <div class="flex min-w-[48rem] flex-col">
                        <div class="data-table-header database-backup-table-grid">
                            <span>Schedule</span>
                            <span>Status</span>
                            <span>S3</span>
                            <span>Last run</span>
                            <span>Executions</span>
                            <span class="text-right">Actions</span>
                        </div>
                        {#each schedules as row (row.uuid)}
                            <div style:display={matches(row) ? undefined : "none"} onclick={() => onopen(row.uuid)} onkeydown={(event) => onRowKeydown(event, row)}
                                role="button" tabindex="0"
                                class="data-table-row database-backup-table-grid cursor-pointer text-left text-[13px] text-neutral-700 dark:text-fg-dim">
                                <span class="flex min-w-0 items-center gap-2">
                                    <span class="truncate font-medium text-neutral-950 dark:text-fg">{row.frequency}</span>
                                    {#if !row.enabled && row.hasLatest}
                                        <StatusBadge status="Disabled" />
                                    {/if}
                                </span>
                                <span class="flex items-center gap-2">
                                    <StatusBadge status={row.statusLabel} type={row.statusType} />
                                </span>
                                <span class="min-w-0">
                                    <S3StorageLabel enabled={row.s3.enabled} names={row.s3.names} tooltip={row.s3.tooltip} />
                                </span>
                                <span>{row.lastRun}</span>
                                <span>{row.executionsCount}</span>
                                <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
                                <span class="flex justify-end" onclick={(event) => event.stopPropagation()}
                                    onkeydown={(event) => event.key === 'Enter' && event.stopPropagation()}>
                                    <RowActions label="Backup schedule actions">
                                        {#if can.manageBackups}
                                            <RowAction disabled={!database.isRunning}
                                                title={!database.isRunning ? 'The database must be running to start a backup.' : null}
                                                onclick={() => backupNow(row)}>Back up now</RowAction>
                                        {/if}
                                        <RowAction onclick={() => onopen(row.uuid)}>Edit</RowAction>
                                    </RowActions>
                                </span>
                            </div>
                        {/each}
                    </div>
                </div>
            {/if}
        </SettingsSection>
    {/if}
</div>
