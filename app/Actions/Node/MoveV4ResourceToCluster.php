<?php

namespace App\Actions\Node;

use App\Actions\Application\StopApplication;
use App\Actions\Database\StartDatabase;
use App\Actions\Database\StopDatabase;
use App\Actions\Service\StartService;
use App\Actions\Service\StopService;
use App\Enums\NodeWorkloadAction;
use App\Jobs\MoveV4ResourceToClusterJob;
use App\Models\Application;
use App\Models\ClusterMove;
use App\Models\Environment;
use App\Models\ManagedDnsRecord;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledTask;
use App\Models\Service;
use App\Models\ServiceDatabase;
use App\Models\User;
use App\Services\ClusterMove\ClusterMoveForward;
use App\Services\ClusterMove\ClusterMoveMapper;
use App\Services\ClusterMove\ClusterMoveStackMapper;
use App\Services\Dns\ManagedDnsRecordCleanup;
use App\Services\Dns\ResourceDnsRecords;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;
use Throwable;
use Visus\Cuid2\Cuid2;

/**
 * Moves one v4 application, database, Compose application, or service to a cluster (decision 0041),
 * and moves it back. A Compose application or a service becomes a stack (ClusterMoveStackMapper). The user
 * needs `update` and `delete` on the v4 resource, `create` in the target environment, and
 * `placeResource` on the selected server. The checks run before anything changes; the cluster
 * resource is then created stopped, and MoveV4ResourceToClusterJob copies the data, stops the v4
 * resource, deploys the cluster resource, and moves the domains.
 */
class MoveV4ResourceToCluster
{
    use AsAction;

    /**
     * The reasons why the move cannot start, empty when it can. Writes nothing.
     *
     * @return list<string>
     */
    public static function check(Model $resource, NodeCluster $cluster, Environment $environment, ?Node $targetNode, User $user): array
    {
        self::authorize($resource, $environment, $targetNode, $user);
        if ($targetNode !== null && (int) $targetNode->node_cluster_id !== (int) $cluster->id) {
            return ['The selected server is not in this cluster.'];
        }

        return ClusterMoveMapper::check($resource, $cluster, $targetNode, $user);
    }

    /**
     * @throws ValidationException With every reason under `move`, when a check fails.
     */
    public function handle(Model $resource, NodeCluster $cluster, Environment $environment, ?Node $targetNode, User $user): ClusterMove
    {
        $reasons = self::check($resource, $cluster, $environment, $targetNode, $user);
        if ($reasons !== []) {
            throw ValidationException::withMessages(['move' => $reasons]);
        }
        $lost = ClusterMoveMapper::lostSettings($resource);
        $isStack = ClusterMoveStackMapper::supports($resource);
        try {
            $target = $isStack
                ? ClusterMoveStackMapper::create($resource, $environment, $cluster, $targetNode, $user)
                : ClusterMoveMapper::create($resource, $environment, $cluster, $targetNode, $user);
        } catch (ValidationException $exception) {
            throw ValidationException::withMessages(['move' => collect($exception->errors())->flatten()->values()->all()]);
        } catch (RuntimeException $exception) {
            throw ValidationException::withMessages(['move' => [$exception->getMessage()]]);
        }
        $move = ClusterMove::query()->create([
            'uuid' => (string) Str::uuid(),
            'team_id' => $target->team_id,
            'source_type' => $resource->getMorphClass(),
            'source_id' => $resource->getKey(),
            'source_uuid' => $resource->uuid,
            'source_name' => $resource->name,
            'node_workload_id' => $isStack ? null : $target->id,
            'node_stack_id' => $isStack ? $target->id : null,
            'node_cluster_id' => $cluster->id,
            'requested_by_id' => $user->id,
            'status' => ClusterMove::RUNNING,
            'step' => 'copying',
            'lost_settings' => $lost,
        ]);
        $move->addLog(($isStack ? 'Created the cluster stack ' : 'Created the cluster resource ').$target->name.'.');
        MoveV4ResourceToClusterJob::dispatch($move->id);

        return $move;
    }

