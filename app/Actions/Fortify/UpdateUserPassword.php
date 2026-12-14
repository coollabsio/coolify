<?php

namespace App\Actions\Fortify;

use App\Models\User;
use Closure;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\Rules\Password;
use Illuminate\Validation\ValidationException;
use Laravel\Fortify\Contracts\UpdatesUserPasswords;

class UpdateUserPassword implements UpdatesUserPasswords
{
    /**
     * Validate and update the user's password.
     *
     * @param  array<string, string>  $input
     */
    public function update(User $user, array $input): void
    {
        // Refuse before the validation, so that the errors do not tell whether a guess is right while the limit is reached.
        if ($throttleMessage = currentUserPasswordThrottleMessage()) {
            throw ValidationException::withMessages(['current_password' => $throttleMessage])
                ->errorBag('updatePassword')
                ->status(429);
        }

        Validator::make($input, [
            'current_password' => ['required', 'string', function (string $attribute, mixed $value, Closure $fail): void {
                if (! checkCurrentUserPassword($value)) {
                    $fail(__('The provided password does not match your current password.'));
                }
            }],
            'password' => ['required', Password::defaults(), 'confirmed'],
        ])->validateWithBag('updatePassword');

        // Changing the password invalidates the session, which clears the current team.
        $teamId = $user->currentTeam()?->id;
        $user->fill([
            'password' => Hash::make($input['password']),
        ])->save();
        auditLog('ui.user.password_changed', [
            'team_id' => $teamId,
            'resource' => 'user',
            'user_name' => $user->name,
        ]);
    }
}
