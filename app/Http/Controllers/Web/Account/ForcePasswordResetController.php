<?php

namespace App\Http\Controllers\Web\Account;

use App\Actions\User\CompleteForcedPasswordReset;
use App\Http\Controllers\Controller;
use App\Livewire\ForcePasswordReset;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\Rules\Password;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of "Set a new password" (Livewire\ForcePasswordReset).
 */
class ForcePasswordResetController extends Controller
{
    public function show(): Response|RedirectResponse
    {
        if (auth()->user()->force_password_reset === false) {
            return redirect()->route('dashboard');
        }

        return Inertia::render('Account/ForcePasswordReset', [
            'email' => auth()->user()->email,
            'url' => route('auth.force-password-reset.store', absolute: false),
        ]);
    }

    /**
     * Livewire: ForcePasswordReset::submit(). Its rate limit (10 per minute) uses the key of the Livewire
     * component, so both versions share it. Every failure, also a validation error, is an error toast.
     */
    public function store(Request $request): Response|RedirectResponse
    {
        $user = $request->user();
        if ($user->force_password_reset === false) {
            return redirect()->route('dashboard');
        }

        $key = 'livewire-rate-limiter:'.sha1(ForcePasswordReset::class.'|submit|'.$request->ip());
        if (RateLimiter::tooManyAttempts($key, 10)) {
            return $this->failed($request, 'Too many requests. Please try again in '.RateLimiter::availableIn($key).' seconds.');
        }
        RateLimiter::hit($key, 60);

        $validator = Validator::make([
            'email' => $user->email,
            'password' => $request->input('password'),
            'password_confirmation' => $request->input('password_confirmation'),
        ], [
            'email' => ['required', 'email'],
            'password' => ['required', 'string', Password::defaults(), 'confirmed'],
        ]);
        if ($validator->fails()) {
            return $this->failed($request, $validator->errors()->first().$this->moreErrors($validator->errors()->count()));
        }

        CompleteForcedPasswordReset::run($user, (string) $request->input('password'));

        return redirect()->route('dashboard');
    }

    /**
     * ValidationException::summarize(): "(and 1 more error)" as the Livewire toast shows it.
     */
    private function moreErrors(int $count): string
    {
        if ($count <= 1) {
            return '';
        }
        $more = $count - 1;

        return ' (and '.$more.' more '.($more === 1 ? 'error' : 'errors').')';
    }

    /**
     * The page again (not a redirect back) with the error toast that the Livewire 'error' event shows.
     */
    private function failed(Request $request, string $message): Response|RedirectResponse
    {
        Inertia::flash('toast', ['type' => 'error', 'title' => 'Error', 'description' => e($message)]);
        Inertia::resolveUrlUsing(fn (): string => route('auth.force-password-reset', absolute: false).($request->query('ui') ? '?ui='.$request->query('ui') : ''));

        return $this->show();
    }
}
