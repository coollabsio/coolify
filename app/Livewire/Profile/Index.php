<?php

namespace App\Livewire\Profile;

use App\Actions\User\ChangeTwoFactorAuthentication;
use App\Actions\User\ChangeUserEmail;
use App\Actions\User\ChangeUserPassword;
use App\Actions\User\DeleteUserAccount;
use App\Services\AvatarStorageService;
use Illuminate\Support\Facades\Auth;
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
                'avatar' => AvatarStorageService::UPLOAD_RULES,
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
            $outcome = ChangeUserEmail::make()->request(Auth::user(), $this->new_email);
            $this->resetErrorBag();
            $this->applyEmailChange($outcome);
            // The action lowercases the address after the validation passed.
            if (! isset($outcome['sso']) && $outcome['toasts'][0][1] !== ChangeUserEmail::NOT_CONFIGURED_MESSAGE) {
                $this->new_email = strtolower($this->new_email);
            }
            if ($outcome['dialog'] === 'verification') {
                $this->show_email_change = false;
            }
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function verifyEmailChange()
    {
        try {
            $outcome = ChangeUserEmail::make()->verify(Auth::user(), $this->email_verification_code);
            $this->resetErrorBag();
            $this->applyEmailChange($outcome);
            if ($outcome['changed'] ?? false) {
                $this->email = Auth::user()->email;
                $this->dispatch('close-email-change-modal');
            }
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function resendVerificationCode()
    {
        try {
            $this->applyEmailChange(ChangeUserEmail::make()->resend(Auth::user()));
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function cancelEmailChange()
    {
        $this->applyEmailChange(ChangeUserEmail::make()->cancel(Auth::user()));
        $this->show_email_change = false;
    }

    /**
     * Shows the toasts of a ChangeUserEmail step and opens or resets the dialog state.
     *
     * @param  array{toasts: list<array{0: 'success'|'error', 1: string}>, dialog: 'verification'|'closed'|null, sso?: bool, changed?: bool}  $outcome
     */
    private function applyEmailChange(array $outcome): void
    {
        if ($outcome['sso'] ?? false) {
            $this->uses_sso = true;
            $this->show_email_change = false;
        }
        if ($outcome['dialog'] === 'verification') {
            $this->show_verification = true;
        } elseif ($outcome['dialog'] === 'closed') {
            if (! ($outcome['sso'] ?? false)) {
                $this->new_email = '';
                $this->email_verification_code = '';
            }
            $this->show_verification = false;
        }
        foreach ($outcome['toasts'] as [$type, $message]) {
            $this->dispatch($type, $message);
        }
    }

    public function showEmailChangeForm()
    {
        if (Auth::user()->hasSsoIdentity()) {
            $this->uses_sso = true;
            $this->show_email_change = false;
            $this->show_verification = false;
            $this->dispatch('error', ChangeUserEmail::SSO_MESSAGE);

            return;
        }

        $this->show_email_change = true;
        $this->new_email = '';
    }

    public function resetPassword()
    {
        try {
            $error = ChangeUserPassword::make()->handle(Auth::user(), $this->current_password ?? null, $this->new_password ?? null, $this->new_password_confirmation ?? null);
            $this->resetErrorBag();
            if ($error !== null) {
                $this->dispatch('error', $error);

                return;
            }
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
        return $this->changeTwoFactor($password, 'enable');
    }

    public function disableTwoFactor(mixed $password = ''): mixed
    {
        return $this->changeTwoFactor($password, 'disable');
    }

    public function regenerateRecoveryCodes(mixed $password = ''): mixed
    {
        return $this->changeTwoFactor($password, 'recovery-codes');
    }

    /**
     * Runs a 2FA change of ChangeTwoFactorAuthentication and opens the profile page again with its status.
     *
     * @param  'enable'|'disable'|'recovery-codes'  $change
     */
    private function changeTwoFactor(mixed $password, string $change): mixed
    {
        try {
            if (! ChangeTwoFactorAuthentication::make()->handle(Auth::user(), $change, $password, $this)) {
                return 'The provided password is incorrect.';
            }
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
        return ChangeUserEmail::auditContext(Auth::user(), $context);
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
