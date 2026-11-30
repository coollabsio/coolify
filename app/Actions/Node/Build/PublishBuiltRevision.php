<?php

namespace App\Actions\Node\Build;

use App\Actions\Node\CreateDeploymentOperation;
use App\Actions\Node\FailOverNode;
use App\Actions\Node\NotifyNodeDeployment;
use App\Actions\Node\PrepareNodeWorkloadRevision;
use App\Jobs\DeployNodeWorkloadJob;
use App\Models\NodeBuild;
use App\Models\NodeWorkload;
use App\Models\NodeWorkloadRevision;
use App\Support\NodeImages;
use Illuminate\Support\Facades\DB;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Creates the revision of a successful build and deploys it to every placed
 * Node. Only now does a revision with the new image exist, so the reconciler,
 * moves, and recovery never see an image that is not built.
 */
class PublishBuiltRevision
{
    use AsAction;

    public function handle(NodeBuild $build, string $digest): NodeWorkloadRevision
    {
        $workload = DB::transaction(function () use ($build, $digest): NodeWorkload {
            $workload = NodeWorkload::query()->lockForUpdate()->findOrFail($build->node_workload_id);
            $current = $workload->revisions()->latest('id')->first();
            // A local build has no registry digest; its tag is unique to the build. A pushed build
            // is pulled by digest from its repository.
            $workload->createRevision(
                NodeImages::isLocalImage($build->image) ? $build->image : preg_replace('/:[^:\/]+$/', '', $build->image).'@'.$digest,
                // A preview follows the configuration of its parent at each build (decision 0025).
                $workload->isPreview() ? $workload->firstRevisionConfiguration() : ($current?->configuration ?? $workload->firstRevisionConfiguration()),
                $current?->environment ?? [],
                $current?->secrets ?? [],
            );

            return $workload;
        });
        // The same step as a Deploy of an image application: it adds the current environment
        // (and everything else that is edited on the workload) as a newer revision when it changed.
        $revision = PrepareNodeWorkloadRevision::run($workload);
        $build->update(['image_digest' => $digest, 'node_workload_revision_id' => $revision->id]);

        if ($build->skip_deploy) {
            if ($build->failover_source_node_id !== null) {
                // The image was only on the offline server; the failover moves the workload now (decision 0039).
                FailOverNode::moveAfterBuild($build);
            }

            return $revision;
        }
        $nodes = $build->workload->nodes()->get();
        try {
            foreach ($nodes as $node) {
                $deployment = CreateDeploymentOperation::run($node, $revision, $build->requestedBy, 'missing', notificationGroup: NotifyNodeDeployment::buildGroup($build), notificationGroupSize: $nodes->count());
                if ($deployment['created']) {
                    DeployNodeWorkloadJob::dispatch($deployment['operation']->id);
                }
            }
        } finally {
            NotifyNodeDeployment::finishGroup(NotifyNodeDeployment::buildGroup($build));
        }

        return $revision;
    }
}
