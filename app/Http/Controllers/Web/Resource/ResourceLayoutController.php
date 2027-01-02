<?php

namespace App\Http\Controllers\Web\Resource;

use App\Actions\Application\StopApplication;
use App\Actions\CoolifyTask\AuthorizeActivityRead;
use App\Actions\CoolifyTask\RunRemoteProcess;
use App\Actions\Database\RestartDatabase;
use App\Actions\Database\StartDatabase;
use App\Actions\Database\StopDatabase;
use App\Actions\Docker\GetContainersStatus;
use App\Actions\Service\StartService;
use App\Actions\Service\StopService;
use App\Enums\ProcessStatus;
use App\Http\Controllers\Controller;
use App\Models\Application;
use App\Models\Service;
use App\Support\StopProgress;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Spatie\Activitylog\Models\Activity;
use Symfony\Component\HttpKernel\Exception\HttpException;

/**
 * The endpoints of components/resource/ResourceLayout.svelte: the Svelte version of the Livewire headings
 * (Project\{Application,Database,Service}\Heading), of the status components of the top breadcrumb, of
 * livewire:star-toggle, and of the configuration checker.
 *
 * The routes are under resources/layout/{type}/{uuid}, not under the project route: SwitchToResourceTeam must not
 * switch the session team on a poll. Like a mounted Livewire component, the resource is looked up in the teams of the
 * user (and through the access grants), and each action checks the same policy as the Livewire method.
 *
 * Each action answers {toasts, live?, redirect?, activityId?}; components/resource/ResourceLayout.svelte shows the
 * toasts, takes `live`, follows `redirect`, and opens the startup log of `activityId`.
 */
class ResourceLayoutController extends Controller
{
    /**
     * The polls of the Livewire status components (refreshStatus) and the team events (ServiceChecked,
     * ApplicationConfigurationChanged): the current state, read only.
     */
    public function status(Request $request, string $type, string $uuid): JsonResponse
    {
        $resolved = ConfigurationResource::fromUuid($type, $uuid, $request->user());
        $this->authorize('view', $resolved->resource);

        return response()->json(ResourceLive::props($resolved, $request));
    }

    /**
     * Heading::checkStatus() (the 10 s poll of the heading and ServiceStatusChanged): asks the server for the container
     * statuses, then answers the current state.
     */
    public function check(Request $request, string $type, string $uuid): JsonResponse
    {
        $resolved = ConfigurationResource::fromUuid($type, $uuid, $request->user());
        $resource = $resolved->resource;
        $this->authorize('view', $resource);

        $server = $resource instanceof Service ? $resource->server : $resource->destination?->server;
        $toasts = [];
        if ($server?->isFunctional()) {
            GetContainersStatus::dispatch($server);
        } else {
            $toasts[] = ['error', 'Error', 'Server is not functional.'];
        }

        $data = ['live' => ResourceLive::props($resolved, $request)];
        if ($resource instanceof Service) {
            // Service\Heading::currentResourceStatuses(): the page refreshes the resource cards when they change.
            $data['resourceStatuses'] = $resource->applications()->pluck('status', 'uuid')
                ->merge($resource->databases()->pluck('status', 'uuid'))
                ->toJson();
        }

        return SectionResponse::toasts($toasts, $data);
    }

    /**
     * Livewire StarToggle::toggle().
     */
    public function star(Request $request, string $type, string $uuid): JsonResponse
    {
        $resolved = ConfigurationResource::fromUuid($type, $uuid, $request->user());
        $resource = $resolved->resource;
        $this->authorize('view', $resource);

        $user = $request->user();
        $stars = fn () => $user->stars()->where('starrable_type', $resource->getMorphClass())->where('starrable_id', $resource->id);
        $starred = ! $stars()->exists();
        if ($starred) {
            $user->stars()->firstOrCreate([
                'starrable_type' => $resource->getMorphClass(),
                'starrable_id' => $resource->id,
            ], [
                'position' => ($user->stars()->max('position') ?? -1) + 1,
            ]);
        } else {
            $stars()->delete();
        }

        return response()->json(['starred' => $starred]);
    }

    /**
     * The output of a startup (database start/restart, service deploy) for the log dialog: Livewire ActivityMonitor.
     */
    public function activity(Request $request, string $type, string $uuid, int $activity): JsonResponse
    {
        $resolved = ConfigurationResource::fromUuid($type, $uuid, $request->user());
        $this->authorize('view', $resolved->resource);

        $record = Activity::find($activity);
        abort_unless($record && AuthorizeActivityRead::run($request->user(), $record), 404);

        return response()->json([
            'output' => RunRemoteProcess::decodeOutput($record),
            'exitCode' => data_get($record, 'properties.exitCode'),
        ]);
    }

