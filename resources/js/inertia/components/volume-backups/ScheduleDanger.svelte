<script lang="ts">
    // livewire/project/shared/storages/volume-backups/danger.blade.php: "Delete schedule" with the archive
    // checkboxes, the identifier step, and the password step (VolumeBackupController::destroy()).
    import Button from '@/components/ui/Button.svelte';
    import DangerZone from '@/components/ui/DangerZone.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { submitConfirmation } from '@/lib/confirmation';
    import type { ScheduleProps } from './types';

    let { schedule }: { schedule: ScheduleProps } = $props();

    const checkboxes = [
        { id: 'delete_associated_backups_locally', label: 'Delete all local archives created by this schedule.' },
        { id: 'delete_associated_backups_s3', label: 'Delete all S3 archives created by this schedule.' },
    ];
</script>

<div class="application-settings-form">
    <SettingsSection title="Delete backup schedule"
        description="Permanently delete this schedule and optionally delete its local and S3 archives."
        class="danger-section">
        <DangerZone title="This action cannot be undone.">
            <p>You can select which backup archives to remove.</p>
            {#snippet action()}
                <ModalConfirmation title="Delete backup schedule?" isErrorButton {checkboxes}
                    actions={['Delete the selected backup schedule.']}
                    confirmationText={schedule.targetName}
                    confirmationLabel="Enter the {schedule.targetType} identifier to confirm."
                    shortConfirmationLabel="{schedule.targetType} identifier"
                    onsubmit={(payload) => submitConfirmation(schedule.urls.destroy, payload)}>
                    {#snippet trigger()}
                        <Button isError>Delete schedule</Button>
                    {/snippet}
                </ModalConfirmation>
            {/snippet}
        </DangerZone>
    </SettingsSection>
</div>
