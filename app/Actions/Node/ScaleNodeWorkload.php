<?php

namespace App\Actions\Node;

use App\Enums\NodeWorkloadDesiredState;
use App\Jobs\DeployNodeWorkloadJob;
use App\Jobs\RemoveNodeWorkloadReplicaJob;
use App\Models\Node;
use App\Models\NodeWorkload;
use App\Models\User;
use App\Support\CpuArchitecture;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;
use Throwable;

/**
 * Changes the replicas of a cluster application or stack service (decision 0042): their number,
 * and the servers that the user selected for them. Each replica runs on its own server. A new
 * replica goes to the least loaded allowed server (of the selection, when there is one) and
 * deploys the deployed revision there, without a build. A replica on a server that is no longer
 * needed or selected drains first (RemoveNodeWorkloadReplicaJob). The caller authorizes `update`
 * and `deploy` on the workload; the placement checks the access grants of the user on each new
 * server, and a newly selected server needs `placeResource`.
 */
class ScaleNodeWorkload
{
    use AsAction;

    /** More replicas need Sentinel to converge the workload and to drain a removed replica. */
    public const CAPABILITIES = [SyncNodeWorkloadSet::CAPABILITY, DispatchWorkloadDeployment::ROLLING_CAPABILITY];

    public const MAX_REPLICAS = 50;

