<?php

namespace App\Actions\Node;

use App\Actions\Node\Build\StartNodeBuild;
use App\Models\NodeBuild;
use App\Models\NodeOperation;
use App\Models\NodeWorkload;
use App\Models\User;
use Illuminate\Support\Str;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;

/**
 * Deploys the latest configuration of a cluster application on every server of it, one replica
 * at a time (RollOutNodeWorkload), like the
 * Deploy button of the v4 application heading. A Git application deploys through a build: its
 * job publishes the revision and deploys it. The caller authorizes `deploy` on the workload.
 */
class DeployNodeWorkload
{
    use AsAction;

    /**
     * @return array{operation: ?NodeOperation, build: ?NodeBuild, queued: bool} The operation of the first server, or of the
     *                                                                           active deployment when one runs already; null when another operation is active.
     *                                                                           `queued` when a server deploys the revision after its active operation.
     */
    public function handle(NodeWorkload $workload, User $user): array
    {
        if (! $workload->nodes()->exists()) {
            throw new RuntimeException('This application is not placed on any server.');
        }
        if ($workload->buildsFromSource()) {
            return ['operation' => null, 'build' => StartNodeBuild::run($workload, $user), 'queued' => false];
        }
        $revision = PrepareNodeWorkloadRevision::run($workload);
        // One replica at a time (decision 0042).
        $rollout = RollOutNodeWorkload::run($revision, RollOutNodeWorkload::placements($workload->id), $user, 'newer', (string) Str::uuid());

        return ['operation' => $rollout['operation'] ?? $rollout['active'], 'build' => null, 'queued' => $rollout['queued']];
    }
}
