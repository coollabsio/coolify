<script lang="ts">
    // livewire/navbar-delete-team.blade.php (Livewire\NavbarDeleteTeam): Delete Team in the Account section of the
    // sidebar of an unsubscribed cloud team, for owners of the current team (SubscriptionController::deleteTeam()).
    import Reicon from '@/components/ui/Reicon.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import { submitConfirmation, type ConfirmationPayload } from '@/lib/confirmation';

    let { isOwner, teamName }: { isOwner: boolean; teamName: string } = $props();

    function deleteTeam(payload: ConfirmationPayload) {
        return submitConfirmation('/subscription/delete-team', payload);
    }
</script>

<div class="w-full min-w-0">
    {#if isOwner}
        <ModalConfirmation title="Confirm Team Deletion?" buttonFullWidth isErrorButton onsubmit={deleteTeam}
            actions={['The current Team will be permanently deleted.']} confirmationText={teamName}
            confirmationLabel="Please confirm the execution of the actions by entering the Team Name below"
            shortConfirmationLabel="Team Name">
            {#snippet trigger()}
                <button type="button" title="Delete Team" aria-label="Delete Team"
                    class="menu-item justify-start text-left !text-error hover:!bg-error/10 dark:!text-error dark:hover:!bg-error/15">
                    <Reicon name="trash" class="menu-item-icon" />
                    <span class="menu-item-label sidebar-collapsed-label text-left">Delete Team</span>
                </button>
            {/snippet}
        </ModalConfirmation>
    {/if}
</div>
