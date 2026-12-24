<?php

namespace App\Jobs;

use App\Actions\Node\Build\StartNodeBuild;
use App\Actions\Node\DeployNodeStack;
use App\Actions\Node\DeployNodeWorkload;
use App\Actions\Node\MoveV4ResourceToCluster;
use App\Actions\Node\RollOutNodeWorkload;
use App\Enums\NodeBuildStatus;
use App\Enums\NodeOperationStatus;
use App\Models\Application;
use App\Models\ClusterMove;
use App\Models\NodeBuild;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use App\Models\Server;
use App\Models\Service;
use App\Services\ClusterMove\ClusterMoveCertificates;
use App\Services\ClusterMove\ClusterMoveDataCopier;
use App\Services\ClusterMove\ClusterMoveForward;
use App\Services\ClusterMove\ClusterMoveMapper;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Queue\Queueable;
use Illuminate\Support\Sleep;
use Illuminate\Support\Str;
use RuntimeException;
use Throwable;

/**
 * Runs the steps of a move to a cluster (decision 0041): the build of a Git application and the first
 * data copy while the v4 resource runs, the stop of the v4 resource, the second copy, the deploy of
 * the cluster resource until it is healthy, the move of the domains, and the copy of their certificates
 * from the v4 proxy, and the forward from the v4 proxy to the cluster until DNS changes. A failure before the domains move starts the v4 resource
 * again; the cluster resource stays, stopped or failed, for the user to look at or delete.
 */
class MoveV4ResourceToClusterJob implements ShouldQueue
{
    use Queueable;

    public int $tries = 1;

    public int $timeout = 4 * 3600;

    /** The longest time from the deploy until the cluster resource is healthy, a build included. */
    public const HEALTHY_SECONDS = 1800;

    public const POLL_SECONDS = 5;

    public function __construct(public int $moveId)
    {
        $this->onQueue('high');
    }

    public function handle(): void
    {
        $move = ClusterMove::query()->find($this->moveId);
        $resource = $move?->source;
        $workload = $move?->workload;
        $stack = $move?->stack;
        $user = $move?->requestedBy;
        if ($move === null || ! $move->isRunning()) {
            return;
        }
        $server = $resource?->destination?->server;
        if ($resource === null || ($workload === null && $stack === null) || $user === null || ! $server instanceof Server) {
            $this->failMove($move, null, 'The v4 resource, the cluster resource, or the user of the move no longer exists.');

            return;
        }

        $stopped = false;
        try {
            $copier = app(ClusterMoveDataCopier::class);
            $log = fn (string $line) => $move->addLog($line);
            // A Git application builds its image while the v4 resource runs, so the build is not downtime.
            // A stack builds its services in its deploy.
            $build = $workload?->buildsFromSource() ? StartNodeBuild::run($workload, $user, skipDeploy: true) : null;
            if ($build !== null) {
                $move->addLog('Building the image while the v4 resource runs.');
            }
            $this->step($move, 'copying', 'First copy of the data while the v4 resource runs.');
            $pairs = ClusterMoveMapper::dataPairs($move, $resource);
            $copier->copy($move, $server, $pairs, $log);
            if ($build !== null) {
                $this->step($move, 'building', 'Waiting for the build of the image.');
                $build = $this->waitForBuild($build);
            }

            $this->step($move, 'stopping', 'Stopping the v4 resource. The downtime starts.');
            MoveV4ResourceToCluster::stopV4($move, $resource);
            $stopped = true;

            $this->step($move, 'final_copy', 'Second copy of the data.');
            $copier->copy($move, $server, $pairs, $log);

            $this->step($move, 'deploying', 'Deploying the cluster resource.');
            if ($stack !== null) {
                DeployNodeStack::run($stack, $user);
                $this->waitUntilStackDeployed($stack);
            } elseif ($build !== null) {
                RollOutNodeWorkload::run($build->revision, RollOutNodeWorkload::placements($workload->id), $user, 'missing', (string) Str::uuid());
            } else {
                DeployNodeWorkload::run($workload, $user);
            }
            if ($workload !== null) {
                $this->waitUntilHealthy($workload->refresh());
            }
        } catch (Throwable $exception) {
            $this->failMove($move, $stopped ? $resource : null, $exception->getMessage());

            return;
        } finally {
            ClusterMoveDataCopier::deleteArchives($move);
        }

        try {
            if ($stack !== null && ($resource instanceof Application || $resource instanceof Service)) {
                $this->step($move, 'domains', 'Moving the domains to the services of the stack.');
                MoveV4ResourceToCluster::moveStackDomains($move, $resource, $stack, $user);
            } elseif ($resource instanceof Application && $workload !== null) {
                $this->step($move, 'domains', 'Moving the domains to the cluster resource.');
                MoveV4ResourceToCluster::moveDomains($move, $resource, $workload, $user);
            }
        } catch (Throwable $exception) {
            // The cluster resource runs and the v4 resource is stopped; the user sets the domains by hand.
            $move->addLog('The domains could not move: '.$exception->getMessage().' Set them on the Domains page of the cluster resource.');
        }
        try {
            ClusterMoveCertificates::copy($move, $server);
        } catch (Throwable $exception) {
            $move->addLog('The certificates could not be copied from the v4 proxy: '.$exception->getMessage().' The cluster orders them when DNS points to an ingress server.');
        }
        $move->update([
            'status' => ClusterMove::COMPLETED,
            'step' => null,
            'completed_at' => now(),
            'purge_after' => now()->addDays(ClusterMove::KEEP_DAYS),
        ]);
        $move->addLog('The move finished. The v4 resource stays stopped for '.ClusterMove::KEEP_DAYS.' days; Move back starts it again.');
        try {
            ClusterMoveForward::start($move);
        } catch (Throwable $exception) {
            $move->addLog('The v4 proxy could not forward the domains: '.$exception->getMessage().' Coolify tries again in 10 minutes.');
        }
    }

