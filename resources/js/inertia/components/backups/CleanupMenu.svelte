<script lang="ts">
    // The two cleanups of the executions of a database backup (backup-executions.blade.php, execution-history.blade.php).
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import type { ConfirmationPayload, ConfirmationResult } from '@/lib/confirmation';

    let { oncleanfailed, oncleandeleted }: {
        oncleanfailed: () => Promise<ConfirmationResult>;
        oncleandeleted: (payload: ConfirmationPayload) => Promise<ConfirmationResult>;
    } = $props();
</script>

<RowActions button>
    {#snippet danger()}
        <ModalConfirmation title="Cleanup Failed Backup Entries?" isErrorButton buttonFullWidth
            actions={['Permanently delete the execution records of failed backups, with their error messages.', 'Backup files are not changed.']}
            confirmationText="cleanup failed backups"
            confirmationLabel="Type cleanup failed backups to confirm."
            shortConfirmationLabel="Confirmation" confirmWithPassword={false} step2ButtonText="Delete entries"
            onsubmit={oncleanfailed}>
            {#snippet trigger()}
                <RowAction>Clean failed backups</RowAction>
            {/snippet}
        </ModalConfirmation>
        <ModalConfirmation title="Cleanup Deleted Backup Entries?" isErrorButton buttonFullWidth
            actions={['Permanently delete execution records already removed from local storage.', 'Actual backup files are not changed.']}
            confirmationText="cleanup deleted backups"
            confirmationLabel="Type cleanup deleted backups to confirm."
            shortConfirmationLabel="Confirmation" confirmWithPassword={false} step2ButtonText="Delete entries"
            onsubmit={oncleandeleted}>
            {#snippet trigger()}
                <RowAction>Clean deleted entries</RowAction>
            {/snippet}
        </ModalConfirmation>
    {/snippet}
</RowActions>
