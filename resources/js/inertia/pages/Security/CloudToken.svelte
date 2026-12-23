<script lang="ts">
    // livewire/security/cloud-provider-token/show.blade.php (Livewire\Security\CloudProviderToken\Show) as a page.
    import { useForm } from '@inertiajs/svelte';
    import { postAction } from '@/components/security/api';
    import type { CloudTokenData } from '@/components/security/CloudTokenEditor.svelte';
    import SecurityLayout, { type SecurityLayoutData } from '@/components/security/SecurityLayout.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import type { ConfirmationPayload } from '@/lib/confirmation';

    let { securityLayout, token }: { securityLayout: SecurityLayoutData; token: CloudTokenData } = $props();

    // svelte-ignore state_referenced_locally
    const form = useForm({ name: token.name, description: token.description ?? '' });
    // svelte-ignore state_referenced_locally
    let synced = $state({ name: token.name, description: token.description ?? '' });
    const dirty = $derived(form.name !== synced.name || form.description !== synced.description);
    let validating = $state(false);

    function save(): Promise<void> {
        return new Promise((resolve) => {
            form.post(token.urls.update, {
                preserveScroll: true,
                preserveState: true,
                only: ['token', 'errors', 'title'],
                onFinish: () => {
                    synced = { name: form.name, description: form.description };
                    resolve();
                },
            });
        });
    }

    function submit(event: SubmitEvent): void {
        event.preventDefault();
        void save();
    }

    async function validate(): Promise<void> {
        validating = true;
        try {
            await postAction(token.urls.validate);
        } catch {
            // The error toast is shown.
        } finally {
            validating = false;
        }
    }

    async function remove(payload: ConfirmationPayload): Promise<true> {
        await postAction(token.urls.delete, {}, payload);

        return true;
    }
</script>

<SecurityLayout {securityLayout}>
    {#snippet actions()}
        <Button type="button" loading={validating} onclick={validate}>
            <Reicon name="check-circle" class="size-3.5" />
            Validate
        </Button>
        {#if token.canDelete}
            <ModalConfirmation title="Confirm Token Deletion?" isErrorButton buttonTitle="Delete"
                actions={['This cloud provider token will be permanently deleted.', 'Servers using this token will need to be reconfigured.']}
                confirmationText={token.name}
                confirmationLabel="Enter the token name to confirm deletion"
                shortConfirmationLabel="Token name" confirmWithPassword={false}
                step2ButtonText="Delete token" onsubmit={remove} />
        {/if}
    {/snippet}

    <form onsubmit={submit} class="application-settings-form">
        <UnsavedBar {dirty} saving={form.processing} onsave={save} />
        <SettingsSection title="General" description="Identity and provider details for this cloud API credential.">
            <div class="grid gap-4 lg:grid-cols-2">
                <Input id="name" label="Name" required disabled={!token.canUpdate}
                    bind:value={form.name} dirty={form.name !== synced.name} error={form.errors.name} />
                <Input id="description" label="Description" disabled={!token.canUpdate}
                    bind:value={form.description} dirty={form.description !== synced.description} error={form.errors.description} />
                <Input readonly label="Provider" value={token.providerName} />
                <Input readonly label="Created" value={token.createdAt} />
            </div>
        </SettingsSection>
    </form>
</SecurityLayout>