    private function step(ClusterMove $move, string $step, string $line): void
    {
        $move->update(['step' => $step]);
        $move->addLog($line);
    }

    /** Waits until each service of the stack reached its `depends_on` condition (DeployNodeStackJob). */
    private function waitUntilStackDeployed(NodeStack $stack): void
    {
        $deadline = now()->addSeconds(self::HEALTHY_SECONDS);
        while (now()->lt($deadline)) {
            $stack->refresh();
            if ($stack->deploy_status === 'deployed') {
                return;
            }
            if ($stack->deploy_status === 'failed') {
                throw new RuntimeException('The deploy of the stack failed: '.(filled($stack->deploy_error) ? (string) $stack->deploy_error : 'no reason reported').'.');
            }
            Sleep::for(self::POLL_SECONDS)->seconds();
        }

        throw new RuntimeException('The stack was not deployed within '.(self::HEALTHY_SECONDS / 60).' minutes.');
    }

    /** Waits until the build has published its revision. Fails when the build fails. */
    private function waitForBuild(NodeBuild $build): NodeBuild
    {
        $deadline = now()->addSeconds(self::HEALTHY_SECONDS);
        while (now()->lt($deadline)) {
            $build->refresh();
            if ($build->status === NodeBuildStatus::SUCCEEDED && $build->revision !== null) {
                return $build;
            }
            if (in_array($build->status, [NodeBuildStatus::FAILED, NodeBuildStatus::CANCELLED], true)) {
                throw new RuntimeException('The build of the cluster resource failed: '.(filled($build->error) ? (string) $build->error : 'no reason reported').'. Open its build log.');
            }
            Sleep::for(self::POLL_SECONDS)->seconds();
        }

        throw new RuntimeException('The build of the cluster resource did not finish within '.(self::HEALTHY_SECONDS / 60).' minutes.');
    }

    /**
     * Waits until the cluster resource runs and its health check, if any, passes. Fails when the
     * build or the deploy fails.
     */
    private function waitUntilHealthy(NodeWorkload $workload): void
    {
        $deadline = now()->addSeconds(self::HEALTHY_SECONDS);
        while (now()->lt($deadline)) {
            $status = $workload->statusSummary();
            if (in_array($status, ['running', 'running:healthy'], true)) {
                return;
            }
            $build = $workload->builds()->latest('id')->first();
            if ($build !== null && in_array($build->status, [NodeBuildStatus::FAILED, NodeBuildStatus::CANCELLED], true)) {
                throw new RuntimeException('The build of the cluster resource failed. Open its build log.');
            }
            $operation = $workload->operations()->where('command_type', 'workload.deploy.v1')->latest('id')->first();
            if ($operation !== null && in_array($operation->status, [NodeOperationStatus::FAILED, NodeOperationStatus::TIMED_OUT, NodeOperationStatus::CANCELLED], true)) {
                throw new RuntimeException('The deploy of the cluster resource failed: '.(filled($operation->error) ? (string) $operation->error : 'no reason reported').'.');
            }
            Sleep::for(self::POLL_SECONDS)->seconds();
        }

        throw new RuntimeException('The cluster resource did not become healthy within '.(self::HEALTHY_SECONDS / 60).' minutes.');
    }

    /** Records the failure and starts the v4 resource again when the move stopped it. */
    private function failMove(ClusterMove $move, ?Model $stoppedResource, string $error): void
    {
        $move->update(['status' => ClusterMove::FAILED, 'error' => $error]);
        $move->addLog('The move failed: '.$error);
        $move->addLog('The cluster resource stays, stopped. Delete it before you start the move again.');
        if ($stoppedResource === null) {
            return;
        }
        try {
            MoveV4ResourceToCluster::resumeV4Schedules($move, $stoppedResource);
            MoveV4ResourceToCluster::startV4($stoppedResource);
            $move->addLog('Started the v4 resource again.');
        } catch (Throwable $exception) {
            $move->addLog('The v4 resource could not start again: '.$exception->getMessage());
        }
    }

    public function failed(?Throwable $exception): void
    {
        $move = ClusterMove::query()->find($this->moveId);
        if ($move === null || ! $move->isRunning()) {
            return;
        }
        ClusterMoveDataCopier::deleteArchives($move);
        $stopped = in_array($move->step, ['final_copy', 'deploying'], true) ? $move->source : null;
        $this->failMove($move, $stopped, $exception?->getMessage() ?? 'The move worker stopped.');
    }
}
