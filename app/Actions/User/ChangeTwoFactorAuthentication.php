<?php

namespace App\Actions\User;

use App\Models\User;
use Laravel\Fortify\Actions\DisableTwoFactorAuthentication;
use Laravel\Fortify\Actions\EnableTwoFactorAuthentication;
use Laravel\Fortify\Actions\GenerateNewRecoveryCodes;
use Livewire\Component;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Profile > Two-factor authentication: Configure 2FA, Disable 2FA, and Regenerate recovery codes. The Livewire
 * profile page (Livewire\Profile\Index) and its Svelte version (Web\Profile\ProfileController) use this action.
 *
 * Runs the Fortify 2FA action after the password check of the password.confirm middleware of the Fortify 2FA
 * routes: the instance setting that turns off two-step confirmation does not skip it. A checked password
 * counts as a password confirmation for the session, as on the confirm page, so that Validate 2FA does not ask
 * again. Flashes the status of the Fortify route, which the profile page reads.
 */
class ChangeTwoFactorAuthentication
{
    use AsAction;

    public const ACTIONS = [
        'enable' => [EnableTwoFactorAuthentication::class, 'two-factor-authentication-enabled'],
        'disable' => [DisableTwoFactorAuthentication::class, 'two-factor-authentication-disabled'],
        'recovery-codes' => [GenerateNewRecoveryCodes::class, 'recovery-codes-generated'],
    ];

    /**
     * @param  'enable'|'disable'|'recovery-codes'  $change
     * @param  Component|null  $component  the Livewire component that gets the `password` error
     * @return bool false when the password is wrong
     */
    public function handle(User $user, string $change, mixed $password, ?Component $component = null): bool
    {
        [$action, $status] = self::ACTIONS[$change];

        $checksPassword = ! shouldSkipPasswordConfirmation(honorTwoStepSetting: false);
        if (! verifyPasswordConfirmation($password, $component, honorTwoStepSetting: false)) {
            return false;
        }
        if ($checksPassword) {
            session()->passwordConfirmed();
        }

        app($action)($user);
        session()->flash('status', $status);

        return true;
    }
}
