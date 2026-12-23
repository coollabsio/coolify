<script lang="ts" module>
    export type CloudInitScriptData = {
        uuid: string;
        name: string;
        script: string;
        canUpdate: boolean;
        canDelete: boolean;
        urls: { show: string; update: string; delete: string };
    };
</script>

<script lang="ts">
    // livewire/security/cloud-init-script/show.blade.php in modal mode (the edit dialog of a row of the list). Save
    // posts to the controller, which answers with the list; a saved script keeps the dialog open, like Livewire.
    import { useForm } from '@inertiajs/svelte';
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import { submitConfirmation } from '@/lib/confirmation';

    let { script, ondeleted }: { script: CloudInitScriptData; ondeleted?: () => void } = $props();

    // svelte-ignore state_referenced_locally
    const form = useForm({ name: script.name, script: script.script });
    // The values that Livewire last received, for wire:dirty.
    // svelte-ignore state_referenced_locally
    let synced = $state({ name: script.name, script: script.script });

    function submit(event: SubmitEvent): void {
        event.preventDefault();
        form.transform((data) => ({ ...data, from: 'list' })).post(script.urls.update, {
            preserveScroll: true,
            preserveState: true,
            only: ['scripts', 'errors'],
            onFinish: () => {
                synced = { name: form.name, script: form.script };
            },
        });
    }

    async function remove(payload: { password: string; selectedActions: string[] }) {
        const result = await submitConfirmation(script.urls.delete, payload, { data: { from: 'list' }, only: ['scripts'] });
        ondeleted?.();

        return result;
    }
</script>

<form onsubmit={submit} class="flex flex-col gap-4">
    <Input id="name" label="Script name" required disabled={!script.canUpdate}
        bind:value={form.name} dirty={form.name !== synced.name} error={form.errors.name} />
    <Textarea id="script" label="Script content" rows={16} monospace required disabled={!script.canUpdate}
        helper="Cloud-config YAML or another script accepted by your provider."
        bind:value={form.script} dirty={form.script !== synced.script} error={form.errors.script} />
    <div class="flex items-center justify-between gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
        {#if script.canDelete}
            <ModalConfirmation title="Confirm Script Deletion?" isErrorButton buttonTitle="Delete"
                actions={['This cloud-init script will be permanently deleted.']}
                confirmationText={script.name} confirmWithPassword={false}
                step2ButtonText="Delete script" onsubmit={remove} />
        {/if}
        <Button type="submit" isHighlighted loading={form.processing}>Save changes</Button>
    </div>
</form>
