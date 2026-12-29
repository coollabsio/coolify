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
use App\Support\UiStack;
use Closure;
use Illuminate\Contracts\View\View;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Event;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\Password;
use Illuminate\Support\ServiceProvider;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response as InertiaResponse;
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

            $data = [
                'isFirstUser' => $isFirstUser,
                'isRootUserPredefined' => $isFirstUser && RootSetupWindow::isReservedForPredefinedRootUser(),
                'isRootSetupWindowPending' => $isFirstUser && RootSetupWindow::isPending(),
                'isRootSetupWindowClosed' => $isFirstUser && ! RootSetupWindow::isOpen(),
            ];

            return $this->authView('auth.register', $data, 'Auth/Register', fn (): array => [
                ...$data,
                'rootSetupMinutes' => RootSetupWindow::MINUTES,
                // auth/register.blade.php: getOldOrLocal()
                'old' => [
                    'name' => old('name') != '' ? old('name') : (app()->environment('local') ? 'test3 normal user' : ''),
                    'email' => old('email') != '' ? old('email') : (app()->environment('local') ? 'test3@example.com' : ''),
                ],
                'loginUrl' => route('login'),
                'fieldErrors' => self::firstFieldErrors(['name', 'email', 'password', 'password_confirmation']),
                'labels' => self::translations([
                    'name' => 'input.name',
                    'email' => 'input.email',
                    'password' => 'input.password',
                    'passwordAgain' => 'input.password.again',
                    'alreadyRegistered' => 'auth.already_registered',
                ]),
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

            $data = [
                'is_registration_enabled' => $settings->isPasswordRegistrationAllowed(),
                'can_register_with_oauth' => $enabled_oauth_providers->contains(
                    fn (OauthSetting $oauthSetting) => $oauthSetting->couldBeEnabled() && $oauthSetting->allowsUserCreation()
                ),
                'enabled_oauth_providers' => $enabled_oauth_providers,
                'passkeys_available' => PasskeyRelyingParty::isAvailable(),
            ];

            return $this->authView('auth.login', $data, 'Auth/Login', fn (): array => [
                'isRegistrationEnabled' => $data['is_registration_enabled'],
                'canRegisterWithOauth' => $data['can_register_with_oauth'],
                'oauthProviders' => $enabled_oauth_providers->map(fn (OauthSetting $provider): array => [
                    'redirectUrl' => '/auth/'.$provider->provider.'/redirect',
                    'iconUrl' => $provider->provider !== 'oidc' ? asset('svgs/'.$provider->provider.'.svg') : null,
                    'label' => $provider->loginLabel(),
                ])->values()->all(),
                'passkeysAvailable' => $data['passkeys_available'],
                'passkeyRoutes' => ['options' => route('passkey.login-options'), 'submit' => route('passkey.login')],
                'transactionalEmails' => is_transactional_emails_enabled(),
                // auth/login.blade.php fills in the seeded dev user with @env('local').
                'defaults' => app()->environment('local') ? ['email' => 'test@example.com', 'password' => 'password'] : null,
                'error' => session('error'),
                'labels' => self::translations([
                    'email' => 'input.email',
                    'password' => 'input.password',
                    'forgotPassword' => 'auth.forgot_password_link',
                    'forgotPasswordDisabled' => 'auth.forgot_password_disabled_tooltip',
                    'login' => 'auth.login',
                    'registerNow' => 'auth.register_now',
                    'registerWithOauth' => 'auth.register_with_oauth',
                    'registrationDisabled' => 'auth.registration_disabled',
                ]),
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
            return $this->authView('auth.forgot-password', [], 'Auth/ForgotPassword', fn (): array => [
                'transactionalEmails' => is_transactional_emails_enabled(),
                'docsUrl' => config('constants.urls.docs'),
                'labels' => self::translations([
                    'email' => 'input.email',
                    'sendEmail' => 'auth.forgot_password_send_email',
                ]),
            ]);
        });
        Fortify::resetPasswordView(function ($request) {
            return $this->authView('auth.reset-password', ['request' => $request], 'Auth/ResetPassword', fn (): array => [
                'token' => (string) $request->route('token'),
                'email' => (string) $request->query('email'),
                'fieldErrors' => self::firstFieldErrors(['password', 'password_confirmation']),
                'labels' => self::translations([
                    'password' => 'input.password',
                    'passwordAgain' => 'input.password.again',
                    'resetPassword' => 'auth.reset_password',
                ]),
            ]);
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
            $canConfirmWithPasskey = PasskeyRelyingParty::isAvailable() && auth()->user()->hasPasskeysEnabled();

            return $this->authView('auth.confirm-password', ['can_confirm_with_passkey' => $canConfirmWithPasskey], 'Auth/ConfirmPassword', fn (): array => [
                'canConfirmWithPasskey' => $canConfirmWithPasskey,
                'passkeyRoutes' => ['options' => route('passkey.confirm-options'), 'submit' => route('passkey.confirm')],
                'labels' => self::translations([
                    'password' => 'input.password',
                    'confirmPassword' => 'auth.confirm_password',
                ]),
            ]);
        });

        Fortify::twoFactorChallengeView(function () {
            return $this->authView('auth.two-factor-challenge', [], 'Auth/TwoFactorChallenge', fn (): array => [
                'labels' => self::translations([
                    'recoveryCode' => 'input.recovery_code',
                ]),
            ]);
        });

        // Password and OAuth logins both dispatch this event when they open a challenge.
        // ForgetStaleTwoFactorChallenge ends the challenge when the password changes.
        Event::listen(TwoFactorAuthenticationChallenged::class, function (TwoFactorAuthenticationChallenged $event): void {
            session()->put('login.password_hash', ForgetStaleTwoFactorChallenge::passwordHash($event->user));
        });
    }

    /**
     * The Blade view, or its Svelte (Inertia) version (resources/js/inertia/pages/Auth) when this request
     * uses that stack (UiStack::forRequest). Both forms post natively to the same Fortify routes.
     *
     * @param  array<string, mixed>  $data  The data of the Blade view.
     * @param  Closure(): array<string, mixed>  $props  The props of the Svelte page, besides the session messages.
     */
    private function authView(string $view, array $data, string $page, Closure $props): View|InertiaResponse
    {
        $request = request();
        $request->attributes->set(UiStack::HAS_TWO_STACKS_ATTRIBUTE, true);

        if (UiStack::forRequest($request) !== UiStack::SVELTE) {
            return view($view, $data);
        }

        return Inertia::render($page, [
            'title' => 'Coolify',
            'status' => session('status'),
            // Every message, like $errors->all() in the Blade views (the shared `errors` prop keeps one per field).
            'errorMessages' => session('errors')?->getBag('default')->all() ?? [],
            ...$props(),
        ]);
    }

    /**
     * The first message of each field, like @error() under the fields of components/forms/input.blade.php.
     *
     * @param  list<string>  $fields
     * @return array<string, string>
     */
    private static function firstFieldErrors(array $fields): array
    {
        $bag = session('errors')?->getBag('default');

        return collect($fields)
            ->filter(fn (string $field): bool => (bool) $bag?->has($field))
            ->mapWithKeys(fn (string $field): array => [$field => $bag->first($field)])
            ->all();
    }

    /**
     * @param  array<string, string>  $keys  Prop name => translation key.
     * @return array<string, string>
     */
    private static function translations(array $keys): array
    {
        return array_map(fn (string $key): string => (string) __($key), $keys);
    }
}
