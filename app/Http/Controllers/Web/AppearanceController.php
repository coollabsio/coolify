<?php

namespace App\Http\Controllers\Web;

use App\Http\Controllers\Controller;
use App\Support\UiStack;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Validation\Rule;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the Appearance page (Livewire\Profile\Appearance). The theme settings live in the
 * browser (localStorage). The interface (Classic or New) lives in a cookie, because the server picks the stack of each
 * full page load (UiStack::preferred()). Like the Livewire component, any logged-in user can open it.
 */
class AppearanceController extends Controller
{
    public function show(Request $request): Response
    {
        return Inertia::render('Profile/Appearance', [
            'title' => 'Appearance | Coolify',
            'interface' => UiStack::preferred($request) ?? UiStack::LIVEWIRE,
            'interfaceUrl' => route('profile.appearance.interface', absolute: false),
        ]);
    }

    /**
     * Saves the interface that both Appearance pages send. The page then loads itself in full, in the new stack.
     */
    public function updateInterface(Request $request): JsonResponse
    {
        $validated = $request->validate([
            'interface' => ['required', 'string', Rule::in([UiStack::LIVEWIRE, UiStack::SVELTE])],
        ]);

        return response()->json([
            'interface' => $validated['interface'],
            'redirect' => route('profile.appearance', absolute: false),
        ])->withCookie(cookie(
            UiStack::COOKIE,
            $validated['interface'],
            UiStack::COOKIE_MINUTES,
            '/',
            null,
            $request->isSecure(),
            true,
            false,
            'lax',
        ));
    }
}
