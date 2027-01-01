<script lang="ts">
    // The "Edit scheduled task" dialog of livewire/project/shared/scheduled-task/all.blade.php with show.blade.php:
    // the task settings, the executions, and the danger zone.
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import DangerZone from '@/components/ui/DangerZone.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { sectionRequest } from '@/components/resource/section';
    import { submitConfirmation, type ConfirmationPayload } from '@/lib/confirmation';
    import TaskExecutions from './TaskExecutions.svelte';
    import { taskUrl, type ScheduledTasksProps, type Task } from './types';

    let { task, sectionProps, onclose }: {
        task: Task;
        sectionProps: ScheduledTasksProps;
        onclose: () => void;
    } = $props();

    type Fields = { name: string; command: string; frequency: string; container: string; timeout: string | number; useShell: boolean };

    function fieldsOf(source: Task): Fields {
        return {
            name: source.name,
            command: source.command,
            frequency: source.frequency,
            container: source.container ?? '',
            timeout: source.timeout,
            useShell: source.useShell,
        };
    }

    let open = $state(true);
    let activeSection = $state<'general' | 'executions' | 'danger'>('general');
    let saved = $state<Fields>(fieldsOf(task));
    let form = $state<Fields>(fieldsOf(task));
    let errors = $state<Record<string, string>>({});
    let saving = $state(false);
    let busy = $state<string | null>(null);

    const dirty = $derived(JSON.stringify(form) !== JSON.stringify(saved));
    const canUpdate = $derived(sectionProps.canUpdate);
    const sections = $derived<[typeof activeSection, string][]>([
        ['general', 'General'],
        ['executions', 'Executions'],
        ...(canUpdate ? [['danger', 'Danger Zone'] as [typeof activeSection, string]] : []),
    ]);

    async function submit(event?: SubmitEvent): Promise<void> {
        event?.preventDefault();
        if (!canUpdate) {
            return;
        }
        saving = true;
        const result = await sectionRequest(taskUrl(sectionProps, task.uuid), { ...form, isEnabled: task.enabled });
        saving = false;
        errors = result.errors;
        if (result.ok && result.body && 'saved' in result.body) {
            form = { ...form, name: form.name.trim(), command: form.command.trim(), frequency: form.frequency.trim(), container: form.container.trim() };
            saved = { ...form };
        } else if (result.ok) {
            // Show::syncData(): an invalid cron expression restores the saved schedule.
            form.frequency = saved.frequency;
        }
    }

    async function run(action: 'toggle' | 'execute'): Promise<void> {
        busy = action;
        await sectionRequest(taskUrl(sectionProps, task.uuid, action));
        busy = null;
    }

    async function remove(payload: ConfirmationPayload): Promise<true> {
        await submitConfirmation(taskUrl(sectionProps, task.uuid, 'delete'), payload, { only: ['sectionProps'] });
        open = false;
        return true;
    }
</script>

