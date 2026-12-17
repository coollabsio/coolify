<script lang="ts" module>
    export type InitScriptData = { index: number; filename: string; content: string };
</script>

<script lang="ts">
    // livewire/project/database/init-script.blade.php (Livewire Project\Database\InitScript): one initialization
    // script of a PostgreSQL database, with its own unsaved bar.
    import Input from '@/components/ui/Input.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { sectionRequest } from '@/components/resource/section';

    let { script, urls }: { script: InitScriptData; urls: { save: string; delete: string } } = $props();

    // The Livewire properties and their last server snapshot (wire:dirty).
    // svelte-ignore state_referenced_locally
    let filename = $state(script.filename);
    // svelte-ignore state_referenced_locally
    let content = $state(script.content);
    // svelte-ignore state_referenced_locally
    let snapshot = $state({ filename: script.filename, content: script.content });
    let saving = $state(false);
    const dirty = $derived(filename !== snapshot.filename || content !== snapshot.content);

    async function save(): Promise<void> {
        snapshot = { filename, content };
        saving = true;
        await sectionRequest(urls.save, { originalFilename: script.filename, filename, content });
        saving = false;
    }

    async function remove(): Promise<true> {
        await sectionRequest(urls.delete, { filename: script.filename });
        return true;
    }
</script>

<form onsubmit={(event) => { event.preventDefault(); save(); }} class="application-settings-form flex flex-col gap-4 px-4 py-4">
    <UnsavedBar {dirty} {saving} onsave={save} />
    <div class="flex items-end gap-2">
        <Input id="filename" label="Filename" bind:value={filename} dirty={filename !== snapshot.filename} />
        <ModalConfirmation title="Delete initialization script?" buttonTitle="Delete" isErrorButton
            actions={[
                'Permanently delete this initialization script from the database and server.',
                'Redeployments that depend on this script may fail.',
            ]}
            confirmationText={filename ?? ''}
            confirmationLabel="Enter the initialization script name to confirm."
            shortConfirmationLabel="Script name" confirmWithPassword={false}
            step2ButtonText="Permanently delete" onsubmit={remove} />
    </div>
    <Textarea id="content" label="Content" rows={12} bind:value={content} dirty={content !== snapshot.content} />
</form>
