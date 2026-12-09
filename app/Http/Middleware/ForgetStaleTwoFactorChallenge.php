<?php

namespace App\Http\Middleware;

use App\Models\User;
use Closure;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Auth;
use Symfony\Component\HttpFoundation\Response;

/**
 * A session that waits at the two-factor challenge has no user yet, so a password change
 * cannot delete it with the other sessions of the user. The challenge keeps a hash of the
 * password that opened it, and ends here when that password is no longer the current one.
 */
class ForgetStaleTwoFactorChallenge
{
    public function handle(Request $request, Closure $next): Response
    {
        $session = $request->session();

        if ($session->has('login.id')) {
            $user = User::find($session->get('login.id'));

            if (! $user || ! hash_equals(self::passwordHash($user), (string) $session->get('login.password_hash'))) {
                $session->forget('login');
            }
        }

        return $next($request);
    }

    public static function passwordHash(User $user): string
    {
        return Auth::guard(config('fortify.guard'))->hashPasswordForCookie((string) $user->getAuthPassword());
    }
}