<!-- Livewire renders this dialog already open, so only x-trap sets the focus: on the first tabbable element. -->
<ModalInput title="Edit scheduled task" subtitle={task.name} bind:open isLarge fixedHeight {onclose} focusFirstField={false}>
    {#snippet content()}<span></span>{/snippet}

    <div class="flex min-w-0 flex-col gap-6">
        <nav aria-label="Scheduled task sections"
            class="flex min-w-0 flex-wrap gap-1 border-b border-neutral-200 pb-2 dark:border-white/[0.08]">
            {#each sections as [key, label] (key)}
                <button type="button" onclick={() => (activeSection = key)}
                    class={['inline-flex h-8 shrink-0 cursor-pointer items-center rounded-md px-3 text-[13px] font-medium transition-colors',
                        activeSection === key
                            ? 'bg-coollabs/10 text-coollabs ring-1 ring-coollabs/25 dark:bg-brand/15 dark:text-brand-light dark:ring-brand-light/25'
                            : 'text-neutral-500 hover:bg-black/5 hover:text-neutral-900 dark:text-fg-dim dark:hover:bg-white/[0.06] dark:hover:text-fg']}>
                    {label}
                </button>
            {/each}
        </nav>

        {#if !task.enabled && task.disabledReason}
            <Callout type="danger" title="Disabled because it keeps failing">
                {task.disabledReason} Fix the task, then click Enable.
            </Callout>
        {/if}

        <form onsubmit={submit} class="application-settings-form flex flex-col" hidden={activeSection !== 'general'}>
            <UnsavedBar {dirty} {saving} onsave={() => submit()} onreset={() => (form = { ...saved })} />
            <SettingsSection id="task-configuration-section" title="Task configuration"
                helper="Configure when this task runs and which command Coolify executes.">
                {#snippet actions()}
                    {#if sectionProps.isRunning && canUpdate}
                        <Button onclick={() => run('execute')} loading={busy === 'execute'}>
                            Execute now
                        </Button>
                    {/if}
                    {#if canUpdate}
                        <Button onclick={() => run('toggle')} isHighlighted={!task.enabled} loading={busy === 'toggle'}>
                            {task.enabled ? 'Disable' : 'Enable'}
                        </Button>
                    {/if}
                {/snippet}

                <div class="grid gap-4 md:grid-cols-2">
                    <Input disabled={!canUpdate} placeholder="Name" id="name" label="Name" required bind:value={form.name} error={errors.name} />
                    <Input disabled={!canUpdate} placeholder="0 0 * * * or daily" id="frequency" label="Schedule"
                        helper="Use every_minute, hourly, daily, weekly, monthly, yearly, or a cron expression. Runs in the server timezone ({sectionProps.serverTimezone}). Change it in the server settings."
                        required bind:value={form.frequency} error={errors.frequency} />
                    <Input disabled={!canUpdate} type="number" placeholder="300" id="timeout"
                        helper="Maximum execution time from 60 to 36,000 seconds." label="Timeout (seconds)" required
                        bind:value={form.timeout} error={errors.timeout} />
                    {#if sectionProps.type !== 'cluster-application'}
                        <Input disabled={!canUpdate} placeholder="php" helper="Leave empty when the resource only has one container." id="container"
                            label={sectionProps.type === 'service' ? 'Service' : 'Container'} bind:value={form.container} error={errors.container} />
                    {/if}
                </div>
                <div class="mt-4">
                    <Input disabled={!canUpdate} placeholder="php artisan schedule:run" id="command" label="Command" required
                        bind:value={form.command} error={errors.command} />
                </div>
                <div class="mt-2 md:w-1/2">
                    <Checkbox disabled={!canUpdate} id="useShell" label="Run in a shell" bind:checked={form.useShell}>
                        {#snippet helper()}
                            Run the command with <span class="font-mono">sh -c</span>, so you can use variables, pipes, and redirects. Turn it off for containers without a shell (distroless or scratch images): Coolify then splits the command into arguments and runs it directly.
                        {/snippet}
                    </Checkbox>
                </div>
            </SettingsSection>
        </form>

        <div class="contents" hidden={activeSection !== 'executions'}>
            <SettingsSection id="task-executions-section" title="Recent executions"
                helper="Execution history refreshes automatically while a task is running." flush>
                <TaskExecutions {sectionProps} {task} />
            </SettingsSection>
        </div>

        {#if canUpdate}
            <div class={['application-settings-form', activeSection !== 'danger' && 'hidden']}>
                <SettingsSection title="Delete scheduled task" description="Permanently remove this task and its execution history.">
                    <DangerZone title="This action cannot be undone.">
                        <p>The task stops running and cannot be restored.</p>
                        {#snippet action()}
                            <ModalConfirmation title="Delete scheduled task?" isErrorButton buttonTitle="Delete task"
                                actions={['The selected scheduled task will be permanently deleted.']}
                                confirmationText={task.name}
                                confirmationLabel="Enter the scheduled task name to confirm deletion"
                                shortConfirmationLabel="Task name" confirmWithPassword={false}
                                step2ButtonText="Permanently delete" onsubmit={remove} />
                        {/snippet}
                    </DangerZone>
                </SettingsSection>
            </div>
        {/if}
    </div>
</ModalInput>
