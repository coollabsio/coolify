<?php

namespace App\Http\Controllers;

use App\Exceptions\OauthLoginException;
use App\Models\OauthSetting;
use App\Services\Auth\OauthLoginService;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Log;
use Laravel\Socialite\Two\InvalidStateException;
use Symfony\Component\HttpKernel\Exception\HttpException;

class OauthController extends Controller
{
    public function redirect(string $provider)
    {
        $oauthSetting = $this->enabledProvider($provider);
        $socialiteProvider = get_socialite_provider($oauthSetting->provider);

        return $socialiteProvider->redirect();
    }

    public function callback(string $provider, OauthLoginService $oauthLoginService)
    {
        try {
            $oauthSetting = $this->enabledProvider($provider);
            $this->rejectStateOfAnotherAttempt();
            $oauthUser = get_socialite_provider($oauthSetting->provider)->user();
            $user = $oauthLoginService->login($oauthSetting->provider, $oauthUser, $oauthSetting);

            if ($oauthLoginService->requiresTwoFactorChallenge($user)) {
                return redirect()->route('two-factor.login');
            }

            return redirect('/');
        } catch (\Exception $e) {
            $this->logCallbackFailure($provider, $e);

            $errorCode = match (true) {
                $e instanceof OauthLoginException => $e->userMessageKey,
                $e instanceof HttpException => 'auth.failed.oauth',
                default => 'auth.failed.callback',
            };

            return redirect()->route('login')->withErrors([__($errorCode)]);
        }
    }

    private function logCallbackFailure(string $provider, \Throwable $exception): void
    {
        auditLog('auth.oauth.callback_failed', [
            'provider' => $provider,
            'exception_class' => $exception::class,
            'reason' => $exception instanceof HttpException ? 'access_denied' : 'callback_error',
        ], 'warning');

        if (! $this->shouldLogCallbackFailure($exception)) {
            return;
        }

        Log::error('OAuth callback failed.', [
            'provider' => $provider,
            'exception_class' => $exception::class,
            'exception_message' => $exception->getMessage(),
            'request_error' => request()->query('error'),
            'request_error_description' => request()->query('error_description'),
            'has_code' => request()->query->has('code'),
            'has_state' => request()->query->has('state'),
            'ip' => client_ip(request()),
            'exception' => $exception,
        ]);
    }

    /**
     * Anyone can call the callback, so like the audit event, the log entry with its stack trace
     * is written once per source IP and exception class each minute.
     */
    private function shouldLogCallbackFailure(\Throwable $exception): bool
    {
        try {
            $fingerprint = hash('sha256', json_encode([client_ip(request()), $exception::class]));

            return Cache::add("oauth-callback-failure-logged:{$fingerprint}", true, 60);
        } catch (\Throwable) {
            return true;
        }
    }

    /**
     * Socialite keeps one state per session and removes it before it compares it. So a callback
     * from an older tab also removes the state of the newest attempt. Refuse such a callback
     * here, before Socialite can remove the state.
     */
    private function rejectStateOfAnotherAttempt(): void
    {
        $expected = request()->session()->get('state');
        $given = request()->input('state');

        if (is_string($expected) && $expected !== '' && (! is_string($given) || ! hash_equals($expected, $given))) {
            throw new InvalidStateException;
        }
    }

    private function enabledProvider(string $provider): OauthSetting
    {
        $oauthSetting = OauthSetting::where('provider', $provider)->first();
        if (! $oauthSetting || ! $oauthSetting->enabled || ! $oauthSetting->couldBeEnabled()) {
            throw new HttpException(403, 'OAuth provider is not enabled');
        }

        return $oauthSetting;
    }
}
