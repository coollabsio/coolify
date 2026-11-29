<?php

namespace App\Support;

use App\Enums\NodeWorkloadDesiredState;
use App\Models\Node;
use App\Models\NodeWorkload;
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
     * @return array<int, array{free_bytes: ?int, available_bytes: ?int, claimed_bytes: int, unstarted_workloads: int, workloads: int}> By Node ID. `free_bytes` is null when the Node reported no memory data.
     */
    public static function scores(Collection $nodes): array
    {
        $scores = [];
        foreach ($nodes as $node) {
            // Every workload on the Node claims memory, also those that the access grants of the user hide.
            $workloads = app(AccessResolver::class)->withoutVisibilityScope(fn () => $node->workloads()
                ->with(['revisions' => fn ($query) => $query->latest('id')->limit(1)])
                ->get());
            $unstarted = $workloads->filter(fn (NodeWorkload $workload): bool => $workload->desired_state === NodeWorkloadDesiredState::STOPPED);
            $claimed = (int) $unstarted->sum(fn (NodeWorkload $workload): int => self::claim(data_get($workload->revisions->first()?->configuration, 'resources')));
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
