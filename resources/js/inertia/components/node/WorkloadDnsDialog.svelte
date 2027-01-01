<script lang="ts">
    // The "Edit internal DNS name" dialog of livewire/node/partials/workloads.blade.php.
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import { nodeAction } from './action';

    let { open = $bindable(false), workload, dnsName, url }: {
        open?: boolean;
        workload: { uuid: string; name: string };
        dnsName: string;
        url: string;
    } = $props();

    // A reload of the rows fills the field again, like loadNodeData() of the Livewire component.
    let name = $derived(dnsName);
    let error = $state<string>();
    let saving = $state(false);

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (saving) {
            return;
        }
        saving = true;
        const { succeeded, errors } = await nodeAction(url, { workload: workload.uuid, name }, ['workloads']);
        saving = false;
        error = errors[`dnsNames.${workload.uuid}`];
        if (succeeded) {
            open = false;
        }
    }
</script>

<ModalInput title="Edit internal DNS name" subtitle={workload.name} bind:open>
    {#snippet content()}<button type="button">Edit internal DNS name</button>{/snippet}
    <form onsubmit={submit} class="flex flex-col gap-4">
        <div>
            <Input id="dnsNames.{workload.uuid}" label="Internal DNS name" maxlength={63} required bind:value={name} dirty={name !== dnsName} {error} />
            <p class="mt-1 font-mono text-[11px] text-neutral-500 dark:text-fg-faint">.default.coolify.internal</p>
        </div>
        <div class="flex justify-end">
            <Button type="submit" isHighlighted loading={saving}>Save</Button>
        </div>
    </form>
</ModalInput>
