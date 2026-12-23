<script lang="ts">
    // livewire/project/shared/scheduled-task/all.blade.php (Sections\ScheduledTasksSection): the scheduled tasks of an
    // application or a service, the "New scheduled task" dialog (add.blade.php), and the task dialog (show.blade.php
    // with executions.blade.php), which opens with ?task_uuid= like the #[Url] property of the Livewire component.
    import Empty from '@/components/ui/Empty.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import type { SectionResource } from '../section';
    import AddTaskForm from '@/components/scheduled-tasks/AddTaskForm.svelte';
    import TaskDialog from '@/components/scheduled-tasks/TaskDialog.svelte';
    import { taskStatus, type ScheduledTasksProps, type Task } from '@/components/scheduled-tasks/types';

    let { sectionProps }: { resource: SectionResource; sectionProps: ScheduledTasksProps } = $props();

    let addOpen = $state(false);
    // The task of the dialog: the open task of the URL on the first render, then the row the user clicks.
    let openUuid = $state<string | null>(null);
    let openedFromUrl = $state(false);
    let initialised = false;
    $effect.pre(() => {
        if (!initialised) {
            initialised = true;
            openUuid = sectionProps.openTask;
            openedFromUrl = sectionProps.openTask !== null;
        }
    });

    const openTask = $derived<Task | null>(sectionProps.tasks.find((task) => task.uuid === openUuid) ?? null);

    function setTaskQuery(uuid: string | null): void {
        const url = new URL(window.location.href);
        if (uuid) {
            url.searchParams.set('task_uuid', uuid);
        } else {
            url.searchParams.delete('task_uuid');
        }
        window.history.replaceState(window.history.state, '', url);
    }

    function open(task: Task): void {
        openUuid = task.uuid;
        openedFromUrl = false;
        setTaskQuery(task.uuid);
    }

    function close(): void {
        openUuid = null;
        setTaskQuery(null);
    }
</script>

<div>
    {#if openTask}
        {#key openTask.uuid}
            <TaskDialog task={openTask} {sectionProps} onclose={close} fromUrl={openedFromUrl} />
        {/key}
    {/if}

    <SettingsSection id="scheduled-tasks-section" title="Scheduled tasks"
        helper="Run commands inside this resource automatically using a cron schedule." flush>
        {#snippet actions()}
            {#if sectionProps.canUpdate}
                <ModalInput title="New scheduled task" closeOutside={false} bind:open={addOpen}>
                    {#snippet content()}
                        <button type="button" class="button button-highlighted">
                            <Reicon name="plus" class="size-3.5" />
                            Add task
                        </button>
                    {/snippet}
                    <AddTaskForm {sectionProps} onsaved={() => (addOpen = false)} />
                </ModalInput>
            {/if}
        {/snippet}

        {#each sectionProps.tasks as task (task.uuid)}
            {@const status = taskStatus(task.status)}
            <div onclick={() => open(task)} onkeydown={(event) => event.key === 'Enter' && open(task)} role="button" tabindex="0"
                class="group flex cursor-pointer items-center gap-3 border-b border-neutral-200 px-4 py-3.5 transition-colors last:border-b-0 hover:bg-neutral-50 dark:border-white/[0.07] dark:hover:bg-white/[0.025]">
                <div
                    class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 ring-1 ring-neutral-200 dark:bg-white/[0.05] dark:text-fg-dim dark:ring-white/[0.07]">
                    <Reicon name="browser-terminal" class="size-[18px]" />
                </div>
                <div class="min-w-0 flex-1">
                    <div class="flex flex-wrap items-center gap-2">
                        <h4 class="truncate text-sm font-semibold text-black dark:text-fg">{task.name}</h4>
                        {#if !task.enabled}
                            <StatusBadge status="Disabled" />
                        {/if}
                        {#if task.container}
                            <code
                                class="rounded bg-neutral-100 px-1.5 py-0.5 font-mono text-[11px] text-neutral-600 dark:bg-white/[0.05] dark:text-fg-dim">{task.container}</code>
                        {/if}
                    </div>
                    <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                        Runs on
                        <code
                            class="ml-1 rounded bg-neutral-100 px-1.5 py-0.5 font-mono text-xs text-neutral-700 dark:bg-white/[0.05] dark:text-fg-dim">{task.frequency}</code>
                    </p>
                </div>
                <StatusBadge status={status.label} type={status.type} />
            </div>
        {:else}
            <Empty title="No scheduled tasks"
                description="Create a task to run maintenance commands, scripts, or recurring jobs automatically."
                iconName="browser-terminal" />
        {/each}
    </SettingsSection>
</div>