    /**
     * The heading actions. Each one is the Livewire method of the same name, with its policy.
     */
    public function action(Request $request, string $type, string $uuid, string $action): JsonResponse
    {
        $resolved = ConfigurationResource::fromUuid($type, $uuid, $request->user());

        try {
            $result = $this->runAction($resolved, $request, $type, $action);
        } catch (AuthorizationException|HttpException $e) {
            throw $e;
        } catch (\Throwable $e) {
            // handleError(): the message as an error toast.
            $result = ['toasts' => [['error', 'Error', e($e->getMessage())]]];
        }

        return SectionResponse::toasts($result['toasts'] ?? [], [
            ...collect($result)->except('toasts')->all(),
            'live' => ResourceLive::props($resolved, $request),
        ]);
    }

    /**
     * @return array<string, mixed>
     */
    private function runAction(ConfigurationResource $resolved, Request $request, string $type, string $action): array
    {
        $resource = $resolved->resource;

        return match ("{$type}.{$action}") {
            'application.deploy' => $this->deployApplication($resolved, $request->boolean('force_rebuild')),
            'application.force-deploy-without-cache' => $this->deployApplication($resolved, true),
            'application.restart' => $this->restartApplication($resolved),
            'application.stop' => $this->stopApplication($resource, $request->boolean('docker_cleanup', true)),
            'application.load-compose' => $this->loadComposeFile($resource, $request->boolean('on_page_open')),
            'application.restart-plan' => $this->restartPlan($resource),
            'database.start' => $this->startDatabase($resource),
            'database.restart' => $this->restartDatabase($resource),
            'database.stop' => $this->stopDatabase($resource, $request->boolean('docker_cleanup', true)),
            'database.reopen', 'service.reopen' => $this->reopen($resource),
            'database.checked' => $this->databaseChecked($resource),
            'service.checked' => $this->serviceChecked($resource),
            'application.checked' => [],
            'service.start' => $this->startService($resource),
            'service.force-deploy' => $this->forceDeployService($resource),
            'service.restart' => $this->restartService($resource, pullLatestImages: false),
            'service.pull-and-restart' => $this->restartService($resource, pullLatestImages: true),
            'service.stop' => $this->stopService($resource, $request->boolean('docker_cleanup', true)),
            default => abort(404),
        };
    }

    /**
     * Application\Heading::deploy() and force_deploy_without_cache().
     *
     * @return array<string, mixed>
     */
    private function deployApplication(ConfigurationResource $resolved, bool $forceRebuild): array
    {
        /** @var Application $application */
        $application = $resolved->resource;
        $this->authorize('deploy', $application);

        if ($application->needsComposeFile()) {
            return ['toasts' => [['error', 'Failed to deploy', 'Please load a Compose file first.']]];
        }
        if ($application->destination->server->isSwarm() && str($application->docker_registry_image_name)->isEmpty()) {
            return ['toasts' => [['error', 'Failed to deploy.', 'To deploy to a Swarm cluster you must set a Docker image name first.']]];
        }
        if ($application->isBuildServerEnabled() && str($application->docker_registry_image_name)->isEmpty()) {
            return ['toasts' => [['error', 'Failed to deploy.', 'To use a build server, you must first set a Docker image.<br>More information here: <a target="_blank" class="underline" href="https://coolify.io/docs/knowledge-base/server/build-server">documentation</a>']]];
        }
        if ($application->additional_servers->count() > 0 && str($application->docker_registry_image_name)->isEmpty()) {
            return ['toasts' => [['error', 'Failed to deploy.', 'Before deploying to multiple servers, you must first set a Docker image in the General tab.<br>More information here: <a target="_blank" class="underline" href="https://coolify.io/docs/knowledge-base/server/multiple-servers">documentation</a>']]];
        }

        $deploymentUuid = new_public_id();
        $result = queue_application_deployment(application: $application, deployment_uuid: $deploymentUuid, force_rebuild: $forceRebuild);
        if ($result['status'] === 'queue_full') {
            return ['toasts' => [['error', 'Deployment queue full', e($result['message'])]]];
        }
        if ($result['status'] === 'skipped') {
            return ['toasts' => [['error', 'Deployment skipped', e($result['message'])]]];
        }

        return ['redirect' => $this->deploymentUrl($resolved, $deploymentUuid)];
    }

