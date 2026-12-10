<?php

namespace App\Actions\Node;

use App\Jobs\DeployNodeWorkloadJob;
use App\Models\Node;
use App\Models\NodeOperation;
use App\Models\NodeWorkloadRevision;
use App\Models\User;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Deploys a revision on the replicas of a workload one at a time (decision 0042). It creates the
 * deployment of the first server only. The deployment keeps the other servers in its request
 * (`rollout_node_ids`), and TransitionOperation continues on the next server when it succeeded.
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
     * @param  list<int>  $nodeIds  The servers in the order of the rollout.
     * @param  'missing'|'newer'  $pullPolicy
     * @return array{operation: ?NodeOperation, active: ?NodeOperation, queued: bool} `operation` is the
     *                                                                                created deployment. `active` is a deployment of the same revision that runs already.
     *                                                                                `queued` when the server deploys the revision after its active operation.
     */
    public function handle(NodeWorkloadRevision $revision, array $nodeIds, ?User $requestedBy, string $pullPolicy, string $notificationGroup, ?int $notificationGroupSize = null): array
    {
        $notificationGroupSize ??= count($nodeIds);
        $result = ['operation' => null, 'active' => null, 'queued' => false];
        $continues = false;
        try {
            while ($nodeIds !== []) {
                $node = Node::query()->find(array_shift($nodeIds));
                // A replica that was removed after the rollout started.
                if ($node === null || ! $node->workloads()->whereKey($revision->node_workload_id)->exists()) {
                    continue;
                }
                $deployment = CreateDeploymentOperation::run($node, $revision, $requestedBy, $pullPolicy, notificationGroup: $notificationGroup, notificationGroupSize: $notificationGroupSize, rolloutNodeIds: $nodeIds);
                if ($deployment['created']) {
                    DeployNodeWorkloadJob::dispatch($deployment['operation']->id);
                    $result['operation'] = $deployment['operation'];
                    $continues = $nodeIds !== [];
                } elseif ($deployment['queued']) {
                    // The queued deployment keeps the other servers (CreateDeploymentOperation).
                    $result['queued'] = true;
                    $continues = $nodeIds !== [];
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

    /** The servers of a workload in the order of a rollout. @return list<int> */
    public static function nodeIds(int $workloadId): array
    {
        return Node::query()
            ->whereHas('workloads', fn ($workloads) => $workloads->whereKey($workloadId))
            ->orderBy('id')
            ->pluck('id')
            ->all();
    }
}
