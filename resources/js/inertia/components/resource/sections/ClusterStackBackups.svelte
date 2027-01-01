<script lang="ts">
    // Sections\ClusterStackBackupsSection: livewire/project/cluster-stack/partials/backups.blade.php.
    import AppLink from '@/components/ui/AppLink.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import type { SectionResource } from '../section';

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            services: { uuid: string; title: string; isDatabase: boolean; backupsHref: string; backupSchedules: number }[];
        };
    } = $props();

    function schedules(count: number): string {
        return count === 0 ? 'No backup schedule' : `${count} backup ${count === 1 ? 'schedule' : 'schedules'}`;
    }
</script>

<SettingsSection title="Backups" description="Volume backups, and dump backups of databases, run for each service of the stack.">
    <div class="flex flex-col divide-y divide-neutral-200 dark:divide-white/[0.07]">
        {#each sectionProps.services as service (service.uuid)}
            <div class="flex flex-col gap-2 py-3 first:pt-0 last:pb-0 sm:flex-row sm:items-center sm:justify-between">
                <div class="flex min-w-0 items-center gap-3">
                    <div class="flex size-8 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 dark:bg-white/[0.06] dark:text-fg-dim">
                        <Reicon name={service.isDatabase ? 'database' : 'grid'} />
                    </div>
                    <div class="min-w-0">
                        <h4 class="truncate text-sm font-semibold text-black dark:text-fg">{service.title}</h4>
                        <p class="text-xs text-neutral-500 dark:text-fg-dim">{schedules(service.backupSchedules)}</p>
                    </div>
                </div>
                <AppLink class="button shrink-0" href={service.backupsHref}>Manage backups</AppLink>
            </div>
        {/each}
    </div>
</SettingsSection>