    /**
     * @param  list<string>|null  $selectedNodeUuids  The servers for the replicas; an empty list for any allowed server, null to keep the selection.
     * @param  bool  $partial  Place as many replicas as the cluster can take (a Compose `deploy.replicas`), instead of refusing. The servers page shows the missing ones.
     */
    public function handle(NodeWorkload $workload, int $replicas, User $user, ?array $selectedNodeUuids = null, bool $partial = false): NodeWorkload
    {
        if ($replicas < 1 || $replicas > self::MAX_REPLICAS) {
            throw ValidationException::withMessages(['replicas' => 'The number of replicas must be 1 to '.self::MAX_REPLICAS.'.']);
        }
        if ($replicas > 1) {
            $reason = $workload->replicasBlockedReason();
            if ($reason !== null) {
                throw ValidationException::withMessages(['replicas' => $reason]);
            }
        }
        $selection = $selectedNodeUuids === null
            ? $workload->selectedNodes()->pluck('nodes.id')->all()
            : $this->validatedSelection($workload, $selectedNodeUuids, $user);
        if ($selection !== [] && count($selection) < $replicas) {
            throw ValidationException::withMessages(['selected_server_uuids' => "Select at least {$replicas} servers, one for each replica."]);
        }

        $current = $workload->nodes()->orderBy('nodes.id')->get();
        $plan = self::plan($current, $replicas, $selection);
        $added = $this->newServers($workload, $current, $replicas - $plan['keep']->count(), $selection, $user, $partial);
        if ($replicas > 1 || $added->isNotEmpty()) {
            $this->ensureCapabilities($plan['keep']->concat($added));
        }

        DB::transaction(function () use ($workload, $replicas, $selection, $selectedNodeUuids): void {
            $workload->update(['replicas' => $replicas]);
            if ($selectedNodeUuids !== null) {
                $workload->selectedNodes()->sync($selection);
            }
        });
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

                throw ValidationException::withMessages(['replicas' => "The replica on server {$node->name} did not start: {$exception->getMessage()}"]);
            }
            if ($deployment['created']) {
                DeployNodeWorkloadJob::dispatch($deployment['operation']->id);
            }
        }
        // After the new replicas: the removal waits until they serve.
        foreach ($plan['remove'] as $node) {
            RemoveNodeWorkloadReplicaJob::dispatch($workload->id, $node->id, $user->id);
        }

        return $workload->refresh();
    }

    /**
     * Which servers keep their replica and which lose it: a server outside the selection loses it,
     * then offline servers, then the newest placements, until the number fits.
     *
     * @param  Collection<int, Node>  $current
     * @param  list<int>  $selection
     * @return array{keep: Collection<int, Node>, remove: Collection<int, Node>}
     */
    public static function plan(Collection $current, int $replicas, array $selection): array
    {
        $keep = $current
            ->filter(fn (Node $node): bool => $selection === [] || in_array($node->id, $selection, true))
            ->sortBy(fn (Node $node): array => [NotifyNodeReachability::isOffline($node) ? 1 : 0, $node->id])
            ->take(max(1, $replicas))
            ->values();

        return ['keep' => $keep, 'remove' => $current->reject(fn (Node $node): bool => $keep->contains('id', $node->id))->values()];
    }

    /** The servers of the replicas after the pending removals, for a stack deploy. @return Collection<int, Node> */
    public static function keptNodes(NodeWorkload $workload): Collection
    {
        return self::plan($workload->nodes()->orderBy('nodes.id')->get(), max(1, (int) $workload->replicas), $workload->selectedNodes()->pluck('nodes.id')->all())['keep']
            ->sortBy('id')->values();
    }

    /**
     * The selected servers: workload servers of the cluster of the workload, with a CPU
     * architecture of its image. The user needs `placeResource` on each newly selected server.
     *
     * @param  list<string>  $uuids
     * @return list<int>
     */
    private function validatedSelection(NodeWorkload $workload, array $uuids, User $user): array
    {
        $uuids = array_values(array_unique(array_map('strval', $uuids)));
        if ($uuids === []) {
            return [];
        }
        $cluster = $workload->cluster() ?? throw ValidationException::withMessages(['selected_server_uuids' => 'This application is not in a cluster.']);
        $nodes = Node::query()
            ->where('team_id', $workload->team_id)
            ->where('node_cluster_id', $cluster->id)
            ->whereIn('uuid', $uuids)
            ->get();
        $unknown = array_diff($uuids, $nodes->pluck('uuid')->all());
        if ($unknown !== []) {
            throw ValidationException::withMessages(['selected_server_uuids' => 'These servers are not in the cluster '.$cluster->name.': '.implode(', ', $unknown).'.']);
        }
        $architectures = ReadImageArchitectures::forWorkload($workload);
        $selected = $workload->selectedNodes()->pluck('nodes.id');
        foreach ($nodes as $node) {
            if (! $node->role->runsWorkloads()) {
                throw ValidationException::withMessages(['selected_server_uuids' => "Server {$node->name} does not run workloads."]);
            }
            $mismatch = CpuArchitecture::mismatch($node, $architectures);
            if ($mismatch !== null) {
                throw ValidationException::withMessages(['selected_server_uuids' => "{$mismatch} Coolify does not emulate another CPU architecture."]);
            }
            if (! $selected->contains($node->id) && ! Gate::forUser($user)->allows('placeResource', $node)) {
                throw ValidationException::withMessages(['selected_server_uuids' => "You may not place resources on server {$node->name}."]);
            }
        }

        return $nodes->pluck('id')->all();
    }

    /** @param Collection<int, Node> $nodes */
    private function ensureCapabilities(Collection $nodes): void
    {
        foreach ($nodes as $node) {
            foreach (self::CAPABILITIES as $capability) {
                if ($node->supportsCapability($capability) !== true) {
                    throw ValidationException::withMessages(['replicas' => "Server {$node->name} needs a newer Sentinel for replicas."]);
                }
            }
        }
    }

    /**
     * The least loaded allowed servers (of the selection) that do not run the workload (decision 0014 placement).
     *
     * @param  Collection<int, Node>  $current
     * @param  list<int>  $selection
     * @return Collection<int, Node>
     */
    private function newServers(NodeWorkload $workload, Collection $current, int $count, array $selection, User $user, bool $partial): Collection
    {
        $added = collect();
        if ($count < 1) {
            return $added;
        }
        $cluster = $workload->cluster() ?? throw ValidationException::withMessages(['replicas' => 'This application is not in a cluster.']);
        $revision = $workload->deployedRevision() ?? $workload->revisions()->latest('id')->first();
        $architectures = $revision === null ? null : ReadImageArchitectures::forRevision($revision);
        $unselected = $selection === [] ? [] : $cluster->nodes()->whereKeyNot($selection)->pluck('id')->all();
        for ($index = 0; $index < $count; $index++) {
            try {
                $added->push(CreateClusterDockerImageWorkload::placementNode($cluster, null, $architectures, $user, [...$current->modelKeys(), ...$added->pluck('id')->all(), ...$unselected]));
            } catch (RuntimeException $exception) {
                if ($partial) {
                    break;
                }
                $servers = $selection === [] ? 'servers of the cluster' : 'selected servers';
                throw ValidationException::withMessages(['replicas' => "No other {$servers} can run a replica, one replica on each server. {$exception->getMessage()}"]);
            }
        }

        return $added;
    }
}
