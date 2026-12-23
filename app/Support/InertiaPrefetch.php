<?php

namespace App\Support;

use Illuminate\Http\Request;
use Inertia\Inertia;
use Symfony\Component\HttpFoundation\Response;

/**
 * Hover prefetch of the Svelte UI (`Purpose: prefetch`). The browser caches the response and shows it
 * only if the user clicks the link, so a prefetch must not change state that a real visit would change.
 */
final class InertiaPrefetch
{
    public static function requested(Request $request): bool
    {
        return $request->header('Purpose') === 'prefetch';
    }

    /**
     * Instead of the page: when the user clicks the link, the browser loads the Svelte page in full,
     * as a real visit that can change state. `?ui=svelte` only when a full load without it would not open Svelte.
     */
    public static function loadInFull(Request $request): Response
    {
        return Inertia::location(UiStack::preferred($request) === UiStack::SVELTE
            ? $request->fullUrl()
            : $request->fullUrlWithQuery(['ui' => UiStack::SVELTE]));
    }
}
