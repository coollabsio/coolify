<script lang="ts">
    // Sections\ClusterStackStoragesSection: livewire/project/cluster-stack/partials/storages.blade.php.
    import AppLink from '@/components/ui/AppLink.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import { submitConfirmation } from '@/lib/confirmation';
    import type { SectionResource } from '../section';

    type Volume = {
        uuid: string;
        name: string;
        server: string | null;
        status: string;
        receiving: boolean;
        mounts: { service: string | null; path: string; readOnly: boolean }[];
    };

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            canUpdate: boolean;
            hasGitSource: boolean;
            services: { uuid: string; title: string; storageHref: string; mounts: { name: string; path: string; readOnly: boolean; shared: boolean }[] }[];
            volumes: Volume[];
            urls: { deleteVolume: string };
        };
    } = $props();

    let deleteVolume = $state<Volume | null>(null);
    let deleteOpen = $state(false);

    const statusTypes: Record<string, StatusBadgeType> = { ready: 'success', missing: 'error', 'not created': 'neutral', unknown: 'neutral' };
</script>

<div class="flex flex-col gap-6">
    <Callout type="info" title="Volumes come from the Compose file">
        {#if sectionProps.hasGitSource}
            This stack reads its Compose file from the repository. To add or remove a volume, change the file in the repository.
        {:else}
            To add or remove a volume, edit the Compose file, or click <span class="font-medium">Manage storage</span> of a service. Both change the Compose file.
        {/if}
    </Callout>
    {#each sectionProps.services as service (service.uuid)}
        <SettingsSection id="storage-service-{service.uuid}" title={service.title} flush helper="The volume mounts of this service, from the Compose file.">
            {#snippet actions()}
                <AppLink class="button" href={service.storageHref}>Manage storage</AppLink>
            {/snippet}
            {#if service.mounts.length > 0}
                <div class="data-table w-full">
                    <div class="data-table-header volumes-table-grid-readonly">
                        <span>Storage Name</span>
                        <span>Destination Path</span>
                        <span>Status</span>
                    </div>
                    {#each service.mounts as mount (`${mount.name}|${mount.path}`)}
                        <div class="env-table-item">
                            <div class="data-table-row volumes-table-grid-readonly text-[13px] text-neutral-700 dark:text-fg-dim">
                                <div class="volumes-cell-name min-w-0">
                                    <span class="volumes-mobile-label volumes-field-label">Storage Name</span>
                                    <Input ariaLabel="Storage Name" value={mount.name} readonly />
                                </div>
                                <div class="volumes-cell-dest min-w-0">
                                    <span class="volumes-mobile-label volumes-field-label">Destination Path</span>
                                    <Input ariaLabel="Destination Path" value={mount.path} readonly />
                                </div>
                                <div class="flex min-w-0 flex-wrap items-center gap-1.5">
                                    {#if mount.shared}
                                        <span class="table-badge" data-tooltip="Other services of the stack mount this volume too." data-tooltip-wrap>Shared</span>
                                    {/if}
                                    {#if mount.readOnly}
                                        <span class="table-badge">Read-only</span>
                                    {/if}
                                    {#if !mount.shared && !mount.readOnly}
                                        <span class="data-table-cell-dash">-</span>
                                    {/if}
                                </div>
                            </div>
                        </div>
                    {/each}
                </div>
            {:else}
                <Empty size="sm" title="No storage found" description="This service has no volume mounts." iconName="storages" />
            {/if}
        </SettingsSection>
    {/each}

    {#if sectionProps.volumes.length > 0}
        <SettingsSection id="cluster-stack-volumes" title="Shared volumes" flush
            helper="Volumes that several services of this stack mount. A shared volume lives on one server: every service that mounts it runs there, and moving one of them moves all of them with the data.">
            <div class="data-table w-full">
                <div class="data-table-header file-mounts-table-grid">
                    <span>Storage Name</span>
                    <span>Server</span>
                    <span>Status</span>
                    <span class="text-right">Actions</span>
                </div>
                {#each sectionProps.volumes as volume (volume.uuid)}
                    <div class="env-table-item">
                        <div class="data-table-row file-mounts-table-grid text-[13px] text-neutral-700 dark:text-fg-dim">
                            <div class="min-w-0">
                                <span class="volumes-mobile-label volumes-field-label">Storage Name</span>
                                <span class="block min-w-0 truncate text-[13px] font-medium text-neutral-950 dark:text-fg" title={volume.name}>{volume.name}</span>
                                {#each volume.mounts as mount, index (index)}
                                    <span class="block truncate text-xs text-neutral-500 dark:text-fg-dim">
                                        {mount.service}: <span class="font-mono">{mount.path}</span>{mount.readOnly ? ' (read-only)' : ''}
                                    </span>
                                {:else}
                                    <span class="block text-xs text-neutral-500 dark:text-fg-dim">No service mounts this volume.</span>
                                {/each}
                            </div>
                            <div class="min-w-0">
                                <span class="volumes-mobile-label volumes-field-label">Server</span>
                                <span class="block min-w-0 truncate">{volume.server ?? '-'}</span>
                            </div>
                            <div class="flex min-w-0 flex-wrap items-center gap-1.5">
                                {#if volume.receiving}
                                    <StatusBadge status="Moving" type="warning" pulse />
                                {:else}
                                    <StatusBadge status={volume.status.charAt(0).toUpperCase() + volume.status.slice(1)} type={statusTypes[volume.status] ?? 'neutral'} />
                                {/if}
                            </div>
                            <div class="flex items-center justify-end">
                                {#if volume.mounts.length === 0 && sectionProps.canUpdate}
                                    <RowActions label="Volume actions">
                                        {#snippet danger()}
                                            <RowAction onclick={() => { deleteVolume = volume; deleteOpen = true; }}>Delete data</RowAction>
                                        {/snippet}
                                    </RowActions>
                                {:else}
                                    <span class="data-table-cell-dash">-</span>
                                {/if}
                            </div>
                        </div>
                    </div>
                {/each}
            </div>
        </SettingsSection>
    {/if}
</div>

<!-- Outside of the menu, which leaves the page when it closes. -->
<div class="hidden">
    <ModalConfirmation title="Delete volume data?" trigger={empty} bind:open={deleteOpen}
        actions={[
            `The data of this volume is permanently deleted on ${deleteVolume?.server ?? 'its server'}.`,
            'Retained copies on other servers are deleted too.',
        ]}
        confirmWithPassword={false} confirmationText={deleteVolume?.name ?? ''}
        confirmationLabel="Enter the volume name to confirm" shortConfirmationLabel="Volume name" step2ButtonText="Delete data"
        onsubmit={(payload) => submitConfirmation(sectionProps.urls.deleteVolume, payload, { only: ['sectionProps'], data: { volume: deleteVolume?.uuid } })} />
</div>

{#snippet empty()}{/snippet}
