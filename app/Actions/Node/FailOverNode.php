<?php

namespace App\Actions\Node;

use App\Actions\Node\Build\FetchNodeImage;
use App\Actions\Node\Build\StartNodeBuild;
use App\Enums\NodeOperationStatus;
use App\Jobs\MoveNodeWorkloadJob;
use App\Jobs\SyncNodeWorkloadSetJob;
use App\Models\Node;
use App\Models\NodeBuild;
use App\Models\NodeOperation;
use App\Models\NodeWorkload;
use App\Models\NodeWorkloadRevision;
use App\Notifications\Node\Failover;
use App\Support\NodeImages;
use Illuminate\Support\Carbon;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Cache;
use Lorisleiva\Actions\Concerns\AsAction;
use Throwable;

/**
 * Automatic failover (decision 0039): moves the cluster applications and stack services without
 * volume data off a Node that stays offline, with the recovery move of decision 0014. Fencing
 * removes the old containers when the Node comes back (FenceRecoveredNodeWorkloads). A workload
 * with more than 1 replica does not move (decision 0042): its placements on the Node go, and
 * ScaleNodeWorkload places the missing replicas by the spread rule, also on servers that run one
 * already. The desired set of the Node no longer has them when it comes back.
 *
 * `nodes.failover_state` is null, `witnessed` (another Node still sees the Node, so only the
 * connection to Coolify is down; checked again after WITNESS_RECHECK_SECONDS), `running`, or
 * `done`. NotifyNodeReachability clears it when the Node reports again, except while it runs.
 */
class FailOverNode
{
    use AsAction;

    /** Automatic failover is off for now. Set to true to turn it on again. */
    public const ENABLED = false;

    public const STATE_WITNESSED = 'witnessed';

    public const STATE_RUNNING = 'running';

    public const STATE_DONE = 'done';

    /** A peer handshake younger than this proves that the Node is alive. WireGuard renews it about each 2 minutes (keepalive 25 s). */
    public const WITNESS_WINDOW_SECONDS = 180;

    /** A witnessed Node is checked again after this, so a check just before the witness window ends costs little. */
    public const WITNESS_RECHECK_SECONDS = 60;

    /** The most moves of one failover at the same time, so that many moves do not fill one target. */
    public const CONCURRENCY = 5;

    /** How long the job waits before it looks at the moves again. */
    public const POLL_SECONDS = 15;

    /** The longest a failover run lasts (FailOverNodeJob::retryUntil). A `running` state older than this is stale. */
    public const RUN_LIMIT_SECONDS = 10800;

    /** Whether the health job should queue a failover run for the Node. Only cheap checks. */
    public static function isDue(Node $node): bool
    {
        if (! self::ENABLED) {
            return false;
        }
        $cluster = $node->cluster;
        // A cluster with one Node has no witness, so it never fails over.
        if ($cluster === null || $cluster->is_failover_paused || $node->unreachable_notified_at === null || $cluster->nodes()->count() < 2) {
            return false;
        }
        if ($node->failover_state === self::STATE_RUNNING) {
            return true;
        }
        if ($node->failover_state === self::STATE_DONE || ! NotifyNodeReachability::isOffline($node)) {
            return false;
        }
        if ($node->failover_state === self::STATE_WITNESSED && $node->failover_started_at?->isAfter(now()->subSeconds(self::WITNESS_RECHECK_SECONDS))) {
            return false;
        }

        return Carbon::parse($node->unreachable_notified_at)->addSeconds($cluster->failover_delay_seconds)->isPast()
            && self::candidates($node)->isNotEmpty();
    }

    /**
     * Runs one step. Returns the seconds after which the job runs the next step, or null when the
     * failover ended or did not start.
     */
    public function handle(Node $node): ?int
    {
        if (! self::ENABLED) {
            return null;
        }
        $node->refresh();
        if ($node->failover_state !== self::STATE_RUNNING && ! $this->start($node)) {
            return null;
        }

        return $this->step($node->refresh());
    }

    /**
     * The workloads on the Node that fail over: failover on, not a database or a preview, and no
     * volume data in their volume group (decision 0024). Coolify never restores a backup (decision 0014).
     *
     * @return Collection<int, NodeWorkload>
     */
    public static function candidates(Node $node): Collection
    {
        return self::workloadsOn($node)->filter(fn (NodeWorkload $workload): bool => self::skipReason($workload) === null)->values();
    }

    /** Starts the recovery move of a workload whose rebuild ended (StartNodeBuild with `failoverSource`). */
    public static function moveAfterBuild(NodeBuild $build): void
    {
        if (! self::ENABLED) {
            return;
        }
        $source = Node::query()->find($build->failover_source_node_id);
        $workload = $build->workload;
        if ($source === null || $workload === null || ! NotifyNodeReachability::isOffline($source)
            || ! $workload->nodes()->whereKey($source->id)->exists()) {
            return;
        }
        try {
            self::move($source, $workload);
        } catch (Throwable $exception) {
            self::recordFailure($source, $workload, $exception->getMessage());
        }
    }

