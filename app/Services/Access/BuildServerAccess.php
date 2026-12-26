<?php

namespace App\Services\Access;

use App\Models\Application;
use App\Models\Server;
use App\Models\User;
use Illuminate\Auth\Access\AuthorizationException;

/**
 * Who can use the build servers of a team. A build server runs builds of other projects and has its own registry logins,
 * so a user needs write access on the whole team of the application. A job has no user.
 */
class BuildServerAccess
{
    public const DEPLOY_MESSAGE = 'This application builds on a build server of the team. You need write access on the whole team to deploy it.';

    /**
     * Refuses a deployment that uses a build server, also when no build server is reachable now. This includes a restart:
     * it builds when the image is missing or the build settings changed.
     *
     * @throws AuthorizationException
     */
    public static function authorizeDeployment(Application $application, ?Server $server = null): void
    {
        $user = auth()->user();
        if (! $user instanceof User || $user->can('useBuildServers', $application)) {
            return;
        }
        if ($application->buildServerCandidates($server ?? $application->destination->server, onlyUsable: false)->isNotEmpty()) {
            throw new AuthorizationException(self::DEPLOY_MESSAGE);
        }
    }
}
