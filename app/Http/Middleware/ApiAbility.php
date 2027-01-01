<?php

namespace App\Http\Middleware;

use App\Models\User;
use App\Services\Access\AccessResolver;
use Illuminate\Auth\AuthenticationException;
use Illuminate\Http\Request;
use Laravel\Sanctum\Http\Middleware\CheckForAnyAbility;

class ApiAbility extends CheckForAnyAbility
{
    /**
     * First path segment after /api/v1/ of the routes that work on projects and their resources.
     * A token or member limited to some projects, environments, or resources can use only these.
     * Everything else (servers, keys, git sources, S3, cloud providers, team, notifications, settings, ...) is team-level.
     */
    public const SCOPED_ACCESS_ROUTES = [
        'applications',
        'cluster-applications',
        'cluster-databases',
        'cluster-stacks',
        'services',
        'databases',
        'projects',
        'deploy',
        'deployments',
        'resources',
        'version',
        'vulnerabilities',
    ];

    /**
     * Path segments after /api/v1/servers/{uuid}/ that a token with a server grant can use on that server.
     * Create, delete, transfer, shared variables, and registry credentials still need the whole team.
     */
    public const SERVER_SCOPE_SECTIONS = [
        'domains',
        'resources',
        'metrics',
        'docker-cleanup',
        'log-drains',
        'sentinel',
        'image-scanning',
        'cloudflare-tunnel',
        'proxy',
        'validate',
        'host-key',
        'destinations',
        'exec',
    ];

    /**
     * Team-level routes that a member with access to the whole team can also write to: the coolify.json links and
     * templates. ProjectConfigController authorizes each of them on the environment, or for a team admin.
     */
    public const MEMBER_WRITE_ROUTES = ['api/v1/config/*', 'api/v1/environments/*/config/*'];

    public const SCOPED_ACCESS_DENIED_MESSAGE = 'This API token is limited to selected projects, environments, resources, or servers, so it cannot use this endpoint.';

    public const TEAM_LEVEL_ADMIN_MESSAGE = 'Only team owners and admins can change team-level settings and infrastructure.';

    public function handle($request, $next, ...$abilities)
    {
        try {
            $user = $request->user();
            $teamId = data_get($user?->currentAccessToken(), 'team_id');

            $isTeamLevelRoute = $request->is('api/v1/*')
                && ! in_array($request->segment(3), self::SCOPED_ACCESS_ROUTES, true)
                && $teamId !== null;
            $coversWholeTeam = $isTeamLevelRoute && app(AccessResolver::class)->coversWholeTeam($user, (int) $teamId);
            // A member with a grant on a server may use the routes of that server.
            $allowedByServerGrant = $isTeamLevelRoute && ! $coversWholeTeam && $this->allowedByServerGrant($request, $user, (int) $teamId);

            if ($isTeamLevelRoute && ! $coversWholeTeam && ! $allowedByServerGrant) {
                auditLog('api.auth.scope_denied', [
                    'token_id' => $user->currentAccessToken()?->id,
                    'path' => $request->path(),
                ], 'warning');

                return response()->json(['message' => self::SCOPED_ACCESS_DENIED_MESSAGE], 403);
            }

            // Access grants cover projects and their resources. Team-level routes other than plain reads stay
            // for owners and admins, as in the UI, whatever abilities the token of a member has.
            if ($isTeamLevelRoute && ! $allowedByServerGrant && ! in_array('read', $abilities, true)
                && ! $request->is(...self::MEMBER_WRITE_ROUTES) && ! $user->isAdminOfTeam((int) $teamId)) {
                auditLog('api.auth.team_level_denied', [
                    'token_id' => $user->currentAccessToken()?->id,
                    'path' => $request->path(),
                    'required_abilities' => $abilities,
                ], 'warning');

                return response()->json(['message' => self::TEAM_LEVEL_ADMIN_MESSAGE], 403);
            }

            if (! in_array('terminal', $abilities, true) && $user?->tokenCan('root')) {
                return $next($request);
            }

            return parent::handle($request, $next, ...$abilities);
        } catch (AuthenticationException $e) {
            auditLog('api.auth.unauthenticated', [
                'reason' => $e->getMessage(),
                'required_abilities' => $abilities,
            ], 'warning');

            return response()->json([
                'message' => 'Unauthenticated.',
            ], 401);
        } catch (\Exception $e) {
            auditLog('api.auth.ability_denied', [
                'required_abilities' => $abilities,
                'token_id' => $request->user()?->currentAccessToken()?->id,
                'reason' => $e->getMessage(),
            ], 'warning');

            return response()->json([
                'message' => 'Missing required permissions: '.implode(', ', $abilities),
            ], 403);
        }
    }

    /**
     * A token with server grants can list its servers (the list is filtered) and use the
     * SERVER_SCOPE_SECTIONS endpoints, GET, and PATCH of those servers.
     */
    private function allowedByServerGrant(Request $request, User $user, int $teamId): bool
    {
        if ($request->segment(3) !== 'servers') {
            return false;
        }

        $serverUuids = app(AccessResolver::class)->scopedServerUuids($user, $teamId) ?? [];
        $serverUuid = $request->segment(4);
        if ($serverUuid === null) {
            return $request->isMethod('GET') && $serverUuids !== [];
        }

        $section = $request->segment(5);
        $allowedSection = $section === null
            ? $request->isMethod('GET') || $request->isMethod('PATCH')
            : in_array($section, self::SERVER_SCOPE_SECTIONS, true);

        return $allowedSection && in_array($serverUuid, $serverUuids, true);
    }
}
