<?php

namespace App\Actions\User;

use App\Models\Team;
use App\Models\TeamInvitation;
use App\Models\User;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;

/**
 * Nobody proved that the person who set up this account owns its email address (an invitation
 * link or a password registration created it). When the owner of the address takes the account
 * over, remove every way in that the earlier holder could have set up: passkeys, two-factor
 * authentication, sessions, API tokens, and the pending invitations and other members of the
 * personal team. When another member took the owner role of that personal team, the account leaves
 * the team instead, and the next sign-in creates a new one. The caller sets the new password or removes it.
 */
class HandOverAccountToEmailOwner
{
    public static function run(User $user, string $reason): void
    {
        DB::transaction(function () use ($user, $reason): void {
            $user->passkeys()->delete();
            $user->forceFill([
                'remember_token' => Str::random(60),
                'two_factor_secret' => null,
                'two_factor_recovery_codes' => null,
                'two_factor_confirmed_at' => null,
            ])->save();
            RevokeUserTeamTokens::forUser($user, $reason);

            // The root team is a personal team too, but it belongs to the instance. The first member of a
            // personal team is the account that it was created for; the teams of other users stay as they are.
            $personalTeams = $user->teams()
                ->where('personal_team', true)
                ->where('teams.id', '!=', 0)
                ->get()
                ->filter(fn (Team $team): bool => $team->members()->orderBy('team_user.id')->first()?->is($user) ?? false);
            foreach ($personalTeams as $team) {
                if ($team->pivot->role !== 'owner') {
                    // Taking the owner role back would raise the role of the account, so it leaves the team.
                    self::removeFromTeam($user, $team->id, $reason);

                    continue;
                }

                TeamInvitation::where('team_id', $team->id)->delete();
                foreach ($team->members()->whereKeyNot($user->id)->get() as $member) {
                    self::removeFromTeam($member, $team->id, $reason);
                }
            }
        });
        $user->deleteAllSessions();
    }

    private static function removeFromTeam(User $member, int $teamId, string $reason): void
    {
        $member->teams()->detach($teamId);
        RevokeUserTeamTokens::forUserTeam($member, $teamId, $reason);
        $member->clearStoredTeamIfMatches($teamId);
        Cache::forget("team:{$member->id}");
        Cache::forget("user:{$member->id}:team:{$teamId}");
    }
}