    /**
     * Application\Heading::restart().
     *
     * @return array<string, mixed>
     */
    private function restartApplication(ConfigurationResource $resolved): array
    {
        /** @var Application $application */
        $application = $resolved->resource;
        $this->authorize('deploy', $application);

        if ($application->additional_servers->count() > 0 && str($application->docker_registry_image_name)->isEmpty()) {
            return ['toasts' => [['error', 'Failed to deploy', 'Before deploying to multiple servers, you must first set a Docker image in the General tab.<br>More information here: <a target="_blank" class="underline" href="https://coolify.io/docs/knowledge-base/server/multiple-servers">documentation</a>']]];
        }

        $deploymentUuid = new_public_id();
        $result = queue_application_deployment(application: $application, deployment_uuid: $deploymentUuid, restart_only: true);
        if ($result['status'] === 'queue_full') {
            return ['toasts' => [['error', 'Deployment queue full', e($result['message'])]]];
        }
        if ($result['status'] === 'skipped') {
            return ['toasts' => [['success', 'Deployment skipped', e($result['message'])]]];
        }

        return ['redirect' => $this->deploymentUrl($resolved, $deploymentUuid)];
    }

    /**
     * Application\Heading::stop().
     *
     * @return array<string, mixed>
     */
    private function stopApplication(Application $application, bool $dockerCleanup): array
    {
        $this->authorize('deploy', $application);

        StopProgress::start($application, $application->settings->stopGracePeriodSeconds());
        StopApplication::dispatch($application, false, $dockerCleanup);
        auditLog('ui.application.stopped', [
            'team_id' => $application->team()?->id,
            'application_uuid' => $application->uuid,
            'application_name' => $application->name,
        ]);

        return ['toasts' => [['info', 'Info', 'Gracefully stopping application.<br/>It could take a while depending on the application.']]];
    }

    /**
     * Application\Heading::loadComposeFile(). $onPageOpen: the automatic load when the General page opens without a
     * Compose file (Heading::$loadComposeOnOpen, loadComposeFile(true)): nothing to do once the file is loaded, and the
     * file loads only without new shared variable references (loadedOnPageOpen).
     *
     * @return array<string, mixed>
     */
    private function loadComposeFile(Application $application, bool $onPageOpen = false): array
    {
        $this->authorize('update', $application);

        if ($onPageOpen && ! $application->needsComposeFile()) {
            return [];
        }

        try {
            $loaded = $application->loadComposeFile(loadedOnPageOpen: $onPageOpen);
            if (is_null(data_get($loaded, 'parsedServices'))) {
                return ['toasts' => [['error', 'Error', 'Failed to parse your docker-compose file. Please check the syntax and try again.']]];
            }

            return ['toasts' => [['success', 'Success', 'Docker compose file loaded.']], 'reload' => true];
        } catch (\Throwable $e) {
            return ['toasts' => [['error', 'Error', e($e->getMessage())]]];
        } finally {
            $application->refresh();
        }
    }

    /**
     * Application\Heading::loadRestartPlan(): what the Restart dialog says.
     *
     * @return array<string, mixed>
     */
    private function restartPlan(Application $application): array
    {
        $this->authorize('view', $application);

        if ($application->build_pack === 'dockerimage') {
            return ['restartPlan' => ['builds' => false, 'reasons' => []]];
        }
        $diff = $application->pendingDeploymentConfigurationDiff();

        return ['restartPlan' => ['builds' => $diff->requiresBuild(), 'reasons' => array_values($diff->buildReasons())]];
    }

    /**
     * Database\Heading::start().
     *
     * @return array<string, mixed>
     */
    private function startDatabase($database): array
    {
        $this->authorize('deploy', $database);

        $activity = StartDatabase::run($database);
        if (is_string($activity)) {
            return ['toasts' => [['error', 'Error', e($activity)]]];
        }
        $this->auditDatabase($database, 'ui.database.started');

        return ['activityId' => $activity->id];
    }

    /**
     * Database\Heading::restart().
     *
     * @return array<string, mixed>
     */
    private function restartDatabase($database): array
    {
        $this->authorize('deploy', $database);

        $activity = RestartDatabase::run($database);
        if (is_string($activity)) {
            return ['toasts' => [['error', 'Error', e($activity)]]];
        }
        $this->auditDatabase($database, 'ui.database.restarted');

        return ['toasts' => [['info', 'Info', 'Restarting database.']], 'activityId' => $activity->id];
    }

    /**
     * Database\Heading::stop().
     *
     * @return array<string, mixed>
     */
    private function stopDatabase($database, bool $dockerCleanup): array
    {
        $this->authorize('deploy', $database);

        StopProgress::start($database, StopDatabase::STOP_TIMEOUT_SECONDS);
        StopDatabase::dispatch($database, $dockerCleanup);
        $this->auditDatabase($database, 'ui.database.stopped');

        return ['toasts' => [['info', 'Info', 'Gracefully stopping database.']]];
    }

