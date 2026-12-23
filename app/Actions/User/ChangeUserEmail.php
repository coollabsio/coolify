<?php

namespace App\Actions\User;

use App\Models\User;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The email change of Profile > Profile details: request a code for a new address, verify it, send a new code,
 * or cancel. The Livewire profile page (Livewire\Profile\Index) and its Svelte version
 * (Web\Profile\ProfileController) use this action.
 *
 * Each step returns the toasts to show (`[type, message]`, type `success` or `error`, in order) and the state
 * of the dialog after the step: `verification` (the code form is open) or `closed`, or null when it is
 * unchanged. `sso` is set when the address is managed by SSO, `changed` when the new address was saved.
 *
 * @phpstan-type Outcome array{toasts: list<array{0: 'success'|'error', 1: string}>, dialog: 'verification'|'closed'|null, sso?: bool}
 */
class ChangeUserEmail
{
    use AsAction;

    public const SSO_MESSAGE = 'Email addresses managed by SSO cannot be changed in Coolify.';

    public const NOT_CONFIGURED_MESSAGE = 'Email functionality is not configured. Please contact your administrator.';

    /**
     * @return Outcome
     *
     * @throws ValidationException when the new address is not valid
     */
    public function request(User $user, mixed $newEmail): array
    {
        if ($user->hasSsoIdentity()) {
            return self::sso();
        }

        // For self-hosted, check if email is enabled
        if (! isCloud() && ! is_transactional_emails_enabled()) {
            return self::error(self::NOT_CONFIGURED_MESSAGE);
        }

        Validator::make(['new_email' => $newEmail], [
            'new_email' => ['required', 'email', 'unique:users,email'],
        ])->validate();

        $newEmail = strtolower((string) $newEmail);

        // Skip rate limiting in development mode
        if (! isDev()) {
            // Rate limit by current user's email (1 request per 2 minutes)
            $userEmailKey = 'email-change:user:'.$user->id;
            if (! RateLimiter::attempt($userEmailKey, 1, function () {}, 120)) {
                $seconds = RateLimiter::availableIn($userEmailKey);

                return self::error('Too many requests. Please wait '.$seconds.' seconds before trying again.');
            }

            // Rate limit by new email address (3 requests per hour per email)
            $newEmailKey = 'email-change:email:'.md5($newEmail);
            if (! RateLimiter::attempt($newEmailKey, 3, function () {}, 3600)) {
                return self::error('This email address has received too many verification requests. Please try again later.');
            }

            // Additional rate limit by IP address (5 requests per hour)
            $ipKey = 'email-change:ip:'.client_ip(request());
            if (! RateLimiter::attempt($ipKey, 5, function () {}, 3600)) {
                return self::error('Too many requests from your IP address. Please try again later.');
            }
        }

        $user->requestEmailChange($newEmail);
        auditLog('ui.user.email_change_requested', self::auditContext($user));

        return ['toasts' => [['success', 'Verification code sent to '.$newEmail]], 'dialog' => 'verification'];
    }

    /**
     * @return Outcome
     *
     * @throws ValidationException when the code is not six characters
     */
    public function verify(User $user, mixed $code): array
    {
        if ($user->hasSsoIdentity()) {
            return self::sso();
        }

        Validator::make(['email_verification_code' => $code], [
            'email_verification_code' => ['required', 'string', 'size:6'],
        ])->validate();

        // Skip rate limiting in development mode
        if (! isDev()) {
            // Rate limit verification attempts (5 attempts per 10 minutes)
            $verifyKey = 'email-verify:user:'.$user->id;
            if (! RateLimiter::attempt($verifyKey, 5, function () {}, 600)) {
                $seconds = RateLimiter::availableIn($verifyKey);
                $minutes = ceil($seconds / 60);
                $toasts = [['error', 'Too many verification attempts. Please wait '.$minutes.' minutes before trying again.']];

                // If too many failed attempts, clear the email change request for security
                if (RateLimiter::attempts($verifyKey) >= 10) {
                    $user->clearEmailChangeRequest();
                    $toasts[] = ['error', 'Email change request cancelled due to too many failed attempts. Please start over.'];

                    return ['toasts' => $toasts, 'dialog' => 'closed'];
                }

                return ['toasts' => $toasts, 'dialog' => null];
            }
        }

        $code = (string) $code;
        if (! $user->isEmailChangeCodeValid($code)) {
            return self::error('Invalid or expired verification code.');
        }

        if (! $user->confirmEmailChange($code)) {
            return self::error('Failed to update email address.');
        }

        // Clear rate limiters on successful verification (only in production)
        if (! isDev()) {
            RateLimiter::clear('email-verify:user:'.$user->id);
        }
        auditLog('ui.user.email_changed', self::auditContext($user));

        return ['toasts' => [['success', 'Email address updated successfully.']], 'dialog' => 'closed', 'changed' => true];
    }

    /**
     * @return Outcome
     */
    public function resend(User $user): array
    {
        if ($user->hasSsoIdentity()) {
            return self::sso();
        }

        // Check if there's a pending request
        if (! $user->hasEmailChangeRequest()) {
            return self::error('No pending email change request.');
        }

        // Check if enough time has passed (at least half of the expiry time)
        $expiryMinutes = config('constants.email_change.verification_code_expiry_minutes', 10);
        $halfExpiryMinutes = $expiryMinutes / 2;
        $codeExpiry = $user->email_change_code_expires_at;
        $timeSinceCreated = $codeExpiry->subMinutes($expiryMinutes)->diffInMinutes(now());

        if ($timeSinceCreated < $halfExpiryMinutes) {
            $minutesToWait = ceil($halfExpiryMinutes - $timeSinceCreated);

            return self::error('Please wait '.$minutesToWait.' more minutes before requesting a new code.');
        }

        $pendingEmail = $user->pending_email;

        // Skip rate limiting in development mode
        if (! isDev()) {
            // Rate limit by email address
            $newEmailKey = 'email-change:email:'.md5(strtolower($pendingEmail));
            if (! RateLimiter::attempt($newEmailKey, 3, function () {}, 3600)) {
                return self::error('This email address has received too many verification requests. Please try again later.');
            }
        }

        // Generate and send new code
        $user->requestEmailChange($pendingEmail);

        return ['toasts' => [['success', 'New verification code sent to '.$pendingEmail]], 'dialog' => null];
    }

    /**
     * @return Outcome
     */
    public function cancel(User $user): array
    {
        $user->clearEmailChangeRequest();

        return ['toasts' => [['success', 'Email change request cancelled.']], 'dialog' => 'closed'];
    }

    /**
     * @return Outcome
     */
    private static function sso(): array
    {
        return ['toasts' => [['error', self::SSO_MESSAGE]], 'dialog' => 'closed', 'sso' => true];
    }

    /**
     * @return Outcome
     */
    private static function error(string $message): array
    {
        return ['toasts' => [['error', $message]], 'dialog' => null];
    }

    /**
     * @param  array<string, mixed>  $context
     * @return array<string, mixed>
     */
    public static function auditContext(User $user, array $context = []): array
    {
        return array_merge([
            'team_id' => $user->currentTeam()?->id,
            'resource' => 'user',
            'user_name' => $user->name,
        ], $context);
    }
}
