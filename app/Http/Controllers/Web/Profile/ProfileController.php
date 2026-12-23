<?php

namespace App\Http\Controllers\Web\Profile;

use App\Actions\User\ChangeTwoFactorAuthentication;
use App\Actions\User\ChangeUserEmail;
use App\Actions\User\ChangeUserPassword;
use App\Actions\User\DeleteUserAccount;
use App\Actions\User\ManageUserPasskey;
use App\Http\Controllers\Controller;
use App\Models\User;
use App\Services\AvatarStorageService;
use App\Support\PasskeyRelyingParty;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Auth;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;
use Laravel\Passkeys\Passkey;

/**
 * The Svelte (Inertia) version of the profile page (Livewire\Profile\Index with Livewire\Profile\Passkeys).
 * Like the Livewire page, every logged-in user can open it, and every endpoint works on the signed-in user only.
 *
 * Form endpoints answer with the page itself and a toast (like StorageController::failed()), so a concurrent
 * request of the session cannot drop the toast. The confirmation dialogs (2FA, passkey delete, account delete)
 * use the JSON contract of lib/confirmation.ts.
 */
class ProfileController extends Controller
{
    public function show(): Response
    {
        return $this->page();
    }

    /**
     * @param  array<string, string>  $errors  the field errors of a failed submit
     * @param  array{dialog?: 'verification'|'closed'|null}  $state  the email dialog after an email step
     */
    private function page(array $errors = [], array $state = []): Response
    {
        /** @var User $user */
        $user = Auth::user();
        $oauthIdentity = $user->oauthIdentities()->latest('id')->first();
        $usesSso = $oauthIdentity !== null;
        $status = session('status');
        $deleteUserAccount = app(DeleteUserAccount::class);
        $twoFactorConfirmed = (bool) $user->two_factor_confirmed_at;
        $passkeysEnabled = (bool) instanceSettings()->is_passkey_enabled;
        $passkeysAvailable = $passkeysEnabled && PasskeyRelyingParty::isAvailable();

        $props = [
            'title' => 'Profile | Coolify',
            'profile' => [
                'name' => $user->name,
                'email' => $user->email,
                'avatarUrl' => $user->avatar_path ? profile_avatar_url($user) : null,
                'initial' => strtoupper(mb_substr($user->name ?: $user->email, 0, 1)),
            ],
            'usesSso' => $usesSso,
            'ssoProviderLabel' => $oauthIdentity ? $this->providerLabel($oauthIdentity->provider) : null,
            'emailChange' => $usesSso ? null : [
                'pendingEmail' => $user->hasEmailChangeRequest() ? $user->pending_email : null,
                // The Livewire page opens the code form on load while a change is pending.
                'showVerification' => ($state['dialog'] ?? null) === null ? $user->hasEmailChangeRequest() : $state['dialog'] === 'verification',
                'expiryMinutes' => (int) config('constants.email_change.verification_code_expiry_minutes', 10),
            ],
            'twoFactor' => [
                'confirmed' => $twoFactorConfirmed,
                // Shown only right after Configure 2FA (the flashed status of the Fortify route), like the Blade page.
                'setup' => $status === 'two-factor-authentication-enabled' && $user->two_factor_secret ? [
                    'qrCodeSvg' => $user->twoFactorQrCodeSvg(),
                    'secret' => decrypt($user->two_factor_secret),
                    'url' => $user->twoFactorQrCodeUrl(),
                    'confirmUrl' => route('two-factor.confirm', absolute: false),
                ] : null,
                'recoveryCodes' => $twoFactorConfirmed && in_array($status, ['two-factor-authentication-confirmed', 'recovery-codes-generated'], true)
                    ? $user->recoveryCodes()
                    : null,
            ],
            'passkeys' => $passkeysEnabled ? [
                'available' => $passkeysAvailable,
                'showForm' => $status === 'passkey-add',
                'addUrl' => route('profile.passkeys.confirm', absolute: false),
                'items' => $user->passkeys()->latest()->get()->map(fn (Passkey $passkey): array => [
                    'id' => $passkey->id,
                    'name' => $passkey->name,
                    'authenticator' => $passkey->authenticator ?? 'Passkey',
                    'added' => $passkey->created_at->diffForHumans(),
                    'lastUsed' => $passkey->last_used_at ? $passkey->last_used_at->diffForHumans() : null,
                ])->values()->all(),
            ] : null,
            'accountDeletion' => [
                'blockers' => $deleteUserAccount->blockers($user),
                'actions' => $deleteUserAccount->confirmationActions($user),
            ],
            'apiTokensUrl' => route('security.api-tokens', absolute: false),
            // The Blade page shows "Profile update failed" while the session holds errors (Validate 2FA).
            'hasSessionErrors' => session()->has('errors'),
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Profile/Index', $props);
    }

    /** Profile details > Save (Livewire submit()). */
    public function update(Request $request): Response
    {
        try {
            Validator::make(['name' => $request->input('name')], ['name' => 'required'])->validate();
            $name = $request->input('name');
            if (! is_string($name)) {
                throw ValidationException::withMessages(['name' => 'The name field must be a string.']);
            }
            Auth::user()->update(['name' => $name]);
            auditLog('ui.user.profile_updated', ChangeUserEmail::auditContext(Auth::user(), ['changed_fields' => ['name']]));
        } catch (\Throwable $e) {
            // Livewire shows a failed validation of this form only as a toast (handleError()).
            return $this->respond($request, [['error', $e->getMessage()]]);
        }

        return $this->respond($request, [['success', 'Profile updated.']]);
    }

    /** Avatar > Browse… (Livewire uploadAvatar()): the browser sends the 256 px JPEG that it made. */
    public function storeAvatar(Request $request, AvatarStorageService $avatarStorage): Response
    {
        try {
            Validator::make($request->only('avatar'), ['avatar' => AvatarStorageService::UPLOAD_RULES])->validate();
            $avatarStorage->store(Auth::user(), $request->file('avatar'));
        } catch (\Throwable $e) {
            return $this->respond($request, [['error', $e->getMessage()]]);
        }

        return $this->respond($request, [['success', 'Profile picture updated.']]);
    }

    /** Avatar > Remove (Livewire removeAvatar()). */
    public function destroyAvatar(Request $request, AvatarStorageService $avatarStorage): Response
    {
        try {
            $avatarStorage->delete(Auth::user());
        } catch (\Throwable $e) {
            return $this->respond($request, [['error', $e->getMessage()]]);
        }

        return $this->respond($request, [['success', 'Profile picture removed.']]);
    }

    /** Change email > Send code. */
    public function requestEmailChange(Request $request): Response
    {
        return $this->emailChange($request, fn (User $user): array => ChangeUserEmail::make()->request($user, $request->input('new_email')));
    }

    /** Verify new email > Verify email. */
    public function verifyEmailChange(Request $request): Response
    {
        return $this->emailChange($request, fn (User $user): array => ChangeUserEmail::make()->verify($user, $request->input('email_verification_code')));
    }

    /** Verify new email > Resend code. */
    public function resendEmailChange(Request $request): Response
    {
        return $this->emailChange($request, fn (User $user): array => ChangeUserEmail::make()->resend($user));
    }

    /** Verify new email > Close (Livewire cancelEmailChange()). */
    public function cancelEmailChange(Request $request): Response
    {
        return $this->emailChange($request, fn (User $user): array => ChangeUserEmail::make()->cancel($user));
    }

    /** Password > Change password (Livewire resetPassword()). The page loads again in full after a change. */
    public function updatePassword(Request $request): Response
    {
        try {
            $error = ChangeUserPassword::make()->handle(Auth::user(), $request->input('current_password'), $request->input('new_password'), $request->input('new_password_confirmation'));
        } catch (\Throwable $e) {
            return $this->respond($request, [['error', $e->getMessage()]]);
        }
        if ($error !== null) {
            return $this->respond($request, [['error', $error]]);
        }

        Inertia::flash('reloadWindow', true);

        return $this->respond($request, [['success', 'Password updated.']]);
    }

    /**
     * Configure 2FA, Disable 2FA, and Regenerate recovery codes (the password step of the dialog is always shown,
     * alwaysConfirmPassword). The flashed status shows the setup or the recovery codes on the next page load.
     */
    public function twoFactor(Request $request, string $change): JsonResponse
    {
        abort_unless(array_key_exists($change, ChangeTwoFactorAuthentication::ACTIONS), 404);

        if (! ChangeTwoFactorAuthentication::make()->handle(Auth::user(), $change, $request->input('password'))) {
            return $this->wrongPassword();
        }

        return response()->json(['redirect' => $this->pageUrl($request)]);
    }

    /** Passkeys > Create passkey: the browser registered the passkey through the Laravel Passkeys routes. */
    public function passkeyRegistered(Request $request): Response
    {
        abort_unless(instanceSettings()->is_passkey_enabled, 404);

        return $this->respond($request, [['success', 'Passkey added.']]);
    }

    /**
     * Passkeys > Rename > Save. The route parameter is not named {passkey}: Laravel Passkeys binds that name to any
     * passkey, and ManageUserPasskey looks the id up among the passkeys of the user.
     */
    public function renamePasskey(Request $request, int $passkeyId): Response
    {
        try {
            ManageUserPasskey::make()->rename(Auth::user(), $passkeyId, $request->input('name'));
        } catch (ValidationException $e) {
            // Livewire shows the message below the passkey list (@error('name')).
            return $this->respond($request, [], ['passkeyName' => $e->validator->errors()->first('name')]);
        }

        return $this->respond($request, [['success', 'Passkey renamed.']]);
    }

    /** Passkeys > Delete (confirmation dialog with the passkey name and the password). */
    public function destroyPasskey(Request $request, int $passkeyId): JsonResponse
    {
        if (! ManageUserPasskey::make()->delete(Auth::user(), $passkeyId, $request->input('password'))) {
            return $this->wrongPassword();
        }

        return response()->json(['toast' => ['type' => 'success', 'title' => 'Success', 'description' => 'Passkey deleted.']]);
    }

    /** Danger zone > Delete account (Livewire deleteAccount()). */
    public function destroy(Request $request): JsonResponse
    {
        if (! verifyPasswordConfirmation($request->input('password'))) {
            return $this->wrongPassword();
        }

        try {
            app(DeleteUserAccount::class)->handle(Auth::user());
        } catch (\Throwable $e) {
            return response()->json(['message' => $e->getMessage()], 500);
        }
        auditLog('ui.user.account_deleted', ['resource' => 'user']);

        Auth::guard('web')->logout();
        $request->session()->invalidate();
        $request->session()->regenerateToken();

        return response()->json(['redirect' => route('login', absolute: false)]);
    }

    /**
     * @param  callable(User): array{toasts: list<array{0: 'success'|'error', 1: string}>, dialog: 'verification'|'closed'|null, sso?: bool, changed?: bool}  $step
     */
    private function emailChange(Request $request, callable $step): Response
    {
        try {
            $outcome = $step(Auth::user());
        } catch (\Throwable $e) {
            return $this->respond($request, [['error', $e->getMessage()]]);
        }
        if ($outcome['changed'] ?? false) {
            Inertia::flash('closeEmailDialog', true);
        }

        return $this->respond($request, $outcome['toasts'], [], ['dialog' => $outcome['dialog']]);
    }

    /**
     * The page itself with the toasts of the action, at the URL of the page that sent the form (for example
     * ?ui=svelte), like StorageController::failed().
     *
     * @param  list<array{0: 'success'|'error', 1: string}>  $toasts
     * @param  array<string, string>  $errors
     * @param  array{dialog?: 'verification'|'closed'|null}  $state
     */
    private function respond(Request $request, array $toasts, array $errors = [], array $state = []): Response
    {
        $flash = array_map(fn (array $toast): array => [
            'type' => $toast[0],
            'title' => $toast[0] === 'success' ? 'Success' : 'Error',
            'description' => e($toast[1]),
        ], $toasts);
        if ($flash !== []) {
            Inertia::flash('toast', $flash[0]);
        }
        if (count($flash) > 1) {
            Inertia::flash('moreToasts', array_slice($flash, 1));
        }
        Inertia::resolveUrlUsing(fn (): string => $this->pageUrl($request));

        return $this->page($errors, $state);
    }

    /**
     * The 422 answer of lib/confirmation.ts that shows the message below the password field.
     */
    private function wrongPassword(): JsonResponse
    {
        return response()->json(['errors' => ['password' => [currentUserPasswordThrottleMessage() ?? 'The provided password is incorrect.']]], 422);
    }

    /**
     * The profile page with the query of the page that sent the form (for example ?ui=svelte).
     */
    private function pageUrl(Request $request): string
    {
        $referer = (string) $request->headers->get('referer');
        $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? parse_url($referer, PHP_URL_QUERY) : null;

        return route('profile', absolute: false).($query ? '?'.$query : '');
    }

    private function providerLabel(string $provider): string
    {
        return match ($provider) {
            'oidc' => 'OIDC',
            default => str($provider)->headline()->toString(),
        };
    }
}
