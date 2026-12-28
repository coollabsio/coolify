<?php

namespace App\Actions\Fortify;

use App\Actions\User\HandOverAccountToEmailOwner;
use App\Models\User;
use Illuminate\Auth\Events\Verified;
use Illuminate\Support\Facades\DB;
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
        $handoverReason = match (true) {
            $user->created_by_invitation => 'invitation_account_password_reset',
            $user->isUnprovenPasswordAccount() => 'unverified_account_password_reset',
            default => null,
        };
        // One transaction, so a failed hand-over keeps the account unproven and the next reset runs it again.
        $newlyVerified = DB::transaction(function () use ($user, $input, $handoverReason): bool {
            $user->fill([
                'password' => Hash::make($input['password']),
                'force_password_reset' => false,
            ])->forceFill(['created_by_invitation' => false])->save();
            if ($handoverReason === null) {
                $user->deleteAllSessions();

                return false;
            }

            // The hand-over removes every other way in, so only the owner of the address uses the account now.
            $newlyVerified = ! $user->hasVerifiedEmail() && $user->markEmailAsVerified();
            HandOverAccountToEmailOwner::run($user, $handoverReason);

            return $newlyVerified;
        });
        if ($newlyVerified) {
            event(new Verified($user));
        }
    }
}
