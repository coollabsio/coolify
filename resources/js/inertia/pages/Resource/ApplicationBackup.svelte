<script lang="ts">
    // livewire/project/application/backup/show.blade.php (Livewire Project\Application\Backup\Show): one storage
    // backup schedule of an application (Shared\Storages\VolumeBackups with the actions in the top bar). The
    // application menu stays one Back away in the main sidebar; the page shows the menu of the schedule.
    import ResourceLayout from '@/components/resource/ResourceLayout.svelte';
    import type { ResourceLayoutData } from '@/components/resource/types';
    import BackupNav, { type BackupNavLinks } from '@/components/volume-backups/BackupNav.svelte';
    import ScheduleDanger from '@/components/volume-backups/ScheduleDanger.svelte';
    import ScheduleHeaderActions from '@/components/volume-backups/ScheduleHeaderActions.svelte';
    import ScheduleExecutions from '@/components/volume-backups/ScheduleExecutions.svelte';
    import ScheduleSettings from '@/components/volume-backups/ScheduleSettings.svelte';
    import type { ScheduleProps } from '@/components/volume-backups/types';

    let { layout, section, backupNav, schedule }: {
        layout: ResourceLayoutData;
        section: 'general' | 'executions' | 'danger';
        backupNav: BackupNavLinks;
        schedule: ScheduleProps;
    } = $props();
</script>

<ResourceLayout {layout} navOnly checker={false}>
    <BackupNav nav={backupNav} {section} />
    <ScheduleHeaderActions {schedule} />

    <div class="min-w-0">
        {#key section}
            <div>
                {#if section === 'executions'}
                    <ScheduleExecutions {schedule} />
                {:else if section === 'danger'}
                    <ScheduleDanger {schedule} />
                {:else}
                    <ScheduleSettings {schedule} actionsInHeader />
                {/if}
            </div>
        {/key}
    </div>
</ResourceLayout>
