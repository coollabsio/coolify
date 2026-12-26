<?php

namespace App\Providers;

use App\Actions\Fortify\CreateNewUser;
use App\Actions\Fortify\ResetUserPassword;
use App\Actions\Fortify\UpdateUserPassword;
use App\Http\Middleware\ForgetStaleTwoFactorChallenge;
use App\Models\OauthSetting;
use App\Models\User;
use App\Services\Auth\SingleUseTwoFactorProvider;
use App\Support\PasskeyRelyingParty;
use App\Support\RootSetupWindow;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Event;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\Password;
use Illuminate\Support\ServiceProvider;
use Illuminate\Validation\ValidationException;
use Laravel\Fortify\Contracts\FailedPasswordResetResponse as FailedPasswordResetResponseContract;
use Laravel\Fortify\Contracts\RegisterResponse;
use Laravel\Fortify\Contracts\TwoFactorAuthenticationProvider;
use Laravel\Fortify\Events\TwoFactorAuthenticationChallenged;
use Laravel\Fortify\Fortify;
use Laravel\Fortify\Http\Responses\FailedPasswordResetResponse;

class FortifyServiceProvider extends ServiceProvider
{
    /**
     * Register any application services.
     */
    public function register(): void
    {
        $this->app->instance(RegisterResponse::class, new class implements RegisterResponse
        {
            public function toResponse($request)
            {
                // First user (root) will be redirected to /settings instead of / on registration.
                if ($request->user()->currentTeam()?->id === 0) {
                    return redirect()->route('settings.index');
                }

                return redirect(RouteServiceProvider::HOME);
            }
        });

        $this->app->singleton(TwoFactorAuthenticationProvider::class, SingleUseTwoFactorProvider::class);

        // The broker reports an unknown address and a wrong token separately. Answer both alike,
        // so that the reset form does not reveal which addresses have an account.
        $this->app->bind(
            FailedPasswordResetResponseContract::class,
            fn () => new FailedPasswordResetResponse(Password::INVALID_TOKEN)
        );
    }

    /**
     * Bootstrap any application services.
     */
    public function boot(): void
    {
        Fortify::createUsersUsing(CreateNewUser::class);
        Fortify::registerView(function () {
            $isFirstUser = User::count() === 0;

            $settings = instanceSettings();
            if (! $settings->isPasswordRegistrationAllowed()) {
                return redirect()->route('login');
            }

            return view('auth.register', [
                'isFirstUser' => $isFirstUser,
                'isRootUserPredefined' => $isFirstUser && RootSetupWindow::isReservedForPredefinedRootUser(),
                'isRootSetupWindowPending' => $isFirstUser && RootSetupWindow::isPending(),
                'isRootSetupWindowClosed' => $isFirstUser && ! RootSetupWindow::isOpen(),
            ]);
        });

        Fortify::loginView(function () {
            $settings = instanceSettings();
            $enabled_oauth_providers = OauthSetting::where('enabled', true)->get();
            $users = User::count();
            if ($users == 0 && $settings->isPasswordRegistrationAllowed()) {
                // If there are no users and password registration is allowed, redirect to registration.
                return redirect()->route('register');
            }

            return view('auth.login', [
                'is_registration_enabled' => $settings->isPasswordRegistrationAllowed(),
                'can_register_with_oauth' => $enabled_oauth_providers->contains(
                    fn (OauthSetting $oauthSetting) => $oauthSetting->couldBeEnabled() && $oauthSetting->allowsUserCreation()
                ),
                'enabled_oauth_providers' => $enabled_oauth_providers,
                'passkeys_available' => PasskeyRelyingParty::isAvailable(),
            ]);
        });

        Fortify::authenticateUsing(function (Request $request) {
            $email = strtolower($request->email);
            $user = User::where('email', $email)->with('teams')->first();
            if (
                $user &&
                Hash::check($request->password, $user->password)
            ) {
                $user->updated_at = now();
                $user->save();

                // Pending team invitations are not accepted here; the user accepts
                // them explicitly on the invitation page (team.invitation.show).
                // Restore the last active team; only fall back when unambiguous.
                $team = $user->resolveStoredTeam();
                if (! $team && $user->teams->isEmpty()) {
                    $team = $user->recreate_personal_team();
                }
                if ($team) {
                    session(['currentTeam' => $team]);
                }
                // Otherwise (multiple teams, no stored choice) leave the session
                // team unset so the user is sent to the team-selection screen.

                return $user;
            }
        });
        Fortify::requestPasswordResetLinkView(function () {
            return view('auth.forgot-password');
        });
        Fortify::resetPasswordView(function ($request) {
            return view('auth.reset-password', ['request' => $request]);
        });
        Fortify::resetUserPasswordsUsing(ResetUserPassword::class);

        Fortify::updateUserPasswordsUsing(UpdateUserPassword::class);

        // The password confirmation shares the limit on wrong guesses with the other checks of the current password.
        Fortify::confirmPasswordsUsing(function (User $user, ?string $password): bool {
            if ($throttleMessage = currentUserPasswordThrottleMessage()) {
                throw ValidationException::withMessages(['password' => $throttleMessage])->status(429);
            }

            return checkCurrentUserPassword($password);
        });

        Fortify::confirmPasswordView(function () {
            return view('auth.confirm-password', [
                'can_confirm_with_passkey' => PasskeyRelyingParty::isAvailable()
                    && auth()->user()->hasPasskeysEnabled(),
            ]);
        });

        Fortify::twoFactorChallengeView(function () {
            return view('auth.two-factor-challenge');
        });

        // Password and OAuth logins both dispatch this event when they open a challenge.
        // ForgetStaleTwoFactorChallenge ends the challenge when the password changes.
        Event::listen(TwoFactorAuthenticationChallenged::class, function (TwoFactorAuthenticationChallenged $event): void {
            session()->put('login.password_hash', ForgetStaleTwoFactorChallenge::passwordHash($event->user));
        });
    }
}
