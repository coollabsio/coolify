<script lang="ts">
    // livewire/project/shared/danger.blade.php (Sections\DangerSection): flush a Redis, KeyDB, or Dragonfly database,
    // and delete the resource, each through a confirmation dialog.
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import DangerZone from '@/components/ui/DangerZone.svelte';
    import ModalConfirmation, { type ConfirmationCheckbox } from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { submitConfirmation } from '@/lib/confirmation';
    import type { SectionResource } from '../section';

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            label: string;
            name: string;
            serverUnreachable: boolean;
            flushable: boolean;
            canManage: boolean;
            canDelete: boolean;
            checkboxes: ConfirmationCheckbox[];
            urls: { delete: string; flush: string };
        };
    } = $props();
</script>

<div>
    {#if sectionProps.serverUnreachable}
        <Callout type="warning" title="Server is not reachable" class="mb-4">
            Coolify cannot stop or remove Docker resources on this server. Deleting removes this {sectionProps.label}
            from Coolify only. Its containers, volumes, networks, and configuration files remain on the server and can
            start again when the server is back.
        </Callout>
    {/if}
    <SettingsSection id="danger-zone-section" title="Danger zone" helper="Destructive resource actions cannot be undone.">
        {#if sectionProps.flushable}
            <DangerZone title="Flush all data" class="mb-4">
                <p>
                    Permanently remove every key from
                    <strong class="font-semibold text-black dark:text-fg">{sectionProps.name}</strong>.
                    The database keeps running.
                </p>
                {#snippet action()}
                    <ModalConfirmation title="Flush all data?" buttonTitle="Flush all data" isErrorButton
                        actions={['Permanently remove every key from every logical database.']}
                        confirmationText={sectionProps.name}
                        confirmationLabel="Enter the database name to confirm flushing all data"
                        shortConfirmationLabel="Database name" disabled={!sectionProps.canManage}
                        disabledTooltip="You do not have permission to flush this database."
                        onsubmit={(payload) => submitConfirmation(sectionProps.urls.flush, payload, { only: ['sectionProps'] })} />
                {/snippet}
            </DangerZone>
        {/if}
        <DangerZone title="Delete {sectionProps.label}">
            <p>
                Permanently delete
                <strong class="font-semibold text-black dark:text-fg">{sectionProps.name}</strong>,
                stop its containers, and remove the selected Docker resources and configuration.
            </p>
            <ul class="space-y-1 text-xs">
                <li>• Active deployments will be stopped.</li>
                <li>• Selected volumes and stored data may be permanently removed.</li>
                <li>• This {sectionProps.label} cannot be restored from Coolify after deletion.</li>
            </ul>
            {#snippet action()}
                {#if sectionProps.canDelete}
                    <ModalConfirmation title="Delete {sectionProps.label}?" buttonTitle="Delete {sectionProps.label}"
                        isErrorButton checkboxes={sectionProps.checkboxes}
                        actions={['Permanently delete this resource and its selected Docker resources.']}
                        confirmationText={sectionProps.name}
                        confirmationLabel="Enter the resource name to confirm permanent deletion"
                        shortConfirmationLabel="Resource name"
                        onsubmit={(payload) => submitConfirmation(sectionProps.urls.delete, payload, { only: ['sectionProps'] })} />
                {:else}
                    <Button isError disabled tooltip="You do not have permission to delete this resource.">
                        Delete {sectionProps.label}
                    </Button>
                {/if}
            {/snippet}
        </DangerZone>

        {#if !sectionProps.canDelete}
            <div class="mt-4">
                <Callout type="danger" title="Insufficient permissions">
                    Contact a team administrator if this resource must be deleted.
                </Callout>
            </div>
        {/if}
    </SettingsSection>
</div>
