<script lang="ts">
    // One volume of cluster-application/partials/storage.blade.php.
    import AppLink from '@/components/ui/AppLink.svelte';
    import Input from '@/components/ui/Input.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import type { ClusterVolume } from './types';

    let { volume, backupsUrl, canUpdate, onremove, ondelete }: {
        volume: ClusterVolume;
        backupsUrl: string;
        canUpdate: boolean;
        onremove: () => void;
        ondelete: () => void;
    } = $props();

    const statusTypes: Record<string, StatusBadgeType> = { ready: 'success', missing: 'error' };
</script>

{#snippet backup()}
    <RowAction href={volume.backupUrl ?? backupsUrl}>Backup</RowAction>
{/snippet}

<div class="env-table-item">
    <div class="data-table-row volumes-table-grid-with-pr text-[13px] text-neutral-700 dark:text-fg-dim">
        <div class="volumes-cell-name min-w-0">
            <span class="volumes-mobile-label volumes-field-label">Storage Name</span>
            <Input ariaLabel="Storage Name" placeholder="" value={volume.name} readonly />
            {#if volume.sharedWith !== null}
                <span class="block truncate text-xs text-neutral-500 dark:text-fg-dim"
                    title="A volume of the stack. Every service that mounts it runs on its server and moves with it.">
                    Shared with: {volume.sharedWith.length === 0 ? 'no other service' : volume.sharedWith.join(', ')}
                </span>
            {/if}
        </div>

        <div class="volumes-cell-dest min-w-0">
            <span class="volumes-mobile-label volumes-field-label">Destination Path</span>
            <Input ariaLabel="Destination Path" placeholder="" value={volume.mountPath} readonly />
            {#if volume.readOnly}
                <span class="mt-1 block text-xs text-neutral-500 dark:text-fg-dim">Read-only</span>
            {/if}
        </div>

        <!-- The server of the volume. The state shows only when it is not ready. -->
        <div class="volumes-col-pr flex min-w-0 items-center gap-1.5 text-xs">
            <span class="volumes-mobile-label volumes-field-label">Placement</span>
            {#if volume.server !== null}
                <span class="min-w-0 truncate" title="Server">{volume.server}</span>
            {/if}
            {#if volume.detached}
                <StatusBadge status="Removed" type="warning" />
            {:else if volume.receiving}
                <StatusBadge status="Moving" type="warning" pulse />
            {:else if volume.status === 'not created'}
                <StatusBadge status="Not created" title="Coolify creates this volume on a server at the next deployment." />
            {:else if volume.status !== 'ready'}
                <StatusBadge status={volume.status[0].toUpperCase() + volume.status.slice(1)} type={statusTypes[volume.status] ?? 'neutral'} />
            {/if}
        </div>

        <div class="volumes-col-backup flex items-center justify-center gap-1.5">
            <span class="volumes-mobile-label volumes-field-label">Backup</span>
            {#if volume.backupUrl}
                <AppLink href={volume.backupUrl} class="table-badge table-badge-success underline-offset-2 hover:underline"
                    title="Volume backup is enabled" aria-label="Backups are saved to S3">S3</AppLink>
            {:else}
                <span class="data-table-cell-dash">-</span>
            {/if}
        </div>

        <div class="volumes-col-actions volumes-cell-actions flex flex-nowrap items-center justify-end gap-1.5">
            {#if canUpdate}
                <RowActions label="Storage actions" children={volume.detached ? undefined : backup}>
                    {#snippet danger()}
                        {#if volume.detached}
                            <RowAction onclick={ondelete}>Delete data</RowAction>
                        {:else}
                            <RowAction onclick={onremove}>Remove</RowAction>
                        {/if}
                    {/snippet}
                </RowActions>
            {:else}
                <span class="data-table-cell-dash">-</span>
            {/if}
        </div>
    </div>
</div>
