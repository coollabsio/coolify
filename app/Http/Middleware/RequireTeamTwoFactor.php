<?php

namespace App\Http\Middleware;

use App\Models\Team;
use App\Models\User;
use Closure;
use Illuminate\Http\Request;
use Symfony\Component\HttpFoundation\Response;

class RequireTeamTwoFactor
{
    public const MESSAGE = 'Your team requires two-factor authentication. Configure it to continue.';

    /**
     * Send users without confirmed 2FA to the setup page while their current team requires it.
     * Their other teams that require it stay closed too: a request can name a record of a team that is not open.
     *
     * @param  Closure(Request): (Response)  $next
     */
    public function handle(Request $request, Closure $next): Response
    {
        $user = $request->user();
        if (! $user || in_array($request->path(), allowedPathsForTwoFactorSetup(), true)) {
            return $next($request);
        }
        if (! self::blocks($user, [data_get(session('currentTeam'), 'id')])) {
            self::refreshTeams($user);
            try {
                return $next($request);
            } finally {
                $user->unsetRelation('teams');
            }
        }

        if ($request->expectsJson() || $request->routeIs('*livewire.update')) {
            abort(403, self::MESSAGE);
        }

        return redirect()->route('two-factor.required');
    }

    /**
     * Whether the user has to configure 2FA before working in one of these teams.
     * Teams that the user is not a member of do not count.
     *
     * @param  array<int, int|null>  $teamIds
     */
    public static function blocks(User $user, array $teamIds): bool
    {
        $teamIds = array_filter($teamIds, fn ($teamId) => ! is_null($teamId));
        if ($teamIds === [] || ! self::lacksTwoFactor($user)) {
            return false;
        }

        // Read the flag from the database: the session and cache can hold a team from before the change.
        return $user->teams()->whereKey($teamIds)->where('is_two_factor_required', true)->exists();
    }

    /**
     * Drop the loaded memberships, so the next read gets the current ones, without the teams that require 2FA.
     * Policies and record lookups read the loaded `teams` relation, so for this request the user is not a member of
     * a team that requires 2FA. Use the `teams()` query for all memberships, for example in the team switcher.
     */
    public static function refreshTeams(User $user): void
    {
        $user->unsetRelation('teams');
        if (! self::lacksTwoFactor($user)) {
            return;
        }

        $teams = $user->teams()->get();
        $open = $teams->reject(fn (Team $team): bool => (bool) $team->is_two_factor_required)->values();
        if ($open->count() !== $teams->count()) {
            $user->setRelation('teams', $open);
        }
    }

    /**
     * Users who must set a password first (magic link invitees) stay on the password page
     * (CheckForcePasswordReset); they need a known password to confirm the 2FA setup.
     */
    private static function lacksTwoFactor(User $user): bool
    {
        return blank($user->two_factor_confirmed_at) && ! $user->force_password_reset;
    }
}
