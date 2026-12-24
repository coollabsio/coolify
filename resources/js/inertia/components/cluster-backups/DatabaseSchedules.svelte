<script lang="ts">
    // The list of livewire/project/cluster-application/database-backups.blade.php: the dump schedules of a cluster database,
    // the "New scheduled backup" dialog, and the "Import backup" dialog.
    import AppLink from '@/components/ui/AppLink.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import CreateScheduleDialog from './CreateScheduleDialog.svelte';
    import ImportForm from './ImportForm.svelte';
    import ScheduleStats from './ScheduleStats.svelte';
    import type { DatabaseList } from './types';

    let { list, storagesHref, canUpdate }: { list: DatabaseList; storagesHref: string; canUpdate: boolean } = $props();

    let importOpen = $state(false);
</script>

{#snippet actions()}
    {#if list.import}
        <ModalInput title="Import backup" buttonTitle="Import backup" bind:open={importOpen}>
            <ImportForm form={list.import} onqueued={() => (importOpen = false)} />
        </ModalInput>
    {/if}
    {#if list.create}
        <CreateScheduleDialog create={list.create} {storagesHref} />
    {/if}
{/snippet}

<SettingsSection title="Database backups" description="Automate database backups and track the latest execution for each schedule."
    actions={canUpdate ? actions : undefined}>
    {#if !list.supportsDumps}
        <Callout type="warning" title="Dump backups are not available">
            ClickHouse has no dump command that streams one archive without S3 keys on the server. Use a volume backup that stops the container instead.
        </Callout>
    {/if}

    <ScheduleStats schedules={list.schedules.length} enabled={list.enabled} executions={list.executions} />
</SettingsSection>

{#if list.schedules.length === 0}
    <Empty size="sm" title="No scheduled backups" description="Create a schedule to start protecting this database." iconName="storages" />
{:else}
    <div class="data-table overflow-x-auto rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
        <div class="data-table-header scheduled-backups-table-grid">
            <span>Schedule</span>
            <span>Latest run</span>
            <span>S3 storage</span>
            <span>Executions</span>
            <span class="text-right">Actions</span>
        </div>
        {#each list.schedules as schedule (schedule.uuid)}
            <div class="data-table-row scheduled-backups-table-grid text-[13px] text-neutral-700 dark:text-fg-dim">
                <AppLink href={schedule.href} class="min-w-0">
                    <span class="block truncate font-medium text-neutral-950 dark:text-fg">{schedule.frequency}</span>
                    <span class="block truncate text-[12px] text-neutral-500 dark:text-fg-dim">
                        {schedule.content} · {schedule.enabled ? 'Enabled' : 'Disabled'}
                    </span>
                </AppLink>
                <span>
                    <StatusBadge status={schedule.statusLabel} type={schedule.statusType} />
                    {#if schedule.lastRun}
                        <span class="ml-1 text-[11px] text-neutral-500 dark:text-fg-faint">{schedule.lastRun}</span>
                    {/if}
                </span>
                <span class="truncate" title={schedule.s3 ?? 'S3 storage unavailable'}>{schedule.s3 ?? 'Unavailable'}</span>
                <span class="tabular-nums">{schedule.executions}</span>
                <span class="flex justify-end">
                    <AppLink href={schedule.href} class="icon-button" title="Open backup schedule" aria-label="Open backup schedule">
                        <Reicon name="settings" class="size-3.5" />
                    </AppLink>
                </span>
            </div>
        {/each}
    </div>
{/if}
