<?php

namespace App\Livewire\Profile;

use App\Actions\User\DeleteUserAccount;
use App\Services\AvatarStorageService;
use Illuminate\Support\Facades\Auth;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Validation\Rules\Password;
use Laravel\Fortify\Actions\DisableTwoFactorAuthentication;
use Laravel\Fortify\Actions\EnableTwoFactorAuthentication;
use Laravel\Fortify\Actions\GenerateNewRecoveryCodes;
use Livewire\Attributes\Validate;
use Livewire\Component;
use Livewire\WithFileUploads;

class Index extends Component
{
    use WithFileUploads;

    public int $userId;

    public string $email;

    public string $current_password;

    public string $new_password;

    public string $new_password_confirmation;

    #[Validate('required')]
    public string $name;

    public string $new_email = '';

    public string $email_verification_code = '';

    public bool $show_email_change = false;

    public bool $show_verification = false;

    public bool $uses_sso = false;

    public ?string $sso_provider_label = null;

    public $avatar;

    public function uploadAvatar(AvatarStorageService $avatarStorage): bool
    {
        try {
            $this->validate([
                'avatar' => ['required', 'image', 'mimes:jpg,jpeg,png,webp', 'max:5120', 'dimensions:max_width=6000,max_height=6000'],
            ]);

            $avatarStorage->store(Auth::user(), $this->avatar);
            $this->reset('avatar');
            $this->dispatch('avatar-updated', url: profile_avatar_url(Auth::user()->fresh()));
            $this->dispatch('success', 'Profile picture updated.');

            return true;
        } catch (\Throwable $e) {
            handleError($e, $this);

            return false;
        }
    }

