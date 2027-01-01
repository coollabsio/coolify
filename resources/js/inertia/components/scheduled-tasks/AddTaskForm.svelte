<script lang="ts">
    // livewire/project/shared/scheduled-task/add.blade.php: the form of the "New scheduled task" dialog.
    import Button from '@/components/ui/Button.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import { sectionRequest } from '@/components/resource/section';
    import type { ScheduledTasksProps } from './types';

    let { sectionProps, onsaved }: { sectionProps: ScheduledTasksProps; onsaved: () => void } = $props();

    // Add::mount(): the first container is preselected.
    const firstContainer = (): string => sectionProps.containerNames[0] ?? '';

    let name = $state('');
    let command = $state('');
    let frequency = $state('');
    let container = $state<string | number | null>(firstContainer());
    let timeout = $state<string | number>(300);
    let useShell = $state(true);
    let errors = $state<Record<string, string>>({});
    let busy = $state(false);

    const usesListbox = $derived(
        (sectionProps.type === 'application' && sectionProps.containerNames.length > 1) || sectionProps.type === 'service',
    );
    const containerOptions = $derived(sectionProps.containerNames.map((value) => ({ value, label: value })));

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        busy = true;
        const result = await sectionRequest(sectionProps.urls.add, {
            name, command, frequency, container: container === '' ? null : container, timeout, useShell,
        });
        busy = false;
        errors = result.errors;
        if (result.ok && result.body && 'saved' in result.body) {
            // Add::clear()
            name = '';
            command = '';
            frequency = '';
            container = '';
            timeout = 300;
            useShell = true;
            onsaved();
        }
    }
</script>

<form class="flex w-full flex-col gap-4" onsubmit={submit}>
    <div class="grid gap-4 sm:grid-cols-2">
        <Input placeholder="Database cleanup" id="name" label="Name" bind:value={name} error={errors.name} />
        <Input placeholder="0 0 * * * or daily"
            helper="Use every_minute, hourly, daily, weekly, monthly, yearly, or a cron expression. Runs in the server timezone ({sectionProps.serverTimezone}). Change it in the server settings."
            id="frequency" label="Schedule" bind:value={frequency} error={errors.frequency} />
    </div>

    <Input placeholder="php artisan schedule:run" id="command" label="Command" bind:value={command} error={errors.command} />
    <Checkbox id="useShell" label="Run in a shell" bind:checked={useShell}>
        {#snippet helper()}
            Run the command with <span class="font-mono">sh -c</span>, so you can use variables, pipes, and redirects. Turn it off for containers without a shell (distroless or scratch images): Coolify then splits the command into arguments and runs it directly.
        {/snippet}
    </Checkbox>

    <div class="grid gap-4 sm:grid-cols-2">
        <Input type="number" placeholder="300" id="timeout" bind:value={timeout} error={errors.timeout}
            helper="Maximum execution time from 60 to 36,000 seconds." label="Timeout (seconds)" />
        {#if usesListbox}
            <Listbox id="container" label="Container" bind:value={container} options={containerOptions} error={errors.container} />
        {:else if sectionProps.type !== 'cluster-application'}
            <Input placeholder="php" id="container" bind:value={container} error={errors.container}
                helper="Leave empty when the resource only has one container." label="Container" />
        {/if}
    </div>

    <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.07]">
        <Button type="submit" loading={busy}>
            Add task
        </Button>
    </div>
</form>
