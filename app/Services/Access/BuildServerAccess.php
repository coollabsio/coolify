<?php

namespace App\Services\Access;

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Server;
use App\Models\User;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Support\Facades\Gate;

/**
 * Who can use the build servers of a team. A build server runs builds of other projects and has its own registry logins,
 * so a user needs write access on the whole team of the application. A job has no user.
 */
class BuildServerAccess
{
    public const DEPLOY_MESSAGE = 'This application builds on a build server of the team. You need write access on the whole team to deploy it.';

    public const UNAPPROVED_MESSAGE = 'This application builds on a build server of the team, and no deployment there has used its current build settings yet. A user with write access on the whole team must deploy it once.';

    public const CHANGED_MESSAGE = 'This application builds on a build server of the team, and its build settings changed while the deployment waited in the queue. A user with write access on the whole team must deploy it again.';

    /** The fields of an application that decide whether it uses a build server, together with the build server setting. */
    public const APPLICATION_FIELDS = ['build_pack', 'docker_registry_image_name', 'destination_id', 'destination_type'];

    /**
     * Refuses a deployment that uses a build server, also when no build server is reachable now. This includes a restart:
     * it builds when the image is missing or the build settings changed.
     *
     * @throws AuthorizationException
     */
    public static function authorizeDeployment(Application $application, ?Server $server = null): void
    {
        if (self::isLimited($application) && $application->buildServerCandidates($server ?? $application->destination->server, onlyUsable: false)->isNotEmpty()) {
            throw new AuthorizationException(self::DEPLOY_MESSAGE);
        }
    }

    /**
     * Refuses a new application that uses a build server, and an unsaved change after which the application uses one that
     * it did not use before. Turning on the build server setting has its own check of the `useBuildServers` gate.
     *
     * @throws AuthorizationException
     */
    public static function authorizeChange(Application $application): void
    {
        if (! self::isLimited($application) || ! self::usesBuildServer($application)) {
            return;
        }
        if ($application->exists) {
            $before = $application->newFromBuilder($application->getRawOriginal())->setRelation('settings', $application->settings);
            if (self::usesBuildServer($before)) {
                return;
            }
        }
        Gate::authorize('useBuildServers', $application);
    }

    /**
     * Refuses another server for an application when only a deployment to this server needs a build server.
     *
     * @throws AuthorizationException
     */
    public static function authorizeAdditionalServer(Application $application, Server $server): void
    {
        if (blank($application->docker_registry_image_name) && self::isLimited($application)
            && $application->buildServersFor($server, onlyUsable: false)->isNotEmpty() && ! self::usesBuildServer($application)) {
            Gate::authorize('useBuildServers', $application);
        }
    }

    /**
     * Whether a webhook deployment must wait for a user with write access on the whole team. A webhook has no user, so a
     * member with access to some projects could change the build settings and push a commit.
     */
    public static function needsApproval(Application $application, Server $server): bool
    {
        return $application->buildServerCandidates($server)->isNotEmpty() && self::hasUnapprovedSettings($application);
    }

    private static function hasUnapprovedSettings(Application $application): bool
    {
        return app(AccessResolver::class)->hasLimitedWriter($application) && ! $application->builtOnBuildServerWithCurrentSettings();
    }

    /**
     * The configuration that a user with write access on the whole team deploys on a build server. The deployment stores it
     * for buildRefusal(), because a member can change the build settings while it waits in the queue. Null when no member
     * has limited write access, when no build server is used, or without a user.
     * Empty for a user without that access: the server can start to need a build server while the deployment waits.
     *
     * @return array<string, mixed>|null
     */
    public static function queuedConfiguration(Application $application, ?Server $server = null): ?array
    {
        if (self::isLimited($application)) {
            return [];
        }

        $approves = auth()->user() instanceof User
            && $application->buildServerCandidates($server ?? $application->destination->server, onlyUsable: false)->isNotEmpty()
            && app(AccessResolver::class)->hasLimitedWriter($application);

        // The job compares with the stored application, so unsaved or unread attributes must not count here.
        return $approves ? $application->fresh()?->deploymentConfigurationSnapshot() : null;
    }

    /**
     * Why a deployment must not start its build on a build server, or null.
     */
    public static function buildRefusal(Application $application, ApplicationDeploymentQueue $deployment): ?string
    {
        $queued = $deployment->configuration_snapshot;

        return match (true) {
            $queued === [] => self::DEPLOY_MESSAGE,
            $queued !== null => $application->hasBuildSettingsOf($queued) ? null : self::CHANGED_MESSAGE,
            $deployment->is_webhook && self::hasUnapprovedSettings($application) => self::UNAPPROVED_MESSAGE,
            default => null,
        };
    }

    private static function isLimited(Application $application): bool
    {
        $user = auth()->user();

        return $user instanceof User && ! $user->can('useBuildServers', $application);
    }

    /**
     * An additional server pulls the image of the main server, and needs a build only without an image name.
     */
    private static function usesBuildServer(Application $application): bool
    {
        // The loaded relation can belong to the destination before the change.
        $servers = collect([$application->destination()->getResults()?->server]);
        if ($application->exists && blank($application->docker_registry_image_name)) {
            $servers = $servers->concat($application->additional_servers()->get());
        }

        return $servers->filter()->contains(fn (Server $server): bool => $application->buildServersFor($server, onlyUsable: false)->isNotEmpty());
    }
}
