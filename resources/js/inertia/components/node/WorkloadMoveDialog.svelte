<script lang="ts">
    // The "Move to another server" dialog of livewire/node/partials/workloads.blade.php.
    import Button from '@/components/ui/Button.svelte';
    import Listbox, { type ListboxOption, type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import { openPage } from '@/lib/shell.svelte';
    import { nodeAction } from './action';

    let { open = $bindable(false), workload, targets, url }: {
        open?: boolean;
        workload: { uuid: string; name: string; kind: string };
        targets: ListboxOption[];
        url: string;
    } = $props();

    let target = $state<ListboxValue>('');
    let error = $state<string>();
    let moving = $state(false);

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (moving) {
            return;
        }
        moving = true;
        const { succeeded, errors, redirect } = await nodeAction(url, { workload: workload.uuid, target });
        moving = false;
        error = errors[`moveTargets.${workload.uuid}`];
        if (succeeded) {
            open = false;
        }
        if (redirect) {
            openPage(redirect);
        }
    }
</script>

<ModalInput title="Move to another server" subtitle={workload.name} bind:open>
    {#snippet content()}<button type="button">Move</button>{/snippet}
    <form onsubmit={submit} class="flex flex-col gap-4">
        <Listbox id="move-target-{workload.uuid}" label="Target server" placeholder="Select a server" options={targets} portal required bind:value={target} {error} />
        <p class="text-[12px] text-neutral-500 dark:text-fg-dim">The {workload.kind} keeps running here until it is ready on the target server.</p>
        <div class="flex justify-end">
            <Button type="submit" isHighlighted loading={moving}>Move {workload.kind}</Button>
        </div>
    </form>
</ModalInput>
