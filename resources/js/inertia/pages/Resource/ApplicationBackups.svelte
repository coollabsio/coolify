<script lang="ts">
    // livewire/project/application/backup/index.blade.php (Livewire Project\Application\Backup\Index): the storage
    // backup schedules of an application inside the resource layout, with the "New scheduled backup" dialog
    // (Backup\Create). The list refreshes on BackupCreated, like the Livewire listener.
    import ResourceLayout from '@/components/resource/ResourceLayout.svelte';
    import type { ResourceLayoutData } from '@/components/resource/types';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import CreateSchedule from '@/components/volume-backups/CreateSchedule.svelte';
    import ScheduleTable from '@/components/volume-backups/ScheduleTable.svelte';
    import type { CreateProps, ScheduleRow } from '@/components/volume-backups/types';
    import { onTeamEvent } from '@/lib/realtime';

    let { layout, backups, search, create }: {
        layout: ResourceLayoutData;
        backups: ScheduleRow[];
        search: string;
        create: CreateProps | null;
    } = $props();

    onTeamEvent('BackupCreated', ['backups']);

    const enabledCount = $derived(backups.filter((backup) => backup.enabled).length);
    const executionCount = $derived(backups.reduce((sum, backup) => sum + backup.executions, 0));
</script>

{#snippet stat(label: string, value: number)}
    <div>
        <p class="text-xs font-medium text-neutral-500 dark:text-fg-dim">{label}</p>
        <p class="mt-1 text-xl font-semibold tabular-nums text-neutral-950 dark:text-fg">{value}</p>
    </div>
{/snippet}

<ResourceLayout {layout}>
    <div class="application-settings-form flex min-w-0 flex-col gap-6">
        <SettingsSection title="Storage backups"
            helper="Schedule backups for persistent volumes and directory mounts attached to this application.">
            {#snippet actions()}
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
            {/snippet}

            <div class="grid gap-4 sm:grid-cols-3">
                {@render stat('Schedules', backups.length)}
                {@render stat('Enabled', enabledCount)}
                {@render stat('Total executions', executionCount)}
            </div>
        </SettingsSection>

        <ScheduleTable variant="application" rows={backups} {search}
            helper="Persistent volume and directory backup schedules for this application."
            emptyDescription="Add a persistent volume or directory backup schedule to protect application data." />
    </div>
</ResourceLayout>
