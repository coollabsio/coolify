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

    /** Request attribute of a page without a Route::ui() route that has both versions (Fortify views). */
    public const HAS_TWO_STACKS_ATTRIBUTE = 'ui_stack.two_stacks';

    /**
     * Names of the GET routes without Route::ui() that have a Svelte version: the Fortify views of
     * FortifyServiceProvider::authView() and Controller::verify().
     */
    private const AUTH_PAGE_ROUTES = ['login', 'register', 'password.request', 'password.reset', 'two-factor.login', 'password.confirm', 'verify.email'];

    public static function for(Request $request, Route $route): string
    {
        return self::forRequest($request, $route->getAction('ui')['default'] ?? self::LIVEWIRE);
    }

    /**
     * The stack of a page without a Route::ui() route, for example a Fortify view: ?ui=, then an
     * Inertia visit (Svelte), then config('ui.stack'), then $default.
     */
    public static function forRequest(Request $request, string $default = self::LIVEWIRE): string
    {
        $chosen = self::chosen($request);
        if ($chosen !== null) {
            return $chosen;
        }

        $forced = config('ui.stack');
        if (in_array($forced, [self::LIVEWIRE, self::SVELTE], true)) {
            return $forced;
        }

        return $default;
    }

    /**
     * The stack that this request chose: ?ui=livewire or ?ui=svelte, else Svelte for an Inertia visit.
     * Only a Svelte page sends Inertia visits, so a link on a Svelte page opens the Svelte version.
     * Nothing is stored, so a full page load without ?ui= uses the default again.
     */
    private static function chosen(Request $request): ?string
    {
        $override = $request->query('ui');
        if (in_array($override, [self::LIVEWIRE, self::SVELTE], true)) {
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
     * resources/js/inertia/lib/shell.svelte.ts.
     */
    public static function keepSvelte(Request $request, string $url): string
    {
        $target = Request::create($url);
        if ($target->getHost() !== $request->getHost() || $target->query->has('ui')) {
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
