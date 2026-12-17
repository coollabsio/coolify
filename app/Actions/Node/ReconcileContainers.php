<?php

namespace App\Actions\Node;

use App\Enums\NodeContainerManagementState;
use App\Models\InstanceSettings;
use App\Models\Node;
use App\Models\NodeContainer;
use App\Models\NodeWorkload;
use App\Models\NodeWorkloadRevision;
use Carbon\CarbonInterface;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Validator;
use Lorisleiva\Actions\Concerns\AsAction;

class ReconcileContainers
{
    use AsAction;

    /**
     * Returns false when the snapshot is older than the stored inventory and was skipped.
     *
     * @param  list<array<string, mixed>>  $observations
     * @param  list<string>|null  $volumeNames  Coolify volume names of the same snapshot; null when Sentinel does not report volumes.
     */
    public function handle(Node $node, array $observations, ?CarbonInterface $snapshotObservedAt = null, ?array $volumeNames = null): bool
    {
        $containers = Validator::make(['containers' => $observations], [
            'containers' => ['array'],
            'containers.*.runtime_id' => ['required', 'string', 'max:128', 'distinct'],
            'containers.*.name' => ['required', 'string', 'max:255'],
            'containers.*.image' => ['required', 'string', 'max:2048'],
            'containers.*.state' => ['required', 'string', 'max:100'],
            'containers.*.health_status' => ['nullable', 'string', 'max:100'],
            'containers.*.restart_count' => ['nullable', 'integer', 'min:0'],
            'containers.*.exit_code' => ['nullable', 'integer'],
            'containers.*.ports' => ['nullable', 'array'],
            'containers.*.labels' => ['present', 'array'],
            'containers.*.labels.*' => ['nullable', 'string', 'max:4096'],
            'containers.*.created_at' => ['nullable', 'date'],
            'containers.*.started_at' => ['nullable', 'date'],
            'containers.*.observed_at' => ['required', 'date'],
        ])->validate()['containers'];

        return DB::transaction(function () use ($node, $containers, $snapshotObservedAt, $volumeNames): bool {
            if ($snapshotObservedAt !== null) {
                $locked = Node::query()->lockForUpdate()->findOrFail($node->id);
                $storedObservedAt = data_get($locked->metadata, 'container_inventory_observed_at');
                // The times come from the Node clock. A stored time after the time of Coolify means that the
                // clock of the Node stepped back, so the stored time cannot order the snapshots any more.
                if (is_string($storedObservedAt) && Carbon::parse($storedObservedAt)->greaterThan($snapshotObservedAt) && ! Carbon::parse($storedObservedAt)->isFuture()) {
                    return false;
                }
            }
            $runtimeIds = [];

            foreach ($containers as $container) {
                $runtimeIds[] = $container['runtime_id'];
                $ownership = $this->resolveOwnership($node, $container['labels']);

                NodeContainer::query()->updateOrCreate(
                    ['node_id' => $node->id, 'runtime_id' => $container['runtime_id']],
                    [
                        'node_workload_id' => $ownership['workload']?->id,
                        'node_workload_revision_id' => $ownership['revision']?->id,
                        'name' => $container['name'],
                        'image' => $container['image'],
                        'state' => $container['state'],
                        'health_status' => $container['health_status'] ?? null,
                        'restart_count' => $container['restart_count'] ?? null,
                        'exit_code' => $container['exit_code'] ?? null,
                        'ports' => $container['ports'] ?? null,
                        'labels' => $container['labels'],
                        'management_state' => $ownership['state'],
                        'is_managed' => $ownership['state'] === NodeContainerManagementState::MANAGED,
                        'runtime_created_at' => isset($container['created_at']) ? Carbon::parse($container['created_at']) : null,
                        'runtime_started_at' => isset($container['started_at']) ? Carbon::parse($container['started_at']) : null,
                        'observed_at' => Carbon::parse($container['observed_at']),
                    ],
                );
            }

            $missing = NodeContainer::query()->where('node_id', $node->id);
            if ($runtimeIds !== []) {
                $missing->whereNotIn('runtime_id', $runtimeIds);
            }
            $missing->delete();

            if ($snapshotObservedAt !== null) {
                $node->mergeMetadata(
                    ['container_inventory_observed_at' => $snapshotObservedAt->toIso8601String()],
                    ['volume_inventory' => $volumeNames],
                );
            }

            return true;
        });
    }

    /**
     * @param  array<string, mixed>  $labels
     * @return array{state: NodeContainerManagementState, workload: ?NodeWorkload, revision: ?NodeWorkloadRevision}
     */
    private function resolveOwnership(Node $node, array $labels): array
    {
        $hasCoolifyLabels = collect(array_keys($labels))->contains(
            fn (string $key): bool => str_starts_with($key, 'coolify.'),
        );
        if (! $hasCoolifyLabels) {
            return $this->ownership(NodeContainerManagementState::EXTERNAL);
        }

        if (($labels['coolify.managed'] ?? null) !== 'true'
            || ($labels['coolify.instance'] ?? null) !== InstanceSettings::get()->ensureInstanceUuid()) {
            return $this->ownership(NodeContainerManagementState::UNRECOGNIZED);
        }

        // `coolify.workload` is the set ID of the placement: `<uuid>`, or `<uuid>-<n>` for instance n (decision 0042).
        [$uuid, $instance] = NodeWorkload::parseSetId((string) ($labels['coolify.workload'] ?? ''));
        $replicaOf = $labels['coolify.replica-of'] ?? null;
        if ($instance > 1 && $replicaOf !== $uuid) {
            return $this->ownership(NodeContainerManagementState::UNRECOGNIZED);
        }
        $workload = NodeWorkload::query()
            ->where('uuid', $uuid)
            ->where('team_id', $node->team_id)
            ->whereHas('nodes', fn ($query) => $query->whereKey($node->id)->where('node_workload_nodes.instance', $instance))
            ->first();
        if ($workload === null) {
            return $this->ownership(NodeContainerManagementState::UNRECOGNIZED);
        }

        $revision = NodeWorkloadRevision::query()
            ->where('uuid', $labels['coolify.revision'] ?? null)
            ->where('node_workload_id', $workload->id)
            ->first();
        if ($revision === null) {
            return $this->ownership(NodeContainerManagementState::UNRECOGNIZED);
        }

        return $this->ownership(NodeContainerManagementState::MANAGED, $workload, $revision);
    }

    /** @return array{state: NodeContainerManagementState, workload: ?NodeWorkload, revision: ?NodeWorkloadRevision} */
    private function ownership(
        NodeContainerManagementState $state,
        ?NodeWorkload $workload = null,
        ?NodeWorkloadRevision $revision = null,
    ): array {
        return compact('state', 'workload', 'revision');
    }
}
