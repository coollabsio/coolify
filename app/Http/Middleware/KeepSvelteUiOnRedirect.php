<?php

namespace App\Http\Middleware;

use App\Support\UiStack;
use Closure;
use Illuminate\Http\Request;
use Symfony\Component\HttpFoundation\RedirectResponse;
use Symfony\Component\HttpFoundation\Response;

/**
 * Keeps the Svelte UI after a redirect that answers a native form post or a full page load from it: the Fortify
 * forms (login, logout, register, password reset, two-factor challenge, failed validation) and the redirects of
 * `auth` and DecideWhatToDoWithUser. keepSvelteUiOnForms() in resources/js/inertia/lib/shell.svelte.ts adds
 * `?ui=svelte` to the action of each form that the browser posts. UiStack::keepSvelte() adds it only to a page of
 * this host that has a Svelte version. First in the web group, so it sees the redirects of all other middleware.
 * An Inertia visit follows redirects itself and keeps Svelte without it.
 */
class KeepSvelteUiOnRedirect
{
    /**
     * @param  Closure(Request): (Response)  $next
     */
    public function handle(Request $request, Closure $next): Response
    {
        $response = $next($request);

        if ($response instanceof RedirectResponse && $request->query('ui') === UiStack::SVELTE && ! $request->header('X-Inertia')) {
            $response->setTargetUrl(UiStack::keepSvelte($request, $response->getTargetUrl()));
        }

        return $response;
    }
}
