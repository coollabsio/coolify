<?php

namespace App\Actions\Team;

use App\Models\Team;
use App\Models\TeamInvitation;
use App\Models\User;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Support\Facades\DB;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Revoke invitation on Team > Members (Livewire\Team\Invitations and Web\Team\TeamMemberController, which authorize
 * `manageInvitations` on the team first). Also deletes the account that the invitation made, while it is unused.
 */
class RevokeTeamInvitation
{
    use AsAction;

    /**
     * @throws ModelNotFoundException for an invitation of another team
     */
    public function handle(Team $team, int $invitationId): void
    {
        $invitation = TeamInvitation::where('team_id', $team->id)->findOrFail($invitationId);
        $invitationEmail = $invitation->email;
        $invitationUuid = $invitation->uuid;
        DB::transaction(function () use ($invitation): void {
            $invitation->delete();
            $user = User::whereEmail($invitation->email)->first();
            if (filled($user)) {
                $user->deleteIfNotVerifiedAndForcePasswordReset();
            }
        });
        auditLog('ui.team_invitation.revoked', [
            'team_id' => $team->id,
            'invitation_uuid' => $invitationUuid,
            'invitation_email' => $invitationEmail,
        ]);
    }
}