    /**
     * Database\Heading and Service\Heading reopenDeployment(): the log of a start that is already running.
     *
     * @return array<string, mixed>
     */
    private function reopen($resource): array
    {
        $this->authorize('view', $resource);

        $activity = ResourceLive::runningActivity($resource->uuid);
        if ($activity) {
            return ['activityId' => $activity->id];
        }
        $noun = $resource instanceof Service ? 'deployment' : 'operation';

        return ['toasts' => [['info', 'Info', "No {$noun} is currently running."]]];
    }

    /**
     * Database\Heading::activityFinished() (ServiceChecked): records the start time and the configuration state.
     *
     * @return array<string, mixed>
     */
    private function databaseChecked($database): array
    {
        $this->authorize('view', $database);
        if (Gate::denies('update', $database)) {
            return [];
        }

        if ($database->isRunning()) {
            $database->started_at ??= now();
        }
        $database->save();
        if (is_null($database->config_hash) || $database->isConfigurationChanged()) {
            $database->isConfigurationChanged(true);
        }

        return [];
    }

    /**
     * Service\Heading::serviceChecked() (ServiceChecked).
     *
     * @return array<string, mixed>
     */
    private function serviceChecked(Service $service): array
    {
        $this->authorize('view', $service);
        if (is_null($service->config_hash)) {
            $service->isConfigurationChanged(true);
        }

        return [];
    }

    /**
     * Service\Heading::start().
     *
     * @return array<string, mixed>
     */
    private function startService(Service $service): array
    {
        $this->authorize('deploy', $service);

        if ($reason = $service->startUnavailableReason()) {
            return ['toasts' => [['error', 'Error', $reason]]];
        }
        $activity = StartService::run($service, pullLatestImages: true);
        $this->auditService($service, 'ui.service.started');

        return ['activityId' => $activity->id];
    }

    /**
     * Service\Heading::forceDeploy().
     *
     * @return array<string, mixed>
     */
    private function forceDeployService(Service $service): array
    {
        $this->authorize('deploy', $service);

        Activity::where('properties->type_uuid', $service->uuid)
            ->where(fn ($query) => $query->where('properties->status', ProcessStatus::IN_PROGRESS->value)
                ->orWhere('properties->status', ProcessStatus::QUEUED->value))
            ->get()
            ->each(function (Activity $activity): void {
                $activity->properties->status = ProcessStatus::ERROR->value;
                $activity->save();
            });
        $activity = StartService::run($service, pullLatestImages: true, stopBeforeStart: true);

        return ['activityId' => $activity->id];
    }

    /**
     * Service\Heading::restart() and pullAndRestartEvent().
     *
     * @return array<string, mixed>
     */
    private function restartService(Service $service, bool $pullLatestImages): array
    {
        $this->authorize('deploy', $service);

        if (ResourceLive::runningActivity($service->uuid) !== null) {
            return ['toasts' => [['error', 'Error', 'There is a deployment in progress.']]];
        }
        $activity = $pullLatestImages
            ? StartService::run($service, pullLatestImages: true, stopBeforeStart: true)
            : StartService::run($service, stopBeforeStart: true);
        $this->auditService($service, 'ui.service.restarted');

        return ['activityId' => $activity->id];
    }

    /**
     * Service\Heading::stop().
     *
     * @return array<string, mixed>
     */
    private function stopService(Service $service, bool $dockerCleanup): array
    {
        $this->authorize('stop', $service);

        StopProgress::start($service, StopService::stopTimeoutSeconds($service->applications()->count() + $service->databases()->count()));
        StopService::dispatch($service, false, $dockerCleanup);
        $this->auditService($service, 'ui.service.stopped');

        return [];
    }

    private function deploymentUrl(ConfigurationResource $resolved, string $deploymentUuid): string
    {
        return route('project.application.deployment.show', [...$resolved->routeParameters(), 'deployment_uuid' => $deploymentUuid], absolute: false);
    }

    private function auditDatabase($database, string $event): void
    {
        auditLog($event, [
            'team_id' => $database->team()?->id,
            'database_uuid' => $database->uuid,
            'database_name' => $database->name,
        ]);
    }

    private function auditService(Service $service, string $event): void
    {
        auditLog($event, [
            'team_id' => $service->team()?->id,
            'service_uuid' => $service->uuid,
            'service_name' => $service->name,
        ]);
    }
}
