<?php

namespace App\Http\Middleware;

use App\Services\Access\AccessResolver;
use Closure;
use Illuminate\Http\Request;
use Symfony\Component\HttpFoundation\Response;

/**
 * Blocks team-level pages (servers, keys, sources, notifications, team settings, ...) for members
 * whose grants cover only some projects, environments, or resources of the session team.
 *
 * A page of a team record (a server, a key, ...) also needs team-wide access in the team of that record.
 * Livewire runs this middleware again on each update of the page, after the session may have moved to
 * another team, so an open page keeps the rule of its record.
 */
class EnsureTeamWideAccess
{
    /**
     * @param  Closure(Request): (Response)  $next
     */
    public function handle(Request $request, Closure $next): Response
    {
        $user = $request->user();
        $teamIds = [$user?->actingTeamId()];
        // A record of a team that the user is not a member of is not found by the page (404).
        $recordTeamId = SwitchToResourceTeam::teamOfRouteRecord($request);
        if ($recordTeamId !== null && $user?->teams->contains('id', $recordTeamId)) {
            $teamIds[] = $recordTeamId;
        }

        foreach (array_unique(array_filter($teamIds, fn (?int $teamId) => $teamId !== null)) as $teamId) {
            if (! app(AccessResolver::class)->coversWholeTeam($user, $teamId)) {
                abort(403, 'Your access in this team is limited to some projects.');
            }
        }

        return $next($request);
    }
}
