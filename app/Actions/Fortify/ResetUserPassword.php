<?php

namespace App\Actions\Fortify;

use App\Actions\User\HandOverAccountToEmailOwner;
use App\Models\User;
use Illuminate\Auth\Events\Verified;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\Rules\Password;
use Laravel\Fortify\Contracts\ResetsUserPasswords;

class ResetUserPassword implements ResetsUserPasswords
{
    /**
     * Validate and reset the user's forgotten password.
     *
     * @param  array<string, string>  $input
     */
    public function reset(User $user, array $input): void
    {
        Validator::make($input, [
            'password' => ['required', Password::defaults(), 'confirmed'],
        ])->validate();

        // The reset link went to the mailbox, so its owner now holds the password.
        $takesOverInvitationAccount = $user->created_by_invitation;
        $user->fill([
            'password' => Hash::make($input['password']),
            'force_password_reset' => false,
        ])->forceFill(['created_by_invitation' => false])->save();
        if ($takesOverInvitationAccount) {
            // The hand-over removes every other way in, so only the owner of the address uses the account now.
            if (! $user->hasVerifiedEmail() && $user->markEmailAsVerified()) {
                event(new Verified($user));
            }
            HandOverAccountToEmailOwner::run($user, 'invitation_account_password_reset');
        } else {
            $user->deleteAllSessions();
        }
    }
}
