<?php

namespace App\Actions\Team;

use App\Models\Team;
use App\Models\User;

/**
 * Makes one of the user's teams the current team of the session. The team switcher of the
 * Livewire shell (App\Livewire\SwitchTeam) and of the Svelte shell (ShellController) both use it.
 */
class SwitchCurrentTeam
{
    /**
     * @return bool False when the user is not a member of the team.
     */
    public function handle(User $user, int $teamId): bool
    {
        // Also a team that requires 2FA: the next request sends the user to the setup page.
        $team = $user->teams()->find($teamId);
        if (! $team instanceof Team) {
            return false;
        }
        $user->unsetRelation('teams');
        refreshSession($team);

        return true;
    }
}
