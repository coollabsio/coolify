<script lang="ts" module>
    /** `key` is the hash of the saved file name. */
    export type InitScriptData = { key: string; filename: string; content: string };
</script>

<script lang="ts">
    // One script of livewire/project/cluster-application/database-configuration.blade.php.
    import { untrack } from 'svelte';
    import { sectionRequest } from '@/components/resource/section';
    import Button from '@/components/ui/Button.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import FormInput from './FormInput.svelte';
    import FormTextarea from './FormTextarea.svelte';
    import { SavedForm } from './savedForm.svelte';

    let { script, urls, canUpdate }: { script: InitScriptData; urls: { save: string; delete: string }; canUpdate: boolean } = $props();

    const form = new SavedForm(untrack(() => ({ filename: script.filename, content: script.content })));
    $effect(() => {
        const next = { filename: script.filename, content: script.content };
        untrack(() => form.follow(next));
    });

    async function save(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        await form.save(urls.save, { key: script.key });
        // The rule of the server names the script (ClusterDatabaseFiles::saveInitScript()).
        const message = form.errors[`initScripts.${script.key}.filename`];
        if (message) {
            form.errors = { filename: message };
        }
    }

    async function remove(): Promise<true> {
        await sectionRequest(urls.delete, { key: script.key }, { reload: ['sectionProps', 'layout'] });
        return true;
    }
</script>

<form onsubmit={save} class="application-settings-form flex flex-col gap-4 px-4 py-4">
    <FormInput {form} id="filename" label="Filename" required disabled={!canUpdate} />
    <FormTextarea {form} id="content" label="Content" rows={8} monospace required disabled={!canUpdate} />
    {#if canUpdate}
        <div class="flex justify-end gap-2">
            <ModalConfirmation class="w-auto! shrink-0" title="Delete initialization script?" buttonTitle="Delete" isErrorButton
                actions={[
                    'The script is deleted from Coolify, and the next deployment no longer mounts it.',
                    'Data that it created stays in the database.',
                ]}
                confirmWithPassword={false} confirmWithText={false} step2ButtonText="Delete script" onsubmit={remove} />
            <Button type="submit" isHighlighted>Save</Button>
        </div>
    {/if}
</form>
