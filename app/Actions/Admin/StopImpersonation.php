<?php

namespace App\Actions\Admin;

use App\Models\User;
use Illuminate\Support\Facades\Auth;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Return to root user on the instance admin page (Livewire\Admin\Index and Web\Admin\AdminController): logs the root
 * user in again after ImpersonateUser.
 */
class StopImpersonation
{
    use AsAction;

    /**
     * @return bool true when the session switched back to the root user
     */
    public function handle(): bool
    {
        if (session('impersonator_id') !== 0) {
            return false;
        }
        session()->forget(['impersonator_id', 'impersonating']);
        $user = User::find(0);
        $team_to_switch_to = $user->resolveStoredTeam() ?? $user->teams->first();
        Auth::login($user);
        refreshSession($team_to_switch_to);

        return true;
    }
}