    public function removeAvatar(AvatarStorageService $avatarStorage): void
    {
        try {
            $avatarStorage->delete(Auth::user());
            $this->dispatch('avatar-updated', url: null);
            $this->dispatch('success', 'Profile picture removed.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function mount()
    {
        $this->userId = Auth::id();
        $this->name = Auth::user()->name;
        $this->email = Auth::user()->email;

        $oauthIdentity = Auth::user()->oauthIdentities()->latest('id')->first();
        $this->uses_sso = $oauthIdentity !== null;
        $this->sso_provider_label = $oauthIdentity ? $this->providerLabel($oauthIdentity->provider) : null;

        // Check if there's a pending email change
        if (! $this->uses_sso && Auth::user()->hasEmailChangeRequest()) {
            $this->new_email = Auth::user()->pending_email;
            $this->show_verification = true;
        }
    }

    public function submit()
    {
        try {
            $this->validate([
                'name' => 'required',
            ]);
            Auth::user()->update([
                'name' => $this->name,
            ]);
            auditLog('ui.user.profile_updated', $this->auditContext(['changed_fields' => ['name']]));

            $this->dispatch('success', 'Profile updated.');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function requestEmailChange()
    {
        try {
            if ($this->rejectSsoEmailChange()) {
                return;
            }

            // For self-hosted, check if email is enabled
            if (! isCloud() && ! is_transactional_emails_enabled()) {
                $this->dispatch('error', 'Email functionality is not configured. Please contact your administrator.');

                return;
            }

            $this->validate([
                'new_email' => ['required', 'email', 'unique:users,email'],
            ]);

            $this->new_email = strtolower($this->new_email);

            // Skip rate limiting in development mode
            if (! isDev()) {
                // Rate limit by current user's email (1 request per 2 minutes)
                $userEmailKey = 'email-change:user:'.Auth::id();
                if (! RateLimiter::attempt($userEmailKey, 1, function () {}, 120)) {
                    $seconds = RateLimiter::availableIn($userEmailKey);
                    $this->dispatch('error', 'Too many requests. Please wait '.$seconds.' seconds before trying again.');

                    return;
                }

                // Rate limit by new email address (3 requests per hour per email)
                $newEmailKey = 'email-change:email:'.md5($this->new_email);
                if (! RateLimiter::attempt($newEmailKey, 3, function () {}, 3600)) {
                    $this->dispatch('error', 'This email address has received too many verification requests. Please try again later.');

                    return;
                }

                // Additional rate limit by IP address (5 requests per hour)
                $ipKey = 'email-change:ip:'.client_ip(request());
                if (! RateLimiter::attempt($ipKey, 5, function () {}, 3600)) {
                    $this->dispatch('error', 'Too many requests from your IP address. Please try again later.');

                    return;
                }
            }

            Auth::user()->requestEmailChange($this->new_email);
            auditLog('ui.user.email_change_requested', $this->auditContext());

            $this->show_email_change = false;
            $this->show_verification = true;

            $this->dispatch('success', 'Verification code sent to '.$this->new_email);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function verifyEmailChange()
    {
        try {
            if ($this->rejectSsoEmailChange()) {
                return;
            }

            $this->validate([
                'email_verification_code' => ['required', 'string', 'size:6'],
            ]);

            // Skip rate limiting in development mode
            if (! isDev()) {
                // Rate limit verification attempts (5 attempts per 10 minutes)
                $verifyKey = 'email-verify:user:'.Auth::id();
                if (! RateLimiter::attempt($verifyKey, 5, function () {}, 600)) {
                    $seconds = RateLimiter::availableIn($verifyKey);
                    $minutes = ceil($seconds / 60);
                    $this->dispatch('error', 'Too many verification attempts. Please wait '.$minutes.' minutes before trying again.');

                    // If too many failed attempts, clear the email change request for security
                    if (RateLimiter::attempts($verifyKey) >= 10) {
                        Auth::user()->clearEmailChangeRequest();
                        $this->new_email = '';
                        $this->email_verification_code = '';
                        $this->show_verification = false;
                        $this->dispatch('error', 'Email change request cancelled due to too many failed attempts. Please start over.');
                    }

                    return;
                }
            }

            if (! Auth::user()->isEmailChangeCodeValid($this->email_verification_code)) {
                $this->dispatch('error', 'Invalid or expired verification code.');

                return;
            }

            if (Auth::user()->confirmEmailChange($this->email_verification_code)) {
                // Clear rate limiters on successful verification (only in production)
                if (! isDev()) {
                    $verifyKey = 'email-verify:user:'.Auth::id();
                    RateLimiter::clear($verifyKey);
                }

                $this->email = Auth::user()->email;
                $this->new_email = '';
                $this->email_verification_code = '';
                $this->show_verification = false;

                $this->dispatch('success', 'Email address updated successfully.');
                $this->dispatch('close-email-change-modal');
                auditLog('ui.user.email_changed', $this->auditContext());
            } else {
                $this->dispatch('error', 'Failed to update email address.');
            }
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function resendVerificationCode()
    {
        try {
            if ($this->rejectSsoEmailChange()) {
                return;
            }

            // Check if there's a pending request
            if (! Auth::user()->hasEmailChangeRequest()) {
                $this->dispatch('error', 'No pending email change request.');

                return;
            }

            // Check if enough time has passed (at least half of the expiry time)
            $expiryMinutes = config('constants.email_change.verification_code_expiry_minutes', 10);
            $halfExpiryMinutes = $expiryMinutes / 2;
            $codeExpiry = Auth::user()->email_change_code_expires_at;
            $timeSinceCreated = $codeExpiry->subMinutes($expiryMinutes)->diffInMinutes(now());

            if ($timeSinceCreated < $halfExpiryMinutes) {
                $minutesToWait = ceil($halfExpiryMinutes - $timeSinceCreated);
                $this->dispatch('error', 'Please wait '.$minutesToWait.' more minutes before requesting a new code.');

                return;
            }

            $pendingEmail = Auth::user()->pending_email;

            // Skip rate limiting in development mode
            if (! isDev()) {
                // Rate limit by email address
                $newEmailKey = 'email-change:email:'.md5(strtolower($pendingEmail));
                if (! RateLimiter::attempt($newEmailKey, 3, function () {}, 3600)) {
                    $this->dispatch('error', 'This email address has received too many verification requests. Please try again later.');

                    return;
                }
            }

            // Generate and send new code
            Auth::user()->requestEmailChange($pendingEmail);

            $this->dispatch('success', 'New verification code sent to '.$pendingEmail);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function cancelEmailChange()
    {
        Auth::user()->clearEmailChangeRequest();
        $this->new_email = '';
        $this->email_verification_code = '';
        $this->show_email_change = false;
        $this->show_verification = false;

        $this->dispatch('success', 'Email change request cancelled.');
    }

    public function showEmailChangeForm()
    {
        if ($this->rejectSsoEmailChange()) {
            return;
        }

        $this->show_email_change = true;
        $this->new_email = '';
    }

    private function rejectSsoEmailChange(): bool
    {
        if (! Auth::user()->hasSsoIdentity()) {
            return false;
        }

        $this->uses_sso = true;
        $this->show_email_change = false;
        $this->show_verification = false;
        $this->dispatch('error', 'Email addresses managed by SSO cannot be changed in Coolify.');

        return true;
    }

    public function resetPassword()
    {
        try {
            $this->validate([
                'current_password' => ['required'],
                'new_password' => ['required', Password::defaults(), 'confirmed'],
            ]);
            if (! checkCurrentUserPassword($this->current_password)) {
                $this->dispatch('error', currentUserPasswordThrottleMessage() ?? 'Current password is incorrect.');

                return;
            }
            if ($this->new_password !== $this->new_password_confirmation) {
                $this->dispatch('error', 'The two new passwords does not match.');

                return;
            }
            // Changing the password invalidates the session, which clears the current team.
            $auditContext = $this->auditContext();
            auth()->user()->update([
                'password' => Hash::make($this->new_password),
            ]);
            auditLog('ui.user.password_changed', $auditContext);
            $this->dispatch('success', 'Password updated.');
            $this->current_password = '';
            $this->new_password = '';
            $this->new_password_confirmation = '';
            $this->dispatch('reloadWindow');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function deleteAccount(string $password, array $selectedActions = []): mixed
    {
        try {
            if (! verifyPasswordConfirmation($password, $this)) {
                return 'The provided password is incorrect.';
            }

            app(DeleteUserAccount::class)->handle(Auth::user());
            auditLog('ui.user.account_deleted', ['resource' => 'user']);

            Auth::guard('web')->logout();
            session()->invalidate();
            session()->regenerateToken();

            $this->redirect(route('login'));

            return true;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /** Profile > Configure 2FA: creates the secret that the setup shows. */
    public function enableTwoFactor(mixed $password = ''): mixed
    {
        return $this->changeTwoFactor($password, EnableTwoFactorAuthentication::class, 'two-factor-authentication-enabled');
    }

    public function disableTwoFactor(mixed $password = ''): mixed
    {
        return $this->changeTwoFactor($password, DisableTwoFactorAuthentication::class, 'two-factor-authentication-disabled');
    }

    public function regenerateRecoveryCodes(mixed $password = ''): mixed
    {
        return $this->changeTwoFactor($password, GenerateNewRecoveryCodes::class, 'recovery-codes-generated');
    }

    /**
     * Runs a Fortify 2FA action for the signed-in user after the password check of the password.confirm
     * middleware of the Fortify 2FA routes: the instance setting that turns off two-step confirmation does not
     * skip it. A checked password counts as a password confirmation for the session, as on the confirm page,
     * so that Validate 2FA does not ask again. Redirects with the status of the Fortify route.
     *
     * @param  class-string  $action
     */
    private function changeTwoFactor(mixed $password, string $action, string $status): mixed
    {
        try {
            $checksPassword = ! shouldSkipPasswordConfirmation(honorTwoStepSetting: false);
            if (! verifyPasswordConfirmation($password, $this, honorTwoStepSetting: false)) {
                return 'The provided password is incorrect.';
            }
            if ($checksPassword) {
                session()->passwordConfirmed();
            }

            app($action)(Auth::user());
            session()->flash('status', $status);
            $this->redirect(route('profile'));

            return true;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    private function providerLabel(string $provider): string
    {
        return match ($provider) {
            'oidc' => 'OIDC',
            default => str($provider)->headline()->toString(),
        };
    }

    private function auditContext(array $context = []): array
    {
        $user = Auth::user();

        return array_merge([
            'team_id' => $user->currentTeam()?->id,
            'resource' => 'user',
            'user_name' => $user->name,
        ], $context);
    }

    public function render()
    {
        $deleteUserAccount = app(DeleteUserAccount::class);

        return view('livewire.profile.index', [
            'accountDeletionBlockers' => $deleteUserAccount->blockers(Auth::user()),
            'accountDeletionActions' => $deleteUserAccount->confirmationActions(Auth::user()),
        ]);
    }
}
