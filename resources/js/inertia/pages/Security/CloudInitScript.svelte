<script lang="ts">
    // livewire/security/cloud-init-script/show.blade.php (Livewire\Security\CloudInitScript\Show) as a page.
    import { useForm } from '@inertiajs/svelte';
    import type { CloudInitScriptData } from '@/components/security/CloudInitScriptEditor.svelte';
    import SecurityLayout, { type SecurityLayoutData } from '@/components/security/SecurityLayout.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { submitConfirmation } from '@/lib/confirmation';

    let { securityLayout, script }: { securityLayout: SecurityLayoutData; script: CloudInitScriptData } = $props();

    // svelte-ignore state_referenced_locally
    const form = useForm({ name: script.name, script: script.script });
    // The values that Livewire last received (wire:dirty and the unsaved bar).
    // svelte-ignore state_referenced_locally
    let synced = $state({ name: script.name, script: script.script });
    const dirty = $derived(form.name !== synced.name || form.script !== synced.script);

    function save(): Promise<void> {
        return new Promise((resolve) => {
            form.post(script.urls.update, {
                preserveScroll: true,
                preserveState: true,
                only: ['script', 'errors', 'title'],
                onFinish: () => {
                    synced = { name: form.name, script: form.script };
                    resolve();
                },
            });
        });
    }

    function submit(event: SubmitEvent): void {
        event.preventDefault();
        void save();
    }
</script>

<SecurityLayout {securityLayout}>
    {#snippet actions()}
        {#if script.canDelete}
            <ModalConfirmation title="Confirm Script Deletion?" isErrorButton buttonTitle="Delete"
                actions={['This cloud-init script will be permanently deleted.', 'This action cannot be undone.']}
                confirmationText={script.name}
                confirmationLabel="Enter the script name to confirm deletion"
                shortConfirmationLabel="Script name" confirmWithPassword={false}
                step2ButtonText="Delete script"
                onsubmit={(payload) => submitConfirmation(script.urls.delete, payload)} />
        {/if}
    {/snippet}

    <form onsubmit={submit} class="application-settings-form">
        <UnsavedBar {dirty} saving={form.processing} onsave={save} />
        <SettingsSection title="General"
            description="Edit the reusable initialization script used during cloud server creation.">
            <div class="flex flex-col gap-4">
                <Input id="name" label="Script name" required disabled={!script.canUpdate}
                    bind:value={form.name} dirty={form.name !== synced.name} error={form.errors.name} />
                <Textarea id="script" label="Script content" rows={18} monospace required disabled={!script.canUpdate}
                    helper="Cloud-config YAML or another script accepted by your provider."
                    bind:value={form.script} dirty={form.script !== synced.script} error={form.errors.script} />
            </div>
        </SettingsSection>
    </form>
</SecurityLayout>
