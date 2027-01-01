<?php

namespace App\Exceptions;

use App\Providers\RouteServiceProvider;
use App\Support\UiStack;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Auth\AuthenticationException;
use Illuminate\Foundation\Exceptions\Handler as ExceptionHandler;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Session\TokenMismatchException;
use Inertia\Inertia;
use Psr\Log\LogLevel;
use Stevebauman\Purify\Facades\Purify;
use Symfony\Component\HttpFoundation\Response;
use Throwable;

class Handler extends ExceptionHandler
{
    /**
     * A list of exception types with their corresponding custom log levels.
     *
     * @var array<class-string<Throwable>, LogLevel::*>
     */
    protected $levels = [
        //
    ];

    /**
     * A list of the exception types that are not reported.
     *
     * @var array<int, class-string<Throwable>>
     */
    protected $dontReport = [
        ProcessException::class,
        NonReportableException::class,
        DeploymentException::class,
        DatabaseStartException::class,
    ];

    /**
     * A list of the inputs that are never flashed to the session on validation exceptions.
     *
     * @var array<int, string>
     */
    protected $dontFlash = [
        'current_password',
        'password',
        'password_confirmation',
    ];

    protected function unauthenticated($request, AuthenticationException $exception)
    {
        if ($request->is('api/*') || $request->expectsJson() || $this->shouldReturnJson($request, $exception)) {
            if ($request->is('api/*')) {
                auditLog('api.auth.unauthenticated', [
                    'reason' => $exception->getMessage(),
                    'guards' => $exception->guards(),
                ], 'warning');
            }

            return response()->json(['message' => $exception->getMessage()], 401);
        }

        return redirect()->guest($exception->redirectTo($request) ?? route('login'));
    }

    /**
     * Render an exception into an HTTP response.
     */
    public function render($request, Throwable $e)
    {
        // A duplicate login or 2FA submission carries a stale token on an already authenticated session, see https://github.com/coollabsio/coolify/issues/10670
        if ($e instanceof TokenMismatchException && $request->routeIs('login.store', 'two-factor.login.store') && $request->user()) {
            return redirect()->intended(RouteServiceProvider::HOME);
        }

        // Handle authorization exceptions for API routes. Exceptions carrying
        // an explicit status (e.g. denyAsNotFound) keep it via parent::render.
        if ($e instanceof AuthorizationException && ! $e->hasStatus()) {
            if ($request->is('api/*') || $request->expectsJson()) {
                if ($request->is('api/*')) {
                    auditLog('api.auth.policy_denied', [
                        'reason' => $e->getMessage(),
                        'route' => $request->route()?->getName() ?? $request->path(),
                    ], 'warning');
                }

                // Get the custom message from the policy if available
                $message = $e->getMessage();

                // Clean up the message for API responses (remove HTML tags if present)
                $message = strip_tags(str_replace('<br/>', ' ', $message));

                // If no custom message, use a default one
                if (empty($message) || $message === 'This action is unauthorized.') {
                    $message = 'You are not authorized to perform this action.';
                }

                return response()->json([
                    'message' => $message,
                    'error' => 'Unauthorized',
                ], 403);
            }
        }

        return $this->svelteErrorPage($request, $e, parent::render($request, $e));
    }

    /** The statuses that have an error page (resources/views/errors and pages/Error.svelte). */
    private const ERROR_PAGE_STATUSES = [400, 401, 402, 403, 404, 419, 429, 500, 503];

    /**
     * The Svelte UI shows its errors with pages/Error.svelte, the Svelte version of the Blade error page: after an
     * Inertia visit, where Inertia would otherwise show the Blade page in a modal over the old page, and on a full
     * page load that uses the Svelte UI (UiStack: ?ui=svelte, or the new interface in Appearance). A Livewire update
     * of a classic page keeps the Blade page.
     * In debug mode a server error (500) keeps the HTML of the exception page, which shows the stack trace.
     */
    private function svelteErrorPage(Request $request, Throwable $e, Response $response): Response
    {
        $status = $response->getStatusCode();
        if (UiStack::forRequest($request) !== UiStack::SVELTE
            || $request->is('api/*')
            || $request->hasHeader('X-Livewire')
            || $response->headers->has('X-Inertia')
            || $response instanceof JsonResponse
            || ! in_array($status, self::ERROR_PAGE_STATUSES, true)
            || ($status === 500 && config('app.debug'))) {
            return $response;
        }

        // The message that errors/400.blade.php and errors/500.blade.php show.
        $message = in_array($status, [400, 500], true) && $e->getMessage() !== '' ? $e->getMessage() : null;

        // The error can come before HandleInertiaRequests, which sets the root view of a full page load.
        Inertia::setRootView('inertia');

        return Inertia::render('Error', [
            'title' => 'Coolify',
            'status' => $status,
            'message' => $status === 500 && $message !== null ? Purify::clean($message) : $message,
            'contactUrl' => config('constants.urls.contact'),
            'previousUrl' => url()->previous(),
            'dashboardUrl' => route('dashboard'),
        ])->toResponse($request)->setStatusCode($status);
    }
}
