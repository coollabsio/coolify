<?php

namespace App\Actions\ImageScan;

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\User;
use App\Services\ImageScan\SecurityCard;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;
use Symfony\Component\HttpKernel\Exception\HttpExceptionInterface;
use Throwable;

/**
 * Rebuilds the running commit of an app without cache and redeploys it (spec 15.5 `rebuild`), on the server and
 * destination of the deployment that runs now. Returns the toast as the arguments of a Livewire dispatch.
 */
class RebuildRunningCommit
{
    use AsAction;

    /**
     * @return array{0: string, 1: string, 2?: string}
     */
    public function handle(Model $application, User $user): array
    {
        abort_unless($application instanceof Application, 404);
        Gate::forUser($user)->authorize('deploy', $application);
        abort_if((int) $application->getKey() === 0, 403, 'Coolify does not rebuild its own resources.');

        $running = SecurityCard::runningDeployment($application);
        if (! $running instanceof ApplicationDeploymentQueue) {
            return ['error', 'Deploy the app first.'];
        }
        if (! SecurityCard::knowsRunningCommit($application, $running)) {
            return ['error', 'Coolify does not know which commit runs now. Redeploy the app first.'];
        }

        $server = $application->deploymentServer($running);
        if (! $server instanceof Server) {
            return ['error', 'The server of the running deployment is no longer one of this app.'];
        }
        if ($server->isTransferredAway()) {
            return ['error', 'Another Coolify instance manages this server now.'];
        }
        $destination = StandaloneDocker::query()
            ->whereKey($running->destination_id)
            ->where('server_id', $server->id)
            ->first();

        try {
            $result = queue_application_deployment(
                application: $application,
                deployment_uuid: new_public_id(),
                commit: $running->commit,
                force_rebuild: true,
                git_type: $running->git_type,
                server: $server,
                destination: $destination,
                only_this_server: (bool) $running->only_this_server,
                docker_registry_image_tag: $running->docker_registry_image_tag,
            );
        } catch (HttpExceptionInterface $e) {
            throw $e;
        } catch (AuthorizationException $e) {
            return ['error', 'The rebuild did not start.', $e->getMessage()];
        } catch (Throwable $e) {
            report($e);

            return ['error', 'The rebuild could not start.'];
        }

        if (($result['status'] ?? null) !== 'queued') {
            return ['error', 'The rebuild did not start.', (string) ($result['message'] ?? '')];
        }

        auditLog('ui.image_scan.rebuild', [
            'team_id' => $application->team()?->id,
            'resource_type' => $application->getMorphClass(),
            'resource_uuid' => (string) $application->uuid,
            'commit' => $running->commit,
        ]);

        return ['success', 'Rebuild started.'];
    }
}
