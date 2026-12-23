<script lang="ts">
    // livewire/server/proxy/new-dynamic-configuration.blade.php (Livewire\Server\Proxy\NewDynamicConfiguration):
    // the file name and the configuration in Monaco. Used by the Add and the Edit dialogs.
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import { postAction, succeeded } from './action';

    let { url, canUpdate, isTraefik, fileName: initialFileName = '', value: initialValue = '', newFile = true, onsaved }: {
        url: string;
        canUpdate: boolean;
        isTraefik: boolean;
        fileName?: string;
        value?: string;
        newFile?: boolean;
        /** After a save: close the dialog and reload the list (close-modal, loadDynamicConfigurations). */
        onsaved: () => void;
    } = $props();

    // svelte-ignore state_referenced_locally
    let fileName = $state(initialFileName);
    // svelte-ignore state_referenced_locally
    let value = $state(initialValue);
    let saving = $state(false);

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (saving) {
            return;
        }
        saving = true;
        const answer = await postAction<{ fileName?: string; value?: string }>(url, { fileName, value, newFile });
        saving = false;
        if (answer?.fileName !== undefined) {
            fileName = answer.fileName;
        }
        if (succeeded(answer)) {
            if (answer?.value !== undefined) {
                value = answer.value;
            }
            onsaved();
        }
    }
</script>

<form onsubmit={submit} class="flex flex-col w-full gap-4">
    <Input id="fileName" label="Filename" required disabled={!canUpdate} bind:value={fileName} />
    <Textarea id="value" label="Configuration" required rows={20} allowTab useMonacoEditor monacoEditorLanguage={isTraefik ? 'yaml' : ''}
        disabled={!canUpdate} bind:value />
    <Button type="submit" authDisabled={!canUpdate} disabled={!canUpdate} loading={saving}>Save</Button>
</form>