    /** The user may move the resource: change and delete it, create in the environment, and place on the server. */
    public static function authorize(Model $resource, Environment $environment, ?Node $targetNode, User $user): void
    {
        Gate::forUser($user)->authorize('update', $resource);
        Gate::forUser($user)->authorize('delete', $resource);
        if ((int) $environment->project?->team_id !== (int) $resource->team()?->id) {
            throw ValidationException::withMessages(['move' => ['The environment does not belong to the team of this resource.']]);
        }
        Gate::forUser($user)->authorize('create', [NodeWorkload::class, $environment]);
        CreateClusterDockerImageWorkload::ensureMayCreate($user, $environment, $targetNode);
    }

    /**
     * Starts the v4 resource again and stops the cluster resource. The domains go back to the v4
     * resource. The cluster resource stays, stopped.
     */
    public static function moveBack(ClusterMove $move, User $user): void
    {
        $resource = $move->source;
        if (! $move->canMoveBack() || $resource === null) {
            throw new RuntimeException('This move cannot go back: it did not finish, or the v4 resource was deleted.');
        }
        Gate::forUser($user)->authorize('update', $resource);
        // The forward routes outrank the labels of the v4 resource, so they go first.
        ClusterMoveForward::end($move, 'the resource moved back.');
        $stack = $move->stack;
        if ($stack !== null) {
            Gate::forUser($user)->authorize('update', $stack);
            foreach ($stack->workloads()->get() as $service) {
                if (filled($service->domains)) {
                    UpdateNodeWorkloadDomains::run($service, [], $user);
                }
            }
            QueueNodeWorkloadLifecycle::forStack($stack, NodeWorkloadAction::STOP, $user);
        }
        if ($move->v4_domains !== null) {
            ClusterMoveStackMapper::restoreV4Domains($resource, $move->v4_domains);
            app(ResourceDnsRecords::class)->queueAutomaticRecords($resource->refresh(), []);
        }
        $workload = $move->workload;
        if ($workload !== null) {
            Gate::forUser($user)->authorize('update', $workload);
            if ($resource instanceof Application && filled($workload->domains)) {
                UpdateNodeWorkloadDomains::run($workload, [], $user);
            }
            if ($workload->isRunning()) {
                QueueNodeWorkloadLifecycle::run($workload, NodeWorkloadAction::STOP, $user);
            }
        }
        if ($resource instanceof Application && filled($move->v4_fqdn)) {
            $resource->update(['fqdn' => $move->v4_fqdn]);
            app(ResourceDnsRecords::class)->queueAutomaticRecords($resource->refresh(), []);
        }
        self::resumeV4Schedules($move, $resource);
        self::startV4($resource);
        $move->update(['status' => ClusterMove::MOVED_BACK, 'step' => null, 'purge_after' => null]);
        $move->addLog('Moved back: the v4 resource runs again, and the cluster resource is stopped.');
    }

    /** Stops the v4 resource and its scheduled work, so nothing writes to its data or starts it again. */
    public static function stopV4(ClusterMove $move, Model $resource): void
    {
        $paused = ['tasks' => [], 'backups' => [], 'auto_deploy' => null];
        if ($resource instanceof Service) {
            $paused['tasks'] = $resource->scheduled_tasks()->where('enabled', true)->pluck('id')->all();
            ScheduledTask::query()->whereKey($paused['tasks'])->update(['enabled' => false]);
            $paused['backups'] = ScheduledDatabaseBackup::query()->where('database_type', (new ServiceDatabase)->getMorphClass())
                ->whereIn('database_id', $resource->databases()->pluck('id'))->where('enabled', true)->pluck('id')->all();
            ScheduledDatabaseBackup::query()->whereKey($paused['backups'])->update(['enabled' => false]);
        } elseif ($resource instanceof Application) {
            $paused['tasks'] = $resource->scheduled_tasks()->where('enabled', true)->pluck('id')->all();
            ScheduledTask::query()->whereKey($paused['tasks'])->update(['enabled' => false]);
            if ($resource->settings?->is_auto_deploy_enabled) {
                $paused['auto_deploy'] = true;
                $resource->settings->update(['is_auto_deploy_enabled' => false]);
            }
        } else {
            $paused['backups'] = ScheduledDatabaseBackup::query()->where('database_type', $resource->getMorphClass())->where('database_id', $resource->id)->where('enabled', true)->pluck('id')->all();
            ScheduledDatabaseBackup::query()->whereKey($paused['backups'])->update(['enabled' => false]);
        }
        $move->update(['paused_v4_settings' => $paused]);
        if ($resource instanceof Service) {
            StopService::run($resource);
        } elseif ($resource instanceof Application) {
            StopApplication::run($resource);
        } else {
            StopDatabase::run($resource);
        }
    }

