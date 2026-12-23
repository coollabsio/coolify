<?php

namespace App\Http\Controllers\Web\Account;

use App\Http\Controllers\Controller;
use App\Models\Team;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of "Two-factor authentication required" (Livewire\TwoFactorRequired). The forms
 * post natively to the Fortify routes and to two-factor.required.switch-team, like the Blade view.
 */
class TwoFactorRequiredController extends Controller
{
    public function show(Request $request): Response|RedirectResponse
    {
        $user = $request->user();
        if (filled($user->two_factor_confirmed_at) && session('status') !== 'two-factor-authentication-confirmed') {
            return redirect()->route('dashboard');
        }

        $confirmed = filled($user->two_factor_confirmed_at);
        $settingUp = ! $confirmed && (session('status') === 'two-factor-authentication-enabled' || $user->two_factor_secret);

        return Inertia::render('Account/TwoFactorRequired', [
            'teamName' => data_get(session('currentTeam'), 'name'),
            'recoveryCodes' => $confirmed ? $user->recoveryCodes() : null,
            'setup' => $settingUp ? [
                'qrCodeSvg' => $user->twoFactorQrCodeSvg(),
                'secret' => decrypt($user->two_factor_secret),
                'url' => $user->twoFactorQrCodeUrl(),
            ] : null,
            // Livewire views read the Fortify error from the session bag, not from $errors.
            'codeError' => session('errors')?->getBag('confirmTwoFactorAuthentication')->first('code') ?: null,
            'teamsWithoutTwoFactor' => $confirmed ? [] : $user->teams()->where('is_two_factor_required', false)->get()
                ->map(fn (Team $team): array => ['id' => $team->id, 'name' => $team->name])
                ->values(),
            'urls' => [
                'dashboard' => route('dashboard', absolute: false),
                'switchTeam' => route('two-factor.required.switch-team', absolute: false),
            ],
        ]);
    }
}
