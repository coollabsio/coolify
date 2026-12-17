<?php

namespace App\Actions\Node;

use App\Jobs\DeployNodeWorkloadJob;
use App\Models\Node;
use App\Models\NodeOperation;
use App\Models\NodeWorkloadRevision;
use App\Models\User;
use Illuminate\Support\Facades\DB;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Deploys a revision on the replicas of a workload one at a time (decision 0042). A replica is a
 * placement `[node_id, instance]`. It creates the deployment of the first placement only. The
 * deployment keeps the other placements in its request (`rollout_placements`), and
 * TransitionOperation continues on the next placement when it succeeded.
 * When a replica does not get healthy, the rollout stops: the other replicas keep the previous
 * revision, and the error of the deployment names them.
 *
 * All deployments of a rollout have one notification group, so the team gets one notification,
 * and the pre- and post-deployment commands run one time (decision 0032).
 */
class RollOutNodeWorkload
{
    use AsAction;

    /**
     * @param  list<array{0: int, 1: int}>  $placements  The placements `[node_id, instance]` in the order of the rollout.
     * @param  'missing'|'newer'  $pullPolicy
     * @return array{operation: ?NodeOperation, active: ?NodeOperation, queued: bool} `operation` is the
     *                                                                                created deployment. `active` is a deployment of the same revision that runs already.
     *                                                                                `queued` when the server deploys the revision after its active operation.
     */
    public function handle(NodeWorkloadRevision $revision, array $placements, ?User $requestedBy, string $pullPolicy, string $notificationGroup, ?int $notificationGroupSize = null): array
    {
        $placements = self::normalize($placements);
        $notificationGroupSize ??= count($placements);
        $result = ['operation' => null, 'active' => null, 'queued' => false];
        $continues = false;
        try {
            while ($placements !== []) {
                [$nodeId, $instance] = array_shift($placements);
                $node = Node::query()->find($nodeId);
                // A replica that was removed after the rollout started.
                if ($node === null || ! $node->workloads()->whereKey($revision->node_workload_id)->wherePivot('instance', $instance)->exists()) {
                    continue;
                }
                $deployment = CreateDeploymentOperation::run($node, $revision, $requestedBy, $pullPolicy, notificationGroup: $notificationGroup, notificationGroupSize: $notificationGroupSize, rolloutPlacements: $placements, instance: $instance);
                if ($deployment['created']) {
                    DeployNodeWorkloadJob::dispatch($deployment['operation']->id);
                    $result['operation'] = $deployment['operation'];
                    $continues = $placements !== [];
                } elseif ($deployment['queued']) {
                    // The queued deployment keeps the other placements (CreateDeploymentOperation).
                    $result['queued'] = true;
                    $continues = $placements !== [];
                } elseif (in_array($deployment['operation']->command_type, NodeOperation::DEPLOYMENT_COMMAND_TYPES, true)) {
                    $result['active'] = $deployment['operation'];
                }

                break;
            }
        } finally {
            // The group sends its notification when the deployments that exist ended.
            if (! $continues) {
                NotifyNodeDeployment::finishGroup($notificationGroup);
            }
        }

        return $result;
    }

    /**
     * The placements `[node_id, instance]` of a workload in the order of a rollout: by server, then
     * by instance.
     *
     * @return list<array{0: int, 1: int}>
     */
    public static function placements(int $workloadId): array
    {
        return DB::table('node_workload_nodes')
            ->where('node_workload_id', $workloadId)
            ->orderBy('node_id')
            ->orderBy('instance')
            ->get(['node_id', 'instance'])
            ->map(fn (object $placement): array => [(int) $placement->node_id, (int) $placement->instance])
            ->all();
    }

    /**
     * The placements of a request, as integers.
     *
     * @param  array<int, mixed>  $placements
     * @return list<array{0: int, 1: int}>
     */
    public static function normalize(array $placements): array
    {
        return array_values(array_map(fn (array $placement): array => [(int) $placement[0], max(1, (int) ($placement[1] ?? 1))], $placements));
    }

    /**
     * The names of the placements in a message: the server, with `#n` for an instance above 1.
     *
     * @param  list<array{0: int, 1: int}>  $placements
     */
    public static function placementNames(array $placements): string
    {
        $nodes = Node::query()->whereKey(array_column($placements, 0))->pluck('name', 'id');

        return collect($placements)
            ->sortBy(fn (array $placement): array => [$placement[0], $placement[1]])
            ->map(fn (array $placement): string => ($nodes[$placement[0]] ?? 'a removed server').($placement[1] > 1 ? " #{$placement[1]}" : ''))
            ->implode(', ');
    }
}
