<script lang="ts">
    // Sections\ClusterBackupsSection: livewire/project/cluster-application/partials/backups.blade.php with the Livewire
    // components DatabaseBackups, DatabaseImport, and VolumeBackups: the backup schedules of a cluster application or database,
    // or one schedule.
    import CreateScheduleDialog from '@/components/cluster-backups/CreateScheduleDialog.svelte';
    import DatabaseSchedules from '@/components/cluster-backups/DatabaseSchedules.svelte';
    import SchedulePage from '@/components/cluster-backups/SchedulePage.svelte';
    import ScheduleStats from '@/components/cluster-backups/ScheduleStats.svelte';
    import type { ClusterBackupsProps } from '@/components/cluster-backups/types';
    import { listenTeamEvent } from '@/components/server/api';
    import Callout from '@/components/ui/Callout.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import ScheduleTable from '@/components/volume-backups/ScheduleTable.svelte';
    import type { SectionRefresh, SectionResource } from '../section';

    let { resource, sectionProps, refresh }: {
        resource: SectionResource;
        sectionProps: ClusterBackupsProps;
        refresh: SectionRefresh;
    } = $props();

    const schedule = $derived(sectionProps.schedule);
    const showsDatabase = $derived(sectionProps.databases !== null || schedule?.kind === 'database');

    // The BackupCreated listener of DatabaseBackups.
    $effect(() => {
        if (showsDatabase) {
            return listenTeamEvent(resource.teamId ?? undefined, 'BackupCreated', () => void refresh());
        }
    });
</script>

<div class="flex min-w-0 flex-col gap-10">
    {#if showsDatabase}
        <div class="flex min-w-0 flex-col gap-6">
            {#each sectionProps.callouts as callout (callout.title)}
                <Callout type={callout.type} title={callout.title}>
                    {callout.text}
                    {#if callout.error}
                        <pre class="mt-2 max-h-32 overflow-y-auto text-[11px] break-words whitespace-pre-wrap">{callout.error}</pre>
                    {/if}
                </Callout>
            {/each}
            {#if sectionProps.databases}
                <DatabaseSchedules canUpdate={sectionProps.canUpdate} list={sectionProps.databases} storagesHref={sectionProps.urls.s3Storages} />
            {:else}
                {@render schedulePage()}
            {/if}
        </div>
    {/if}
    {#if sectionProps.volumes}
        {@const volumes = sectionProps.volumes}
        <div class="flex min-w-0 flex-col gap-6">
            <SettingsSection title="Storage backups"
                helper="Schedule backups of the volumes of this application to S3. Each backup is a full copy of the volume."
                actions={sectionProps.canUpdate ? volumeActions : undefined}>
                <ScheduleStats schedules={volumes.schedules.length} enabled={volumes.enabled} executions={volumes.executions} />
            </SettingsSection>
            <ScheduleTable variant="application" rows={volumes.schedules} helper="Volume backup schedules of this application."
                emptyDescription="Add a volume backup schedule to protect the data of this application."
                addStorageUrl={volumes.addStorageUrl}
                addStorageDescription="Backups copy the volumes of this application to S3. Add a volume in Persistent Storage first." />
        </div>
    {:else if schedule?.kind === 'volume'}
        <div class="flex min-w-0 flex-col gap-6">
            {@render schedulePage()}
        </div>
    {/if}
</div>

{#snippet volumeActions()}
    {#if sectionProps.volumes?.create}
        <CreateScheduleDialog create={sectionProps.volumes?.create} storagesHref={sectionProps.urls.s3Storages} />
    {/if}
{/snippet}

{#snippet schedulePage()}
    {#if schedule}
        {#key schedule.uuid}
            <SchedulePage {schedule} isDatabase={sectionProps.isDatabase} canUpdate={sectionProps.canUpdate}
                canDelete={sectionProps.canDelete} indexHref={sectionProps.urls.index} {refresh} />
        {/key}
    {/if}
{/snippet}
