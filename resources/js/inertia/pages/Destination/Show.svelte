<script lang="ts">
    // livewire/destination/show.blade.php (Livewire\Destination\Show): "General" (the name) and "Danger Zone".
    // DestinationShowController answers the save and the delete.
    import SettingsLayout, { type SettingsLayoutData } from '@/components/destination/SettingsLayout.svelte';
    import { requestJson } from '@/lib/http';
    import { showToasts, type ServerToast } from '@/lib/toast';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import DangerZone from '@/components/ui/DangerZone.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { submitConfirmation } from '@/lib/confirmation';

    type Destination = { uuid: string; name: string; network: string; serverIp: string; isStandalone: boolean };

    let { layout, section, destination, canUpdate, canDelete, swarmDeprecation, urls }: {
        layout: SettingsLayoutData;
        section: 'general' | 'danger';
        destination: Destination;
        canUpdate: boolean;
        canDelete: boolean;
        swarmDeprecation: string | null;
        urls: { update: string; delete: string };
    } = $props();

    // The Livewire property `name` and its last server snapshot (wire:dirty).
    // svelte-ignore state_referenced_locally
    let name = $state(destination.name);
    // svelte-ignore state_referenced_locally
    let snapshot = $state(destination.name);
    // svelte-ignore state_referenced_locally
    let savedName = $state(destination.name);
    let saving = $state(false);
    // The message of the #[Validate] attribute, below the field until the next save.
    let nameError = $state<string | null>(null);

    async function save(): Promise<void> {
        const sent = name;
        snapshot = sent;
        saving = true;
        const body = await requestJson<{ name?: string; errors?: { name?: string }; toasts: ServerToast[] }>(urls.update, { method: 'POST', data: { name: sent } });
        saving = false;
        if (!body) {
            return;
        }
        nameError = body.errors?.name ?? null;
        if (typeof body.name === 'string') {
            savedName = body.name;
            window.dispatchEvent(new CustomEvent('name-changed', { detail: { uuid: destination.uuid, name: body.name } }));
        }
        showToasts(body.toasts);
    }
</script>

{#snippet deprecatedBadge()}
    <StatusBadge label="Deprecated" type="warning" />
{/snippet}

<SettingsLayout layout={{ ...layout, name: savedName }} title={snapshot} menuLabel="Destination settings">
    {#if !destination.isStandalone && swarmDeprecation}
        <Callout type="warning" title="Docker Swarm support is deprecated" class="mb-6">{swarmDeprecation}</Callout>
    {/if}

    {#if section === 'danger'}
        <div class="application-settings-form">
            <SettingsSection id="destination-danger-section" title="Danger zone" helper="Destructive actions for this destination cannot be undone.">
                <DangerZone title="Delete destination">
                    <p>
                        Permanently delete <strong class="font-semibold">{savedName}</strong>
                        from Coolify. The Docker network is also removed from the server.
                    </p>
                    <p>Delete or move every attached resource before deleting this destination.</p>
                    {#snippet action()}
                        {#if destination.network !== 'coolify'}
                            <ModalConfirmation title="Confirm Destination Deletion?" buttonTitle="Delete destination" isErrorButton
                                actions={['This permanently deletes the destination and its Docker network.']}
                                confirmationText={savedName}
                                confirmationLabel="Please confirm by entering the Destination Name below"
                                shortConfirmationLabel="Destination Name" confirmWithPassword={false}
                                step2ButtonText="Permanently Delete" authDisabled={!canDelete}
                                onsubmit={(payload) => submitConfirmation(urls.delete, payload, { method: 'DELETE' })} />
                        {:else}
                            <Button isError disabled tooltip="The default Coolify destination cannot be deleted.">Delete destination</Button>
                        {/if}
                    {/snippet}
                </DangerZone>
            </SettingsSection>
        </div>
    {:else}
        <form class="application-settings-form" onsubmit={(event) => { event.preventDefault(); save(); }}>
            <UnsavedBar dirty={name !== snapshot} {saving} onsave={save} />

            <SettingsSection title="General"
                description={destination.isStandalone ? 'Docker network used to connect deployed resources.' : 'Deprecated Docker Swarm network.'}
                actions={destination.isStandalone ? undefined : deprecatedBadge}>

                <div class="grid gap-4 lg:grid-cols-2">
                    <Input id="name" label="Name" bind:value={name} disabled={!canUpdate} dirty={name !== snapshot} error={nameError} />
                    <Input id="serverIp" label="Server IP" value={destination.serverIp} readonly />
                    {#if destination.isStandalone}
                        <div class="lg:col-span-2">
                            <Input id="network" label="Docker network" value={destination.network} readonly />
                        </div>
                    {/if}
                </div>
            </SettingsSection>
        </form>
    {/if}
</SettingsLayout>
