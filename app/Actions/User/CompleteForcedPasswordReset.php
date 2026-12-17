<?php

namespace App\Actions\User;

use App\Models\User;
use Illuminate\Support\Facades\Hash;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The "Set a new password" page of a user who must change the password (force_password_reset): saves the new
 * password, clears the flag, and writes the audit log. The caller validates the password first.
 * Livewire\ForcePasswordReset and its Svelte version (Web\Account\ForcePasswordResetController) use this action.
 */
class CompleteForcedPasswordReset
{
    use AsAction;

    public function handle(User $user, string $password): void
    {
        // Changing the password invalidates the session, which clears the current team.
        $teamId = $user->currentTeam()?->id;
        $user->fill([
            'password' => Hash::make($password),
            'force_password_reset' => false,
        ])->save();
        auditLog('ui.user.password_changed', [
            'team_id' => $teamId,
            'resource' => 'user',
            'user_name' => $user->name,
            'reason' => 'forced_reset',
        ]);
    }
}
