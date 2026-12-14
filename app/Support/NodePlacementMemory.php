<?php

namespace App\Support;

use App\Enums\NodeWorkloadDesiredState;
use App\Models\Node;
use App\Models\NodeOperation;
use App\Models\NodeWorkload;
use App\Models\NodeWorkloadRevision;
use App\Services\Access\AccessResolver;
use Illuminate\Support\Collection;

/**
 * The memory rule of automatic placement: a new workload goes to the Node with the most free
 * memory. Free memory is the available memory that Sentinel reported, minus a claim for each
 * workload on the Node that does not run yet. The memory of such a workload is not in the
 * Sentinel number, so without the claim a series of new workloads would all go to one Node.
 */
class NodePlacementMemory
{
    /** The claim of a workload that does not run yet and has no memory limit or reservation. */
    public const UNSTARTED_WORKLOAD_BYTES = 256 * 1024 * 1024;

    /**
     * @param  Collection<int, Node>  $nodes
     * @return array<int, array{free_bytes: ?int, available_bytes: ?int, claimed_bytes: int, unstarted_workloads: int, workloads: int}> By Node ID. `free_bytes` is null when the Node reported no memory data. `workloads` counts placements (replicas).
     */
    public static function scores(Collection $nodes): array
    {
        $scores = [];
        $moves = self::activeMoves($nodes);
        foreach ($nodes as $node) {
            // Every placement on the Node claims memory, also those that the access grants of the user hide. The relation
            // has one row for each replica, so a workload with two replicas on the Node claims two times (decision 0042).
            $workloads = app(AccessResolver::class)->withoutVisibilityScope(fn () => $node->workloads()
                ->with(['revisions' => fn ($query) => $query->latest('id')->limit(1)])
                ->get());
            $unstarted = $workloads->filter(fn (NodeWorkload $workload): bool => $workload->desired_state === NodeWorkloadDesiredState::STOPPED);
            $claimed = (int) $unstarted->sum(fn (NodeWorkload $workload): int => self::claim(data_get($workload->revisions->first()?->configuration, 'resources')));
            // A move to the Node claims memory before its target placement exists, so that the moves of one failover spread.
            foreach ($moves[$node->uuid] ?? [] as $workloadId => $resources) {
                if (! $workloads->contains('id', $workloadId)) {
                    $claimed += self::claim($resources);
                }
            }
            $available = self::availableBytes($node);
            $scores[$node->id] = [
                'free_bytes' => $available === null ? null : $available - $claimed,
                'available_bytes' => $available,
                'claimed_bytes' => $claimed,
                'unstarted_workloads' => $unstarted->count(),
                'workloads' => $workloads->count(),
            ];
        }

        return $scores;
    }

    /**
     * The Nodes with the most free memory first. Nodes without memory data come last; among equal
     * Nodes the one with fewer workloads, then the older one.
     *
     * @param  Collection<int, Node>  $nodes
     * @param  array<int, array{free_bytes: ?int, workloads: int}>  $scores  See scores().
     * @return Collection<int, Node>
     */
    public static function rank(Collection $nodes, array $scores): Collection
    {
        return $nodes->sortBy(fn (Node $node): array => [
            $scores[$node->id]['free_bytes'] === null ? 1 : 0,
            -1 * (int) $scores[$node->id]['free_bytes'],
            $scores[$node->id]['workloads'],
            $node->id,
        ])->values();
    }

    /** @param array<string, mixed>|null $resources The `resources` of a workload revision. */
    public static function claim(?array $resources): int
    {
        foreach (['memory_limit_bytes', 'memory_reservation_bytes'] as $key) {
            $bytes = (int) data_get($resources, $key, 0);
            if ($bytes > 0) {
                return $bytes;
            }
        }

        return self::UNSTARTED_WORKLOAD_BYTES;
    }

    /**
     * The workloads that unfinished moves bring to the Nodes, with the `resources` of the revision that they deploy.
     *
     * @param  Collection<int, Node>  $nodes
     * @return array<string, array<int, array<string, mixed>|null>> By target Node UUID, then by workload ID.
     */
    private static function activeMoves(Collection $nodes): array
    {
        $operations = NodeOperation::query()
            ->where('command_type', 'workload.move.v1')
            ->whereIn('status', NodeOperation::ACTIVE_MOVE_STATUSES)
            ->get(['id', 'command_type', 'node_workload_id', 'node_workload_revision_id', 'request'])
            ->filter(fn (NodeOperation $operation): bool => $nodes->contains('uuid', $operation->moveTargetUuid()));
        $entries = $operations->flatMap(fn (NodeOperation $operation): array => [
            [$operation->moveTargetUuid(), (int) $operation->node_workload_id, (int) $operation->node_workload_revision_id],
            ...array_map(fn (array $member): array => [$operation->moveTargetUuid(), (int) ($member['workload_id'] ?? 0), (int) ($member['revision_id'] ?? 0)], (array) data_get($operation->request, 'group', [])),
        ]);
        $configurations = NodeWorkloadRevision::query()->whereKey($entries->pluck(2)->filter()->unique()->all())->pluck('configuration', 'id');
        $moves = [];
        foreach ($entries as [$target, $workloadId, $revisionId]) {
            $moves[$target][$workloadId] = data_get($configurations->get($revisionId), 'resources');
        }

        return $moves;
    }

    private static function availableBytes(Node $node): ?int
    {
        $metadata = is_array($node->metadata) ? $node->metadata : [];
        $available = $metadata['memory_available_bytes'] ?? null;
        if (is_numeric($available) && (float) $available >= 0) {
            return (int) $available;
        }
        $total = $metadata['memory_bytes'] ?? null;
        $used = $metadata['memory_used_bytes'] ?? null;

        return is_numeric($total) && is_numeric($used) && (float) $total > 0 && (float) $used >= 0
            ? max(0, (int) $total - (int) $used)
            : null;
    }
}