    public static function resumeV4Schedules(ClusterMove $move, Model $resource): void
    {
        $paused = $move->paused_v4_settings ?? [];
        ScheduledTask::query()->whereKey($paused['tasks'] ?? [])->update(['enabled' => true]);
        ScheduledDatabaseBackup::query()->whereKey($paused['backups'] ?? [])->update(['enabled' => true]);
        if (($paused['auto_deploy'] ?? null) === true && $resource instanceof Application) {
            $resource->settings?->update(['is_auto_deploy_enabled' => true]);
        }
        $move->update(['paused_v4_settings' => null]);
    }

    /** Starts the v4 resource: a deployment of an application, the start of a database. */
    public static function startV4(Model $resource): void
    {
        if ($resource instanceof Service) {
            StartService::run($resource);

            return;
        }
        if ($resource instanceof Application) {
            queue_application_deployment(application: $resource, deployment_uuid: (string) new Cuid2, restart_only: true, no_questions_asked: true);

            return;
        }
        StartDatabase::run($resource);
    }

    /**
     * Releases the managed DNS records of the hostnames that the v4 resource no longer uses. A record whose token has
     * automatic DNS off stays at the provider, so the domain keeps working until the user changes the record.
     *
     * @param  array<int, string>  $previousHostnames
     */
    private static function releaseV4DnsRecords(ClusterMove $move, Model $resource, array $previousHostnames): void
    {
        $teamId = (int) $resource->team()->id;
        $cleanup = app(ManagedDnsRecordCleanup::class);
        foreach ($previousHostnames as $hostname) {
            try {
                $records = ManagedDnsRecord::query()->with('integrationToken')
                    ->where('team_id', $teamId)->where('name', $hostname)->get();
                $deleteRecord = $records->every(fn (ManagedDnsRecord $record): bool => $record->integrationToken?->automaticDnsEnabled() ?? true);
                $cleanup->releaseHostname($resource, $hostname, $teamId, $deleteRecord);
                if (! $deleteRecord) {
                    $move->addLog("Kept the DNS record of {$hostname}, because automatic DNS is off. Point it to the ingress servers of the cluster.");
                }
            } catch (Throwable $exception) {
                $move->addLog("The v4 DNS record of {$hostname} was not released: ".$exception->getMessage());
            }
        }
    }

    /** Moves the domains of each Compose service from the v4 resource to the services of the stack. */
    public static function moveStackDomains(ClusterMove $move, Application|Service $resource, NodeStack $stack, User $user): void
    {
        $routes = ClusterMoveStackMapper::routesByService($resource, $stack);
        $previousHostnames = array_keys(app(ResourceDnsRecords::class)->hostnameUsers($resource));
        DB::transaction(function () use ($move, $resource): void {
            $move->update(['v4_domains' => ClusterMoveStackMapper::takeV4Domains($resource)]);
        });
        self::releaseV4DnsRecords($move, $resource->refresh(), $previousHostnames);
        $workloads = $stack->workloads()->get()->keyBy('stack_service');
        foreach ($routes as $service => $serviceRoutes) {
            $workload = $workloads->get($service);
            if ($workload !== null) {
                UpdateNodeWorkloadDomains::run($workload, $serviceRoutes, $user);
                $move->addLog("Domains of {$service}: ".implode(', ', array_map(fn (array $route): string => $route['host'].$route['path'], $serviceRoutes)).'.');
            }
        }
    }

    /** Moves the domains of an application from the v4 resource to the cluster resource. */
    public static function moveDomains(ClusterMove $move, Application $application, NodeWorkload $workload, User $user): void
    {
        $fqdn = $application->fqdn;
        $routes = ClusterMoveMapper::routes($application);
        $previousHostnames = array_keys(app(ResourceDnsRecords::class)->hostnameUsers($application));
        DB::transaction(function () use ($move, $application, $fqdn): void {
            $move->update(['v4_fqdn' => $fqdn]);
            $application->update(['fqdn' => null]);
        });
        self::releaseV4DnsRecords($move, $application->refresh(), $previousHostnames);
        if ($routes !== []) {
            UpdateNodeWorkloadDomains::run($workload, $routes, $user);
        }
    }
}
