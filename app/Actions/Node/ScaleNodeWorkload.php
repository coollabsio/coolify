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
 * and the servers that the user selected for them. A replica is a placement `(Node, instance)`:
 * a row of `node_workload_nodes`, with the instance 1, 2, ... on each Node. A new replica goes to
 * the allowed server (of the selection, when there is one) with the fewest replicas of the
 * workload, the least loaded one on a tie, so the replicas spread over the servers first and a
 * server gets a second one only when each allowed server runs one. It deploys the deployed
 * revision there, without a build. A replica that is no longer needed or on a server that is no
 * longer selected drains first (RemoveNodeWorkloadReplicaJob). The caller authorizes `update` and
 * `deploy` on the workload; the placement checks the access grants of the user on each new
 * server, and a newly selected server needs `placeResource`.
 */
class ScaleNodeWorkload
{
    use AsAction;

    /** More replicas need Sentinel to converge the workload and to drain a removed replica. */
    public const CAPABILITIES = [SyncNodeWorkloadSet::CAPABILITY, DispatchWorkloadDeployment::ROLLING_CAPABILITY];

    public const MAX_REPLICAS = 50;

    /**
     * @param  User|null  $user  Null for an automatic failover: no access grants apply.
     * @param  list<string>|null  $selectedNodeUuids  The servers for the replicas; an empty list for any allowed server, null to keep the selection.
     * @param  bool  $partial  Place as many replicas as the cluster can take (a Compose `deploy.replicas`), instead of refusing. The servers page shows the missing ones.
     */
    public function handle(NodeWorkload $workload, int $replicas, ?User $user, ?array $selectedNodeUuids = null, bool $partial = false): NodeWorkload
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

        $current = self::placements($workload);
        $plan = self::plan($current, $replicas, $selection);
        $added = $this->newPlacements($workload, $current, $plan['keep'], $replicas - $plan['keep']->count(), $selection, $user, $partial);
        if ($replicas > 1 || $added->isNotEmpty()) {
            $this->ensureCapabilities($plan['keep']->concat($added->pluck('node')));
        }

        DB::transaction(function () use ($workload, $replicas, $selection, $selectedNodeUuids): void {
            $workload->update(['replicas' => $replicas]);
            if ($selectedNodeUuids !== null) {
                $workload->selectedNodes()->sync($selection);
            }
        });
        $this->attachAndDeploy($workload, $added, $user);
        // After the new replicas: the removal waits until they serve.
        foreach ($plan['remove'] as $placement) {
            RemoveNodeWorkloadReplicaJob::dispatch($workload->id, $placement->id, $user?->id, (int) $placement->pivot->instance);
        }

