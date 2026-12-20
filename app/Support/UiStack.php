<?php

namespace App\Support;

use Illuminate\Http\Request;
use Illuminate\Routing\Route;
use Illuminate\Support\Facades\Route as RouteFacade;

/**
 * Chooses between the Livewire and the Svelte (Inertia) version of a page that Route::ui() registered.
 */
final class UiStack
{
    public const LIVEWIRE = 'livewire';

    public const SVELTE = 'svelte';

    /**
     * The cookie that keeps the interface that the user picked in Appearance (POST /profile/appearance/interface):
     * "livewire" (Classic) or "svelte" (New, alpha). The server reads it on each full page load.
     */
    public const COOKIE = 'coolify_ui_stack';

    /** Lifetime of COOKIE in minutes (one year). */
    public const COOKIE_MINUTES = 60 * 24 * 365;

    /** Request attribute of a page without a Route::ui() route that has both versions (Fortify views). */
    public const HAS_TWO_STACKS_ATTRIBUTE = 'ui_stack.two_stacks';

    /**
     * Names of the GET routes without Route::ui() that have a Svelte version: the Fortify views of
     * FortifyServiceProvider::authView(), Controller::verify(), and the invitation pages of Controller::invitationPage().
     */
    private const AUTH_PAGE_ROUTES = ['login', 'register', 'password.request', 'password.reset', 'two-factor.login', 'password.confirm', 'verify.email', 'auth.link', 'team.invitation.show'];

    public static function for(Request $request, Route $route): string
    {
        return self::forRequest($request, $route->getAction('ui')['default'] ?? self::LIVEWIRE);
    }

    /**
     * The stack of a page without a Route::ui() route, for example a Fortify view: ?ui=, then an
     * Inertia visit (Svelte), then the choice in Appearance (COOKIE), then config('ui.stack'), then $default.
     */
    public static function forRequest(Request $request, string $default = self::LIVEWIRE): string
    {
        return self::chosen($request) ?? self::preferred($request) ?? $default;
    }

    /**
     * The stack of a full page load without ?ui=: the interface that the user picked in Appearance (COOKIE), else
     * config('ui.stack'). Null when neither is set, so each page uses the default of its route.
     */
    public static function preferred(Request $request): ?string
    {
        foreach ([$request->cookie(self::COOKIE), config('ui.stack')] as $stack) {
            if (self::isStack($stack)) {
                return $stack;
            }
        }

        return null;
    }

    public static function isStack(mixed $value): bool
    {
        return in_array($value, [self::LIVEWIRE, self::SVELTE], true);
    }

    /**
     * The stack that this request chose: ?ui=livewire or ?ui=svelte, else Svelte for an Inertia visit.
     * Only a Svelte page sends Inertia visits, so a link on a Svelte page opens the Svelte version.
     * It holds for this request only: a full page load without ?ui= uses preferred() again.
     */
    private static function chosen(Request $request): ?string
    {
        $override = $request->query('ui');
        if (self::isStack($override)) {
            return $override;
        }

        return $request->header('X-Inertia') ? self::SVELTE : null;
    }

    /**
     * URI patterns (for example "/storages" or "/project/{project_uuid}") of the pages that
     * this request shows with Svelte. Livewire pages use them to leave wire:navigate for a full load.
     *
     * @return list<string>
     */
    public static function svelteUris(Request $request): array
    {
        $uris = [];
        foreach (RouteFacade::getRoutes()->getRoutes() as $route) {
            if ($route->getAction('ui') !== null && self::for($request, $route) === self::SVELTE && self::hasSvelteVersion($route)) {
                $uris[] = '/'.ltrim($route->uri(), '/');
            }
        }

        return $uris;
    }

    /**
     * The URL of a full page load that a Svelte page asks for (X-Inertia-Location), or of a redirect after a native
     * form post or a full load from the Svelte UI: with `?ui=svelte` when the page has a Svelte version, because a full load without it uses the default stack. Same rule as keepSvelteUi() in
     * resources/js/inertia/lib/shell.svelte.ts. A user who picked the new interface in Appearance needs no `?ui=`.
     */
    public static function keepSvelte(Request $request, string $url): string
    {
        $target = Request::create($url);
        if ($target->getHost() !== $request->getHost() || $target->query->has('ui') || self::preferred($request) === self::SVELTE) {
            return $url;
        }
        try {
            $route = RouteFacade::getRoutes()->match($target);
        } catch (\Throwable) {
            return $url;
        }
        $hasSvelteVersion = $route->getAction('ui') === null
            ? in_array($route->getName(), self::AUTH_PAGE_ROUTES, true)
            : self::hasSvelteVersion($route);
        if (! $hasSvelteVersion) {
            return $url;
        }

        [$path, $fragment] = array_pad(explode('#', $url, 2), 2, null);

        return $path.(str_contains($path, '?') ? '&' : '?').'ui='.self::SVELTE.($fragment === null ? '' : '#'.$fragment);
    }

    /**
     * A page controller can serve only some of its routes in Svelte (the resource configuration sections): a static
     * hasSvelteVersion(Route) on the controller says which. Links to the others load in full.
     */
    private static function hasSvelteVersion(Route $route): bool
    {
        $controller = $route->getAction('ui')['inertia'][0] ?? null;

        return ! (is_string($controller) && method_exists($controller, 'hasSvelteVersion')) || $controller::hasSvelteVersion($route);
    }
}
