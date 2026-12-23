<?php

namespace App\Actions\Team;

use App\Actions\User\RevokeUserTeamTokens;
use App\Enums\Role;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Remove member of a row on Team > Members (Livewire\Team\Member and Web\Team\TeamMemberController, which authorize
 * `manageMembers` on the team first). An admin removes members up to the own role, and the root user stays in the
 * root team.
 */
class RemoveTeamMember
{
    use AsAction;

    /**
     * @throws \Exception with the message that the page shows as an error toast
     */
    public function handle(Team $team, User $actor, User $member): void
    {
        $actorRole = (string) $actor->roleInTeam($team->id);
        if (Role::from($actorRole)->lt(Role::ADMIN)
            || Role::from((string) ChangeTeamMemberRole::memberRole($team, $member))->gt($actorRole)) {
            throw new \Exception('You are not authorized to perform this action.');
        }
        if (ChangeTeamMemberRole::isRootUserInRootTeam($team, $member)) {
            throw new \Exception('The root user cannot be removed from the root team.');
        }
        $teamId = $team->id;
        DB::transaction(function () use ($member, $teamId): void {
            $member->teams()->detach($teamId);
            RevokeUserTeamTokens::forUserTeam($member, $teamId, 'removed_from_team');
            $member->clearStoredTeamIfMatches($teamId);
        });
        auditLog('ui.team_member.removed', [
            'team_id' => $teamId,
            'member_id' => $member->id,
            'member_name' => $member->name,
        ]);
        // Clear cache for the removed user - both old and new key formats
        Cache::forget("team:{$member->id}");
        Cache::forget("user:{$member->id}:team:{$teamId}");
    }
}
