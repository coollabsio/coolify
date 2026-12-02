<?php

namespace App\Http\Controllers\Webhook\Concerns;

use App\Models\Application;
use App\Rules\ManualWebhookSecret;
use Illuminate\Contracts\Cache\Repository;
use Illuminate\Http\Request;
use Illuminate\Http\Response;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\RateLimiter;

/**
 * Throttles guesses of short manual webhook secrets.
 *
 * Failures are counted per provider, client address and application. The lockout
 * is checked before the secret of the application is compared: a locked
 * application is not compared, so a 429 does not tell a guesser whether its
 * guess was right, and the guess rate stays at MANUAL_WEBHOOK_MAX_FAILURES per
 * window. The key does not depend on the branch or action in the payload, so a
 * guesser cannot get a new bucket by changing them.
 *
 * Only secrets shorter than ManualWebhookSecret::UNTHROTTLED_MIN_LENGTH are
 * throttled. On self-hosted instances every delivery reaches PHP from the proxy
 * address, so a locked application also refuses valid deliveries until the
 * window ends. Long secrets (the generated default) cannot be guessed, so they
 * are never locked and nobody can block their deliveries.
 *
 * In one failure window, only distinct failed attempts are counted. An attempt
 * is identified by what the secret check depends on: the GitLab token, or the
 * pair (payload, signature) for HMAC providers. The check result for a repeated
 * attempt is already known, so a repeat does not test a new secret. A
 * misconfigured hook that sends the same wrong token, or a redelivery of the
 * same signed payload, therefore counts once, while every new guess still
 * counts. Attempts are stored only as keyed hashes, never as raw values.
 */
trait ThrottlesManualWebhookFailures
{
    protected const int MANUAL_WEBHOOK_MAX_FAILURES = 30;

    protected const int MANUAL_WEBHOOK_FAILURE_DECAY_SECONDS = 60;

    protected const string MANUAL_WEBHOOK_LOCKED_MARKER = 'manual_webhook_locked_failure_key';

    protected const string MANUAL_WEBHOOK_FAILED_MARKER = 'manual_webhook_failed_failure_key';

    /**
     * The failure bucket of an application, or null when its secret is long
     * enough to need no throttling.
     */
    protected function manualWebhookFailureKey(Request $request, string $provider, Application $application, string $secret): ?string
    {
        if (mb_strlen($secret) >= ManualWebhookSecret::UNTHROTTLED_MIN_LENGTH) {
            return null;
        }

        return "manual-webhook-failures:{$provider}:".$this->manualWebhookFailureClientAddress($request).':'.$application->uuid;
    }

    /**
     * The connection address of the client. X-Forwarded-For is ignored, since
     * any client can set it and rotate it to get a new bucket. On cloud, a
     * valid CF-Connecting-IP is used.
     */
    protected function manualWebhookFailureClientAddress(Request $request): string
    {
        $cloudflareIp = $request->header('CF-Connecting-IP');

        if (isCloud() && is_string($cloudflareIp) && filter_var($cloudflareIp, FILTER_VALIDATE_IP) !== false) {
            return $cloudflareIp;
        }

        return (string) $request->server('REMOTE_ADDR');
    }

    /**
     * Attempt identity for a static token, such as the GitLab X-Gitlab-Token.
     */
    protected function manualWebhookTokenAttempt(string $token): string
    {
        return 'token:'.$token;
    }

    /**
     * Attempt identity for an HMAC signature. The signature depends on the raw
     * payload, so the same signature for another payload is a new attempt.
     */
    protected function manualWebhookSignedPayloadAttempt(Request $request, string $signature): string
    {
        return 'hmac:'.hash('sha256', $request->getContent()).':'.$signature;
    }

    /**
     * @phpstan-assert-if-true string $failureKey
     */
    protected function hasTooManyManualWebhookFailures(?string $failureKey): bool
    {
        return $failureKey !== null && RateLimiter::tooManyAttempts($failureKey, self::MANUAL_WEBHOOK_MAX_FAILURES);
    }

    /**
     * Internal payload for a locked application. manualWebhookResponse() turns
     * it into a 429 when no other application authorized the delivery.
     *
     * @return array<string, string>
     */
    protected function lockedManualWebhookPayload(string $failureKey): array
    {
        return [self::MANUAL_WEBHOOK_LOCKED_MARKER => $failureKey];
    }

    /**
     * Internal payload for a failed secret check. manualWebhookResponse()
     * counts it when no other application authorized the delivery. The key is
     * null for a long secret, which is not counted.
     *
     * @return array<string, ?string>
     */
    protected function failedManualWebhookPayload(?string $failureKey): array
    {
        return [self::MANUAL_WEBHOOK_FAILED_MARKER => $failureKey];
    }

    protected function tooManyManualWebhookFailuresResponse(string $failureKey): Response
    {
        $retryAfter = RateLimiter::availableIn($failureKey);

        return response([
            'status' => 'failed',
            'message' => 'Too many failed webhook authentication attempts. Try again later.',
        ], 429)->header('Retry-After', (string) max($retryAfter, 1));
    }

    /**
     * Count a failed attempt, unless the same attempt was already counted in
     * the current failure window.
     *
     * The rate limiter counter stays the source of truth. The set of seen
     * attempts only suppresses repeats. It is reset when a new window starts
     * and holds at most MANUAL_WEBHOOK_MAX_FAILURES entries, because the scope
     * is locked when the counter reaches that value. A lost update of the set
     * (concurrent requests) can only count a repeat again, never skip a new
     * attempt.
     */
    protected function recordManualWebhookFailure(string $failureKey, string $attempt): void
    {
        $store = $this->manualWebhookFailureStore();
        $seenKey = $failureKey.':seen';
        $marker = hash_hmac('sha256', 'manual-webhook-failure:'.$attempt, (string) config('app.key'));

        $seen = RateLimiter::attempts($failureKey) > 0 ? $store->get($seenKey) : null;
        $seen = is_array($seen) ? $seen : [];

        if (in_array($marker, $seen, true)) {
            return;
        }

        RateLimiter::hit($failureKey, self::MANUAL_WEBHOOK_FAILURE_DECAY_SECONDS);

        if (count($seen) < self::MANUAL_WEBHOOK_MAX_FAILURES) {
            $seen[] = $marker;
            $store->put($seenKey, $seen, self::MANUAL_WEBHOOK_FAILURE_DECAY_SECONDS);
        }
    }

    /**
     * The cache store of the rate limiter, so the seen attempts live next to
     * the counter.
     */
    protected function manualWebhookFailureStore(): Repository
    {
        return Cache::store(config('cache.limiter'));
    }
}
