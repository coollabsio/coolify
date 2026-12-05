<?php

namespace App\Actions\Node;

use App\Jobs\DeployNodeWorkloadJob;
use App\Models\Node;
use App\Models\NodeWorkloadRevision;
use App\Models\User;
use Illuminate\Support\Str;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Deploys the revision that was requested while another operation of the workload was active on
 * the server (CreateDeploymentOperation). TransitionOperation queues it when that operation ends.
 */
class DeployPendingRevision
{
    use AsAction;

    /** @param array{revision_id: int, pull_policy: 'missing'|'newer', requested_by: int|null} $pending */
    public function handle(int $nodeId, array $pending): void
    {
        $node = Node::query()->find($nodeId);
        $revision = NodeWorkloadRevision::query()->find($pending['revision_id']);
        if ($node === null || $revision === null) {
            return;
        }
        $requestedBy = $pending['requested_by'] === null ? null : User::query()->find($pending['requested_by']);
        $notificationGroup = (string) Str::uuid();
        try {
            $deployment = CreateDeploymentOperation::run($node, $revision, $requestedBy, $pending['pull_policy'], notificationGroup: $notificationGroup);
            if ($deployment['created']) {
                DeployNodeWorkloadJob::dispatch($deployment['operation']->id);
            }
        } finally {
            NotifyNodeDeployment::finishGroup($notificationGroup);
        }
    }
}