    /** Why a workload on the offline Node stays there, or null when it fails over. */
    private static function skipReason(NodeWorkload $workload): ?string
    {
        if ($workload->isPreview()) {
            return 'preview';
        }
        if ($workload->isDatabase()) {
            return 'A database has its data on the offline server.';
        }
        $enabled = $workload->node_stack_id !== null
            ? $workload->stack()->withoutGlobalScopes()->value('is_failover_enabled') !== false
            : $workload->is_failover_enabled !== false;
        if (! $enabled) {
            return 'Automatic failover is off.';
        }
        if ($workload->volumeGroup()->contains(fn (NodeWorkload $member): bool => $member->hasVolumesWithData())) {
            return 'It has volume data on the offline server.';
        }

        return null;
    }

    /** @return Collection<int, NodeWorkload> */
    private static function workloadsOn(Node $node): Collection
    {
        return NodeWorkload::query()
            ->withoutGlobalScopes()
            ->whereHas('nodes', fn ($nodes) => $nodes->whereKey($node->id))
            ->orderByRaw('node_stack_id is null')
            ->orderBy('id')
            ->get();
    }

    /** The witness check, then the claim of the run. */
    private function start(Node $node): bool
    {
        if (! self::isDue($node)) {
            return false;
        }
        $witness = $this->witness($node);
        if ($witness === null) {
            // Too few other Nodes answered: Coolify cannot tell a dead Node from its own isolation.
            return false;
        }
        if ($witness === true) {
            $first = $node->failover_state === null;
            Node::query()->whereKey($node->id)->update(['failover_state' => self::STATE_WITNESSED, 'failover_started_at' => now()]);
            if ($first) {
                $node->team?->notify(Failover::paused($node));
            }

            return false;
        }

        return Node::query()
            ->whereKey($node->id)
            ->where(fn ($query) => $query->whereNull('failover_state')->orWhere('failover_state', self::STATE_WITNESSED))
            ->update(['failover_state' => self::STATE_RUNNING, 'failover_started_at' => now()]) === 1;
    }

    /**
     * Whether another online Node of the cluster saw a WireGuard handshake from the Node in the
     * witness window: true (one peer sees it), false (a majority of the peers answered and none
     * sees it), or null when too few peers answered. A peer answers only when its own WireGuard
     * interface is up, its configuration is current, and it lists the Node as a peer.
     */
    private function witness(Node $node): ?bool
    {
        $cluster = $node->cluster;
        if (blank($node->wireguard_public_key)) {
            return null;
        }
        $peers = $cluster->nodes()
            ->whereKeyNot($node->id)
            ->where('is_usable', true)
            ->orderBy('id')
            ->get()
            ->filter(fn (Node $peer): bool => $peer->canReceiveNetworkCommands()
                && $peer->supportsCapability('network.wireguard.inspect.v1') === true);
        $answered = 0;
        foreach ($peers as $peer) {
            try {
                $result = InspectNodeClusterDrift::make()->runOperation($peer, 'network.wireguard.inspect.v1', [
                    'interface' => $cluster->wireguard_interface,
                    'expected_revision' => $cluster->desired_revision,
                    'expected_hash' => (string) data_get($peer->network_observed_state, 'configuration_hash', ''),
                ]);
            } catch (Throwable) {
                continue;
            }
            $entry = collect(data_get($result, 'peers', []))->firstWhere('public_key', $node->wireguard_public_key);
            // A peer with a broken interface or a drifted configuration sees no handshake from a live Node either.
            if (blank(data_get($result, 'public_key')) || data_get($result, 'drifted') !== false || $entry === null) {
                continue;
            }
            $answered++;
            $handshake = (int) data_get($entry, 'latest_handshake_unix_seconds', 0);
            // Both times come from the clock of the peer.
            $observed = intdiv((int) data_get($result, 'observed_at_unix_ms', 0), 1000);
            if ($handshake > 0 && $observed - $handshake < self::WITNESS_WINDOW_SECONDS) {
                return true;
            }
        }

        return $answered > 0 && $answered * 2 > $peers->count() ? false : null;
    }

