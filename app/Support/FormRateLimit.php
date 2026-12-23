<?php

namespace App\Support;

use Illuminate\Support\Facades\RateLimiter;

/** Both interfaces count submissions against the same limit for each client IP. */
final class FormRateLimit
{
    public static function feedback(): ?string
    {
        return self::attempt('feedback', 3, 30);
    }

    public static function forcedPasswordReset(): ?string
    {
        return self::attempt('forced-password-reset', 10, 60);
    }

    private static function attempt(string $form, int $attempts, int $seconds): ?string
    {
        $key = 'form:'.$form.':'.client_ip(request());
        if (RateLimiter::tooManyAttempts($key, $attempts)) {
            return 'Too many requests. Please try again in '.RateLimiter::availableIn($key).' seconds.';
        }

        RateLimiter::hit($key, $seconds);

        return null;
    }
}
