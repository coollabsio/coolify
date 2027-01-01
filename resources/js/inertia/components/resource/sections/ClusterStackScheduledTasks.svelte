<script lang="ts">
    // Sections\ClusterStackScheduledTasksSection: livewire/project/cluster-stack/partials/scheduled-tasks.blade.php. The tasks
    // of every service on one page. Each task runs in the container of its service.
    import type { ScheduledTasksProps } from '@/components/scheduled-tasks/types';
    import type { SectionResource } from '../section';
    import ScheduledTasks from './ScheduledTasks.svelte';

    let { resource, sectionProps }: {
        resource: SectionResource;
        sectionProps: { services: { uuid: string; title: string; tasks: ScheduledTasksProps }[] };
    } = $props();
</script>

<div class="flex flex-col gap-8">
    {#each sectionProps.services as service (service.uuid)}
        <div class="flex flex-col gap-2">
            <h3 class="text-sm font-semibold text-black dark:text-fg">{service.title}</h3>
            <ScheduledTasks {resource} sectionProps={service.tasks} sectionId="scheduled-tasks-section-{service.uuid}" />
        </div>
    {/each}
</div>
