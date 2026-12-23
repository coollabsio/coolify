<?php

namespace App\Actions\Admin;

use App\Models\User;
use Illuminate\Support\Facades\Auth;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Switch user on the instance admin page (Livewire\Admin\Index and Web\Admin\AdminController). Only the root user
 * (id 0) may switch: the callers check it first. The session remembers the root user, so the target can switch back
 * (StopImpersonation).
 */
class ImpersonateUser
{
    use AsAction;

    public function handle(int $userId): void
    {
        session(['impersonator_id' => Auth::id(), 'impersonating' => true]);
        $user = User::find($userId);
        if (! $user) {
            abort(404);
        }
        $team_to_switch_to = $user->resolveStoredTeam() ?? $user->teams->first();
        auditLog('ui.user.impersonated', [
            'team_id' => currentTeam()?->id,
            'resource' => 'user',
            'user_name' => $user->name,
            'target_user_id' => $user->id,
            'target_team_id' => $team_to_switch_to?->id,
        ]);
        Auth::login($user);
        refreshSession($team_to_switch_to);
    }
}
