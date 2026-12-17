<?php

namespace App\Actions\PrivateKey;

use App\Models\PrivateKey;
use Illuminate\Support\Facades\RateLimiter;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Reveal key" of the private key editor: the stored private key, once, after a password confirmation, with an audit
 * log entry. Livewire\Security\PrivateKey\Show and Web\Security\PrivateKeyController authorize `update` first and send
 * the key only as the answer of this request, never as page state.
 */
class RevealPrivateKey
{
    use AsAction;

    /** Reveal attempts per user and minute, so a session cannot guess the password without limit. */
    public const ATTEMPTS_PER_MINUTE = 5;

    /**
     * @param  callable(mixed): bool  $confirmPassword  verifyPasswordConfirmation() of the caller (it records the password error)
     * @return array{key: string|null, error: string|null} the key, or the text of the error toast
     */
    public function handle(PrivateKey $privateKey, mixed $password, callable $confirmPassword): array
    {
        $rateLimitKey = 'private-key-reveal:'.auth()->id();
        if (RateLimiter::tooManyAttempts($rateLimitKey, self::ATTEMPTS_PER_MINUTE)) {
            return ['key' => null, 'error' => 'Too many attempts. Try again in '.RateLimiter::availableIn($rateLimitKey).' seconds.'];
        }
        RateLimiter::hit($rateLimitKey);

        $auditContext = [
            'team_id' => $privateKey->team_id,
            'private_key_uuid' => $privateKey->uuid,
            'private_key_name' => $privateKey->name,
        ];

        if (! $confirmPassword($password)) {
            auditLog('ui.private_key.reveal_failed', $auditContext, 'warning');

            return ['key' => null, 'error' => 'The provided password is incorrect.'];
        }

        auditLog('ui.private_key.revealed', $auditContext);

        return ['key' => $privateKey->private_key, 'error' => null];
    }
}
