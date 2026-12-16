<?php

namespace App\Actions\User;

use App\Models\User;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\Rules\Password;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Profile > Password: checks the current password (rate limited by checkCurrentUserPassword()) and saves the
 * new one. The Livewire profile page (Livewire\Profile\Index) and its Svelte version
 * (Web\Profile\ProfileController) use this action. Returns the error message, or null when the password changed.
 */
class ChangeUserPassword
{
    use AsAction;

    /**
     * @throws ValidationException when a field is missing or the new password is too weak or not confirmed
     */
    public function handle(User $user, mixed $currentPassword, mixed $newPassword, mixed $newPasswordConfirmation): ?string
    {
        Validator::make([
            'current_password' => $currentPassword,
            'new_password' => $newPassword,
            'new_password_confirmation' => $newPasswordConfirmation,
        ], [
            'current_password' => ['required'],
            'new_password' => ['required', Password::defaults(), 'confirmed'],
        ])->validate();

        if (! checkCurrentUserPassword($currentPassword)) {
            return currentUserPasswordThrottleMessage() ?? 'Current password is incorrect.';
        }
        if ($newPassword !== $newPasswordConfirmation) {
            return 'The two new passwords does not match.';
        }

        // Changing the password invalidates the session, which clears the current team.
        $auditContext = ChangeUserEmail::auditContext($user);
        $user->update([
            'password' => Hash::make($newPassword),
        ]);
        auditLog('ui.user.password_changed', $auditContext);

        return null;
    }
}