        return $workload->refresh();
    }

    /**
     * Places up to `$count` more replicas by the spread rule, without the servers in
     * `$exceptNodeIds`, and deploys them. The number of replicas does not change: an automatic
     * failover replaces the replicas of an offline server with it. Returns the new placements;
     * fewer than `$count` when no other server can take one.
     *
     * @param  list<int>  $exceptNodeIds
     * @return Collection<int, array{node: Node, instance: int}>
     */
    public function addReplicas(NodeWorkload $workload, int $count, ?User $user, array $exceptNodeIds = []): Collection
    {
        $current = self::placements($workload);
        $added = $this->newPlacements($workload, $current, $current, $count, $workload->selectedNodes()->pluck('nodes.id')->all(), $user, true, $exceptNodeIds);
        $this->ensureCapabilities($added->pluck('node'));
        $this->attachAndDeploy($workload, $added, $user);

        return $added;
    }

    /**
     * The placements of the workload: one Node model for each replica, with `pivot->instance`.
     *
     * @return Collection<int, Node>
     */
    public static function placements(NodeWorkload $workload): Collection
    {
        return $workload->nodes()->orderBy('nodes.id')->orderByPivot('instance')->get();
    }

    /** The identity of a placement: `<node id>:<instance>`. */
    public static function placementKey(Node $placement): string
    {
        return $placement->id.':'.(int) $placement->pivot->instance;
    }

    /** The name of a replica in messages: the server, with `#n` for an instance above 1. */
    public static function placementLabel(Node $node, int $instance): string
    {
        return $instance > 1 ? "{$node->name} #{$instance}" : $node->name;
    }

    /**
     * One row for each replica, by server name and instance, labelled with the server and `#n` when
     * the server runs more than one replica, for the logs and metrics (decision 0042).
     *
     * @param  Collection<int, Node>  $placements  See placements().
     * @return list<array{node: Node, instance: int, label: string}>
     */
    public static function labelledPlacements(Collection $placements): array
    {
        $perServer = $placements->countBy('id');

        return $placements
            ->sortBy(fn (Node $placement): array => [$placement->name, $placement->id, (int) $placement->pivot->instance])
            ->map(fn (Node $placement): array => [
                'node' => $placement,
                'instance' => (int) $placement->pivot->instance,
                'label' => $perServer->get($placement->id) > 1 ? $placement->name.' #'.(int) $placement->pivot->instance : $placement->name,
            ])
            ->values()
            ->all();
    }

    /** Removes one placement, and only that one: the other instances of the workload on the Node stay. */
    public static function detachPlacement(NodeWorkload $workload, Node $node, int $instance): int
    {
        return $workload->nodes()->wherePivot('instance', $instance)->detach($node->id);
    }

    /**
     * Which placements stay and which go: a placement outside the selection goes, then those on
     * offline servers, then the highest instance on the server with the most instances, then the
     * newest, until the number fits. So the instances of a server stay 1..k.
     *
     * @param  Collection<int, Node>  $current  See placements().
     * @param  list<int>  $selection
     * @return array{keep: Collection<int, Node>, remove: Collection<int, Node>}
     */
    public static function plan(Collection $current, int $replicas, array $selection): array
    {
        [$keep, $remove] = $current->partition(fn (Node $placement): bool => $selection === [] || in_array($placement->id, $selection, true));
        $keep = $keep->values();
        $remove = $remove->values();
        while ($keep->count() > max(1, $replicas)) {
            $perNode = $keep->countBy('id');
            $victim = $keep->sortByDesc(fn (Node $placement): array => [
                NotifyNodeReachability::isOffline($placement) ? 1 : 0,
                $perNode->get($placement->id),
                (int) $placement->pivot->instance,
                (string) $placement->pivot->created_at,
                $placement->id,
            ])->first();
            $remove->push($victim);
            $keep = $keep->reject(fn (Node $placement): bool => self::placementKey($placement) === self::placementKey($victim))->values();
        }

        return ['keep' => $keep, 'remove' => $remove];
    }

    /** The placements of the replicas after the pending removals, for a stack deploy. @return Collection<int, Node> */
    public static function keptPlacements(NodeWorkload $workload): Collection
    {
        return self::plan(self::placements($workload), max(1, (int) $workload->replicas), $workload->selectedNodes()->pluck('nodes.id')->all())['keep']
            ->sortBy(fn (Node $placement): array => [$placement->id, (int) $placement->pivot->instance])->values();
    }

    /**
     * The selected servers: workload servers of the cluster of the workload, with a CPU
     * architecture of its image. The user needs `placeResource` on each newly selected server.
     *
     * @param  list<string>  $uuids
     * @return list<int>
     */
    private function validatedSelection(NodeWorkload $workload, array $uuids, ?User $user): array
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
            if (! $selected->contains($node->id) && ($user === null || ! Gate::forUser($user)->allows('placeResource', $node))) {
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
     * The servers for `$count` new replicas by the spread rule (decision 0042): the allowed server
     * (of the selection) with the fewest replicas of the workload, the least loaded one on a tie
     * (decision 0014 placement). A server that runs one already takes another only with
     * `workload.instances.v1`. Each new replica gets the smallest instance number that its server
     * does not use.
     *
     * @param  Collection<int, Node>  $current  Every placement, also those that go.
     * @param  Collection<int, Node>  $keep  The placements that stay.
     * @param  list<int>  $selection
     * @param  list<int>  $exceptNodeIds
     * @return Collection<int, array{node: Node, instance: int}>
     */
    private function newPlacements(NodeWorkload $workload, Collection $current, Collection $keep, int $count, array $selection, ?User $user, bool $partial, array $exceptNodeIds = []): Collection
    {
        $added = collect();
        if ($count < 1) {
            return $added;
        }
        $cluster = $workload->cluster() ?? throw ValidationException::withMessages(['replicas' => 'This application is not in a cluster.']);
        $revision = $workload->deployedRevision() ?? $workload->revisions()->latest('id')->first();
        $architectures = $revision === null ? null : ReadImageArchitectures::forRevision($revision);
        $unselected = $selection === [] ? [] : $cluster->nodes()->whereKeyNot($selection)->pluck('id')->all();
        $perNode = $keep->countBy('id')->all();
        $usedInstances = $current->groupBy('id')->map(fn (Collection $placements): array => $placements->map(fn (Node $placement): int => (int) $placement->pivot->instance)->all())->all();
        $nodes = $current->keyBy('id');
        for ($index = 0; $index < $count; $index++) {
            // A server that runs a replica already needs Sentinel with `coolify.replica-of` for another one.
            $cannotStack = $nodes->filter(fn (Node $node): bool => ($perNode[$node->id] ?? 0) > 0
                && $node->supportsCapability(DispatchWorkloadDeployment::INSTANCES_CAPABILITY) !== true);
            try {
                $node = CreateClusterDockerImageWorkload::placementNode($cluster, null, $architectures, $user, [...$unselected, ...$exceptNodeIds, ...$cannotStack->keys()->all()], $perNode, $revision);
            } catch (RuntimeException $exception) {
                if ($partial) {
                    break;
                }
                $servers = $selection === [] ? 'server of the cluster' : 'selected server';
                $sentinel = $cannotStack->isEmpty() ? '' : ' '.$cannotStack->pluck('name')->sort()->implode(', ').' '.($cannotStack->count() === 1 ? 'runs' : 'run').' a replica already and '.($cannotStack->count() === 1 ? 'needs' : 'need').' a newer Sentinel for more than one replica on a server.';
                throw ValidationException::withMessages(['replicas' => "No {$servers} can run another replica. {$exception->getMessage()}{$sentinel}"]);
            }
            $used = $usedInstances[$node->id] ?? [];
            $instance = 1;
            while (in_array($instance, $used, true)) {
                $instance++;
            }
            $usedInstances[$node->id] = [...$used, $instance];
            $perNode[$node->id] = ($perNode[$node->id] ?? 0) + 1;
            $nodes->put($node->id, $node);
            $added->push(['node' => $node, 'instance' => $instance]);
        }

        return $added;
    }

    /**
     * Attaches the new placements and deploys the revision on each, when the workload runs.
     *
     * @param  Collection<int, array{node: Node, instance: int}>  $added
     */
    private function attachAndDeploy(NodeWorkload $workload, Collection $added, ?User $user): void
    {
        $revision = $workload->desired_state === NodeWorkloadDesiredState::RUNNING ? $workload->deployedRevision() : null;
        foreach ($added as ['node' => $node, 'instance' => $instance]) {
            $node->workloads()->attach($workload, ['instance' => $instance]);
            if ($revision === null) {
                continue;
            }
            try {
                // The deploy assigns the address of the replica and waits for its network revision (DispatchWorkloadDeployment::prepare()).
                $deployment = CreateDeploymentOperation::run($node, $revision, $user, 'missing', instance: $instance);
            } catch (Throwable $exception) {
                self::detachPlacement($workload, $node, $instance);

                throw ValidationException::withMessages(['replicas' => 'The replica on server '.self::placementLabel($node, $instance)." did not start: {$exception->getMessage()}"]);
            }
            if ($deployment['created']) {
                DeployNodeWorkloadJob::dispatch($deployment['operation']->id);
            }
        }
    }
}
