<?php

namespace App\Actions\Team;

use App\Actions\User\RevokeUserTeamTokens;
use App\Enums\Role;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\DB;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Make owner / Make admin / Make member of a row on Team > Members. The Livewire row (Livewire\Team\Member) and its
 * Svelte version (Web\Team\TeamMemberController) authorize `manageMembers` on the team first.
 *
 * An admin or owner changes members up to the own role, only an owner makes owners, and the root user stays an owner
 * of the root team.
 */
class ChangeTeamMemberRole
{
    use AsAction;

    /**
     * @throws \Exception with the message that the page shows as an error toast
     */
    public function handle(Team $team, User $actor, User $member, Role $role): void
    {
        $actorRole = (string) $actor->roleInTeam($team->id);
        $minimum = $role === Role::OWNER ? Role::OWNER : Role::ADMIN;
        if (Role::from($actorRole)->lt($minimum)
            || Role::from((string) self::memberRole($team, $member))->gt($actorRole)) {
            throw new \Exception('You are not authorized to perform this action.');
        }
        if ($role !== Role::OWNER && self::isRootUserInRootTeam($team, $member)) {
            throw new \Exception('The root user must stay an owner of the root team.');
        }

        $previousRole = Role::from((string) self::memberRole($team, $member));
        DB::transaction(function () use ($team, $member, $role, $previousRole): void {
            // A member gets the default team-wide access again.
            $member->teams()->updateExistingPivot($team->id, $role === Role::MEMBER
                ? ['role' => $role->value, 'access' => null]
                : ['role' => $role->value]);
            // A promotion keeps the tokens: the API checks the abilities against the role on each request.
            if ($role->lt($previousRole)) {
                RevokeUserTeamTokens::forUserTeam($member, $team->id, 'role_lowered');
            }
        });
        auditLog('ui.team_member.role_updated', [
            'team_id' => $team->id,
            'member_id' => $member->id,
            'member_name' => $member->name,
            'role' => $role->value,
        ]);
    }

    public static function memberRole(Team $team, User $member): ?string
    {
        return $member->teams()->where('teams.id', $team->id)->first()?->pivot?->role;
    }

    /**
     * The root user must stay an owner of the root team, so it is not removed or demoted there.
     */
    public static function isRootUserInRootTeam(Team $team, User $member): bool
    {
        return $member->id === 0 && $team->id === 0;
    }
}