    private function step(Node $node): ?int
    {
        $since = $node->failover_started_at ?? now();
        $moves = $this->moves($node, $since);
        $builds = NodeBuild::query()->where('failover_source_node_id', $node->id)->where('created_at', '>=', $since)->get();
        $active = $moves->filter(fn (NodeOperation $move): bool => ! $move->status->isFinal())->count()
            + $builds->filter(fn (NodeBuild $build): bool => ! $build->status->isFinal())->count();
        // The deploys of the replicas that replace lost ones (replaceReplicas()) are active work too.
        $replacedIds = array_keys(self::replaced($node));
        $active += $replacedIds === [] ? 0 : NodeOperation::query()
            ->whereIn('node_workload_id', $replacedIds)
            ->where('command_type', 'workload.deploy.v1')
            ->whereNull('requested_by_id')
            ->where('created_at', '>=', $since)
            ->get(['id', 'status'])
            ->reject(fn (NodeOperation $operation): bool => $operation->status->isFinal())
            ->count();
        $attempted = collect($replacedIds)->merge($moves->pluck('node_workload_id'))
            ->merge($moves->flatMap(fn (NodeOperation $move): array => $move->groupWorkloadIds()))
            ->merge($builds->pluck('node_workload_id'))
            ->merge(array_keys(self::failures($node)))
            ->unique();
        $pending = NotifyNodeReachability::isOffline($node) && ! $node->cluster?->is_failover_paused
            ? self::candidates($node)->reject(fn (NodeWorkload $workload): bool => $attempted->contains($workload->id))->values()
            : collect();

        $handled = 0;
        foreach ($pending->take(max(0, self::CONCURRENCY - $active)) as $workload) {
            $handled++;
            // A manual move, or the move of its volume group, is already running.
            if (NodeOperation::movingWorkloadIds([$workload->id]) !== []) {
                continue;
            }
            try {
                if ((int) $workload->replicas > 1) {
                    self::replaceReplicas($node, $workload);

                    continue;
                }
                self::startFor($node, $workload);
                $active++;
            } catch (Throwable $exception) {
                $others = $workload->nodes()->whereKeyNot($node->id)->count();
                // The other replicas keep serving (decision 0042).
                self::recordFailure($node, $workload, $exception->getMessage().($others > 0 ? " It runs with {$others} of {$workload->replicas} replicas until a server is free." : ''));
            }
        }

        // A finished rebuild starts its move in PublishBuiltRevision before the build ends, so active work covers it.
        if ($pending->count() > $handled || $active > 0) {
            return self::POLL_SECONDS;
        }
        $this->finish($node, $since);

        return null;
    }

    /**
     * Replaces the replicas of a workload with more than 1 replica on the offline Node (decision
     * 0042): new placements on the other allowed servers by the spread rule, one at a time, then
     * the placements on the Node go. They stay when no other replica would remain, so the workload
     * keeps its servers until one is free.
     */
    private static function replaceReplicas(Node $source, NodeWorkload $workload): void
    {
        $lost = $workload->nodes()->whereKey($source->id)->count();
        $added = collect();
        $error = null;
        for ($index = 0; $index < $lost; $index++) {
            try {
                $placement = ScaleNodeWorkload::make()->addReplicas($workload, 1, null, [$source->id]);
            } catch (Throwable $exception) {
                $error = $exception->getMessage();
                break;
            }
            if ($placement->isEmpty()) {
                break;
            }
            $added = $added->concat($placement);
        }
        $others = $workload->nodes()->whereKeyNot($source->id)->count();
        // Only the replaced placements go, the highest instances first. The others come back with the Node.
        $gone = $others > 0
            ? $workload->nodes()->whereKey($source->id)->orderByPivot('instance', 'desc')->get()->take($added->count())
            : collect();
        foreach ($gone as $placement) {
            ScaleNodeWorkload::detachPlacement($workload, $source, (int) $placement->pivot->instance);
        }
        if ($gone->isNotEmpty()) {
            SyncNodeWorkloadSetJob::dispatch($source->id);
            if ($workload->receivesClusterTraffic()) {
                // The addresses of the lost replicas are gone: drop their firewall allows.
                QueueNodeClusterNetworkRevision::run($source->cluster);
            }
        }
        if ($added->isNotEmpty()) {
            $replaced = self::replaced($source);
            $replaced[$workload->id] = [
                'name' => $workload->name,
                'target' => $added->map(fn (array $placement): string => ScaleNodeWorkload::placementLabel($placement['node'], $placement['instance']))->implode(', '),
            ];
            Cache::put(self::replacedKey($source), $replaced, now()->addDay());
        }
        if ($added->count() < $lost) {
            self::recordFailure($source, $workload, trim(($error ?? 'No other server can run its replicas.')." It runs with {$others} of {$workload->replicas} replicas until a server is free."));
        }
    }

