<script lang="ts">
    // Sections\ClusterDangerSection: livewire/project/shared/danger.blade.php of a cluster application or cluster
    // database, and livewire/project/cluster-stack/partials/danger.blade.php.
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import DangerZone from '@/components/ui/DangerZone.svelte';
    import ModalConfirmation, { type ConfirmationCheckbox } from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { submitConfirmation } from '@/lib/confirmation';
    import type { SectionResource } from '../section';

    let { resource, sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            label: string;
            name: string;
            canDelete: boolean;
            checkboxes: ConfirmationCheckbox[];
            unreachableServers: string[];
            urls: { delete: string; deleteFromCoolifyOnly: string | null };
        };
    } = $props();

    const label = $derived(sectionProps.label);
    const servers = $derived(sectionProps.unreachableServers);
</script>

{#snippet name()}<strong class="font-semibold text-black dark:text-fg">{sectionProps.name}</strong>{/snippet}

{#if resource.type === 'cluster-stack'}
    <SettingsSection title="Danger zone" helper="Destructive resource actions cannot be undone.">
        {#if sectionProps.canDelete}
            <DangerZone title="Delete stack">
                <p>
                    Permanently delete {@render name()}
                    and every service of it: their containers, domains, and environment variables.
                </p>
                {#snippet action()}
                    <ModalConfirmation title="Delete stack?" buttonTitle="Delete stack" isErrorButton checkboxes={sectionProps.checkboxes}
                        actions={['Permanently delete every service of this stack and remove its containers from every server.']}
                        confirmationText={sectionProps.name}
                        confirmationLabel="Enter the stack name to confirm permanent deletion"
                        shortConfirmationLabel="Stack name"
                        onsubmit={(payload) => submitConfirmation(sectionProps.urls.delete, payload, { only: ['sectionProps'] })} />
                {/snippet}
            </DangerZone>
        {:else}
            <Callout type="danger" title="Insufficient permissions">
                Contact a team administrator if this stack must be deleted.
            </Callout>
        {/if}
    </SettingsSection>
{:else}
    <div>
        {#if servers.length > 0}
            <Callout type="warning" title="Server is not reachable" class="mb-4">
                Coolify cannot remove the container on {servers.join(', ')}. Deleting this
                {label} fails until {servers.length > 1 ? 'these servers are' : 'the server is'}
                reachable again. Remove it from Coolify only to delete it anyway; its container may remain on the server.
            </Callout>
        {/if}
        <SettingsSection id="danger-zone-section" title="Danger zone" helper="Destructive resource actions cannot be undone.">
            <DangerZone title="Delete {label}">
                <p>
                    Permanently delete
                    {@render name()},
                    remove its container from every server it runs on, and delete its configuration.
                </p>
                <ul class="space-y-1 text-xs">
                    <li>• {label === 'database' ? 'Its' : 'Its domains stop routing and its'} environment variables and firewall rules are deleted.</li>
                    <li>• Non-persistent data in its containers will be permanently removed.</li>
                    <li>• This {label} cannot be restored from Coolify after deletion.</li>
                </ul>
                {#snippet action()}
                    {#if sectionProps.canDelete}
                        <ModalConfirmation title="Delete {label}?" buttonTitle="Delete {label}" isErrorButton checkboxes={sectionProps.checkboxes}
                            actions={[`Permanently delete this ${label} and remove its container from every server.`]}
                            confirmationText={sectionProps.name}
                            confirmationLabel="Enter the resource name to confirm permanent deletion"
                            shortConfirmationLabel="Resource name"
                            onsubmit={(payload) => submitConfirmation(sectionProps.urls.delete, payload, { only: ['sectionProps'] })} />
                        <ModalConfirmation title="Remove {label} from Coolify only?" buttonTitle="Remove from Coolify only" isErrorButton
                            actions={[`Permanently remove this ${label} from Coolify.`, 'Leave its containers on the servers.']}
                            warningMessage={`Coolify will no longer track or manage the Docker resources for this ${label}. Use this only when normal cleanup cannot complete.`}
                            confirmationText={sectionProps.name}
                            confirmationLabel="Enter the resource name to confirm metadata-only deletion"
                            shortConfirmationLabel="Resource name"
                            onsubmit={(payload) => submitConfirmation(sectionProps.urls.deleteFromCoolifyOnly ?? '', payload, { only: ['sectionProps'] })} />
                    {:else}
                        <Button isError disabled tooltip="You do not have permission to delete this resource.">
                            Delete {label}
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
{/if}
