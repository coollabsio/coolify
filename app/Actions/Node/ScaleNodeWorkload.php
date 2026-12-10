<?php

namespace App\Actions\Node;

use App\Enums\NodeWorkloadDesiredState;
use App\Jobs\DeployNodeWorkloadJob;
use App\Jobs\RemoveNodeWorkloadReplicaJob;
use App\Models\Node;
use App\Models\NodeWorkload;
use App\Models\User;
use Illuminate\Support\Collection;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;
use Throwable;

/**
 * Changes the number of replicas of a cluster application (decision 0042). Each replica runs on
 * its own server. A new replica goes to the least loaded allowed server and deploys the current
 * revision there, without a build. A removed replica drains first (RemoveNodeWorkloadReplicaJob).
 * The caller authorizes `update` and `deploy` on the workload; the placement checks the access
 * grants of the user on each new server.
 */
class ScaleNodeWorkload
{
    use AsAction;

    /** More replicas need Sentinel to converge the workload and to drain a removed replica. */
    public const CAPABILITIES = [SyncNodeWorkloadSet::CAPABILITY, DispatchWorkloadDeployment::ROLLING_CAPABILITY];

    public const MAX_REPLICAS = 50;

    public function handle(NodeWorkload $workload, int $replicas, User $user): NodeWorkload
    {
        if ($replicas < 1 || $replicas > self::MAX_REPLICAS) {
            throw ValidationException::withMessages(['replicas' => 'The number of replicas must be 1 to '.self::MAX_REPLICAS.'.']);
        }
        $current = $workload->nodes()->orderBy('nodes.id')->get();
        if ($replicas > 1) {
            $reason = $workload->replicasBlockedReason();
            if ($reason !== null) {
                throw ValidationException::withMessages(['replicas' => $reason]);
            }
            $this->ensureCapabilities($current);
        }
        $added = $replicas > $current->count() ? $this->newServers($workload, $current, $replicas - $current->count(), $user) : collect();

        $workload->update(['replicas' => $replicas]);
        $revision = $workload->desired_state === NodeWorkloadDesiredState::RUNNING ? $workload->deployedRevision() : null;
        foreach ($added as $node) {
            $node->workloads()->attach($workload);
            if ($revision === null) {
                continue;
            }
            try {
                // The deploy assigns the address of the replica and waits for its network revision (DispatchWorkloadDeployment::prepare()).
                $deployment = CreateDeploymentOperation::run($node, $revision, $user, 'missing');
            } catch (Throwable $exception) {
                $node->workloads()->detach($workload);
                $workload->update(['replicas' => $workload->nodes()->count()]);

                throw ValidationException::withMessages(['replicas' => "The replica on server {$node->name} did not start: {$exception->getMessage()}"]);
            }
            if ($deployment['created']) {
                DeployNodeWorkloadJob::dispatch($deployment['operation']->id);
            }
        }
        foreach ($this->serversToRemove($current, $replicas) as $node) {
            RemoveNodeWorkloadReplicaJob::dispatch($workload->id, $node->id, $user->id);
        }

        return $workload->refresh();
    }

    /** @param Collection<int, Node> $nodes */
    private function ensureCapabilities(Collection $nodes): void
    {
        foreach ($nodes as $node) {
            foreach (self::CAPABILITIES as $capability) {
                if ($node->supportsCapability($capability) !== true) {
                    throw ValidationException::withMessages(['replicas' => "Server {$node->name} needs a newer Sentinel for more than 1 replica."]);
                }
            }
        }
    }

    /**
     * The least loaded allowed servers that do not run the workload (decision 0014 placement).
     *
     * @param  Collection<int, Node>  $current
     * @return Collection<int, Node>
     */
    private function newServers(NodeWorkload $workload, Collection $current, int $count, User $user): Collection
    {
        $cluster = $workload->cluster() ?? throw ValidationException::withMessages(['replicas' => 'This application is not in a cluster.']);
        $revision = $workload->deployedRevision() ?? $workload->revisions()->latest('id')->first();
        $architectures = $revision === null ? null : ReadImageArchitectures::forRevision($revision);
        $added = collect();
        for ($index = 0; $index < $count; $index++) {
            try {
                $node = CreateClusterDockerImageWorkload::placementNode($cluster, null, $architectures, $user, [...$current->modelKeys(), ...$added->pluck('id')->all()]);
            } catch (RuntimeException $exception) {
                $available = $current->count() + $added->count();
                throw ValidationException::withMessages(['replicas' => "Only {$available} servers of the cluster can run this application, one replica on each server. {$exception->getMessage()}"]);
            }
            $this->ensureCapabilities(collect([$node]));
            $added->push($node);
        }

        return $added;
    }

    /**
     * Offline servers first, then the newest placements.
     *
     * @param  Collection<int, Node>  $current
     * @return Collection<int, Node>
     */
    private function serversToRemove(Collection $current, int $replicas): Collection
    {
        if ($current->count() <= $replicas) {
            return collect();
        }

        return $current
            ->sortBy(fn (Node $node): array => [NotifyNodeReachability::isOffline($node) ? 0 : 1, -$node->id])
            ->take($current->count() - $replicas)
            ->values();
    }
}