    /** Starts the recovery move, or a build of the same commit when the target cannot get the local image without the offline Node. */
    private static function startFor(Node $source, NodeWorkload $workload): void
    {
        $revision = $workload->revisions()->latest('id')->firstOrFail();
        $target = self::target($source, $workload, $revision);
        if (NodeImages::isLocalImage($revision->image) && ! FetchNodeImage::hasOnlineSource($target, $revision)) {
            StartNodeBuild::run($workload, null, rebuildOf: RollbackNodeWorkload::buildOf($workload, $revision), skipDeploy: true, failoverSource: $source);

            return;
        }
        self::move($source, $workload);
    }

    private static function move(Node $source, NodeWorkload $workload): void
    {
        $revision = $workload->revisions()->latest('id')->firstOrFail();
        // A move without a user is an automatic failover (NodeOperation::isAutomaticFailover()).
        $operation = CreateMoveOperation::run($source, self::target($source, $workload, $revision), $revision, null, recovery: true);
        MoveNodeWorkloadJob::dispatch($operation->id);
    }

    /** An allowed server that does not run the workload yet, of the selection when the user selected servers (decision 0042). */
    private static function target(Node $source, NodeWorkload $workload, NodeWorkloadRevision $revision): Node
    {
        return CreateClusterDockerImageWorkload::placementNode(
            $source->cluster,
            null,
            ReadImageArchitectures::forRevision($revision),
            exceptNodeIds: [$source->id, ...$workload->nodes()->pluck('nodes.id')->all(), ...$workload->unselectedNodeIds()],
        );
    }

    /** @return Collection<int, NodeOperation> */
    private function moves(Node $node, Carbon $since): Collection
    {
        return NodeOperation::query()
            ->where('node_id', $node->id)
            ->where('command_type', 'workload.move.v1')
            ->whereNull('requested_by_id')
            ->where('created_at', '>=', $since)
            ->get();
    }

    private function finish(Node $node, Carbon $since): void
    {
        $claimed = Node::query()->whereKey($node->id)->where('failover_state', self::STATE_RUNNING)
            ->update(['failover_state' => self::STATE_DONE]);
        if ($claimed !== 1) {
            return;
        }
        $moves = $this->moves($node, $since);
        $moved = $moves
            ->filter(fn (NodeOperation $move): bool => $move->status === NodeOperationStatus::SUCCEEDED && $move->workload !== null)
            ->map(fn (NodeOperation $move): array => [
                'name' => $move->workload->name,
                'target' => (string) Node::query()->where('uuid', data_get($move->request, 'target_node_uuid'))->value('name'),
            ])->values()->all();
        // The replicas that new placements replaced (decision 0042).
        $moved = [...$moved, ...array_values(self::replaced($node))];
        $failures = self::failures($node);
        foreach ($moves as $move) {
            if ($move->status->isFinal() && $move->status !== NodeOperationStatus::SUCCEEDED && $move->workload !== null) {
                $failures[$move->workload->id] = ['name' => $move->workload->name, 'reason' => (string) ($move->error ?: 'The move failed.')];
            }
        }
        foreach (NodeBuild::query()->with('workload')->where('failover_source_node_id', $node->id)->where('created_at', '>=', $since)->get() as $build) {
            if ($build->status->isFinal() && $build->node_workload_revision_id === null && $build->workload !== null) {
                $failures[$build->workload->id] = ['name' => $build->workload->name, 'reason' => 'The build of its image failed.'];
            }
        }
        $manual = self::workloadsOn($node)
            ->reject(fn (NodeWorkload $workload): bool => isset($failures[$workload->id]) || $workload->isPreview())
            ->map(fn (NodeWorkload $workload): array => ['name' => $workload->name, 'reason' => self::skipReason($workload) ?? 'The server came back before the move.'])
            ->values()->all();
        Cache::forget(self::failureKey($node));
        Cache::forget(self::replacedKey($node));
        $node->team?->notify(Failover::finished($node, $moved, [...array_values($failures), ...$manual]));
    }

    private static function recordFailure(Node $node, NodeWorkload $workload, string $reason): void
    {
        $failures = self::failures($node);
        $failures[$workload->id] = ['name' => $workload->name, 'reason' => mb_substr($reason, 0, 500)];
        Cache::put(self::failureKey($node), $failures, now()->addDay());
    }

    /** @return array<int, array{name: string, reason: string}> */
    private static function failures(Node $node): array
    {
        return Cache::get(self::failureKey($node), []);
    }

    private static function failureKey(Node $node): string
    {
        return "node-failover-failures:{$node->id}:".($node->failover_started_at?->timestamp ?? 0);
    }

    /** @return array<int, array{name: string, target: string}> */
    private static function replaced(Node $node): array
    {
        return Cache::get(self::replacedKey($node), []);
    }

    private static function replacedKey(Node $node): string
    {
        return "node-failover-replicas:{$node->id}:".($node->failover_started_at?->timestamp ?? 0);
    }
}
