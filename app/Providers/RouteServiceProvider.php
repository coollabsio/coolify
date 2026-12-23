<?php

namespace App\Providers;

use App\Http\Controllers\ReiconSpriteController;
use App\Http\Controllers\Web\UiPageController;
use App\Support\UiStack;
use Illuminate\Cache\RateLimiting\Limit;
use Illuminate\Foundation\Support\Providers\RouteServiceProvider as ServiceProvider;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Facades\Route;
use Livewire\Component;

class RouteServiceProvider extends ServiceProvider
{
    /**
     * The path to the "home" route for your application.
     *
     * Typically, users are redirected here after authentication.
     *
     * @var string
     */
    public const HOME = '/';

    /**
     * Define your route model bindings, pattern filters, and other route configuration.
     */
    public function boot(): void
    {
        $this->configureRateLimiting();
        $this->registerUiRouteMacro();

        $this->routes(function () {
            Route::middleware('api')
                ->prefix('api')
                ->group(base_path('routes/api.php'));

            Route::prefix('webhooks')
                ->group(base_path('routes/webhooks.php'));

            // Outside the web group: the icon sprite needs no session, and the redirects of
            // that group (password reset, onboarding, two-factor) would break every icon.
            Route::get('/reicons.svg', ReiconSpriteController::class)->name('reicons');

            Route::middleware('web')
                ->group(base_path('routes/web.php'));
        });
    }

    /**
     * Route::ui('/storages', Livewire\Storage\Index::class, [StorageController::class, 'index'])
     * registers a GET page with a Livewire and a Svelte (Inertia) version. UiStack chooses one per request.
     *
     * @param  class-string<Component>  $livewire
     * @param  array{0: class-string, 1: string}  $inertia
     * @param  'livewire'|'svelte'  $default
     */
    protected function registerUiRouteMacro(): void
    {
        Route::macro('ui', function (string $uri, string $livewire, array $inertia, string $default = UiStack::LIVEWIRE) {
            return Route::get($uri, [
                'uses' => UiPageController::class.'@__invoke',
                'ui' => ['livewire' => $livewire, 'inertia' => $inertia, 'default' => $default],
            ]);
        });
    }

    /**
     * Configure the rate limiters for the application.
     */
    protected function configureRateLimiting(): void
    {
        RateLimiter::for('api', function (Request $request) {
            if ($request->path() === 'api/health') {
                return Limit::perMinute(1000)->by($request->user()?->id ?: client_ip($request));
            }

            return Limit::perMinute((int) config('api.rate_limit'))->by($request->user()?->id ?: client_ip($request));
        });

        RateLimiter::for('terminal-api-exec', function (Request $request) {
            $token = $request->user()?->currentAccessToken();
            $teamId = data_get($token, 'team_id', 'unknown');
            $tokenId = $token?->getKey() ?: $request->user()?->id ?: $request->ip();

            return Limit::perMinute(30)
                ->by("terminal-api-exec:team:{$teamId}:token:{$tokenId}")
                ->response(fn (Request $request, array $headers) => response()->json([
                    'message' => 'Too many terminal command requests. Please retry in '.($headers['Retry-After'] ?? 60).' seconds.',
                    'retry_after' => (int) ($headers['Retry-After'] ?? 60),
                ], 429, $headers));
        });
        RateLimiter::for('5', function (Request $request) {
            return Limit::perMinute(5)->by($request->user()?->id ?: client_ip($request));
        });

        RateLimiter::for('trusted-publisher', function (Request $request) {
            return Limit::perMinute(30)->by('trusted-publisher:'.client_ip($request));
        });

        RateLimiter::for('feedback', function (Request $request) {
            return Limit::perMinute(3)->by($request->user()?->id ?: client_ip($request));
        });

        RateLimiter::for('login', function (Request $request) {
            $email = $request->input('email');
            $emailIdentity = normalize_email_identity(is_string($email) ? $email : null);
            $limits = [Limit::perMinute(5)->by((is_string($email) ? $email : '').'|'.client_ip($request))];
            if ($emailIdentity !== null) {
                $limits[] = Limit::perMinute(5)->by('login:email-identity:'.sha1($emailIdentity));
            }

            return $limits;
        });

        RateLimiter::for('two-factor', function (Request $request) {
            return Limit::perMinute(5)->by($request->session()->get('login.id'));
        });

        RateLimiter::for('passkeys', function (Request $request) {
            return Limit::perMinute(30)->by('passkeys:'.client_ip($request));
        });

        RateLimiter::for('forgot-password', function (Request $request) {
            $limits = [
                Limit::perMinutes(10, 3)->by('forgot-password:ip:'.sha1(client_ip($request))),
            ];

            $emailIdentity = normalize_email_identity($request->input('email'));
            if ($emailIdentity !== null) {
                $limits[] = Limit::perHour(3)->by('forgot-password:email-identity:'.sha1($emailIdentity));
            }

            return $limits;
        });

        RateLimiter::for('magic-link', function (Request $request) {
            return Limit::perMinute(5)->by(hash('sha256', (string) $request->input('token').'|'.client_ip($request)));
        });

        RateLimiter::for('force-password-reset', function (Request $request) {
            return Limit::perMinute(15)->by($request->user()->id);
        });
    }
}
