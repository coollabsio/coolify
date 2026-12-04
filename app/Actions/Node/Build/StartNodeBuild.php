<?php

namespace App\Actions\Node\Build;

use App\Enums\NodeBuildStatus;
use App\Enums\NodeWorkloadSourceType;
use App\Jobs\DeployDockerfileWorkloadJob;
use App\Jobs\DeployRailpackWorkloadJob;
use App\Models\Node;
use App\Models\NodeBuild;
use App\Models\NodeCluster;
use App\Models\NodeWorkload;
use App\Models\User;
use App\Services\NodeStack\NodeStackCompose;
use App\Support\ContainerIsolation;
use App\Support\NodeImages;
use Carbon\CarbonInterface;
use Illuminate\Support\Facades\DB;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;

/**
 * Queues a build of the workload's Git source or inline Dockerfile. A workload has at most one
 * active build; asking again returns it. A webhook passes the pushed commit;
 * without one, the build uses the pinned commit of the workload or resolves the head of the branch. A rollback passes an earlier build,
 * whose source and commit the new build copies. A stack deploy builds without deploying
 * (`$skipDeploy`), then deploys its services in `depends_on` order.
 *
 * A push webhook (`$fromWebhook`) that comes while a build runs adds a waiting build, which starts
 * when the running build ends, like a queued v4 deployment. The v4 settings of the workload decide
 * which older webhook builds a newer push cancels. Manual, API, and rollback builds are never cancelled.
 * A late or redelivered push of an older commit is refused with OLDER_COMMIT (see isOlderCommit()).
 */
class StartNodeBuild
{
    use AsAction;

    public const OLDER_COMMIT = 'This commit is older than the latest pushed commit of this application. It was not built.';

    /**
     * @param  ?string  $beforeSha  The head before the push, from the webhook payload.
     * @param  ?CarbonInterface  $commitTime  The time of the pushed commit, from the webhook payload.
     */
    public function handle(NodeWorkload $workload, ?User $user, ?string $commitSha = null, ?NodeBuild $rebuildOf = null, bool $skipDeploy = false, bool $fromWebhook = false, ?Node $failoverSource = null, ?string $beforeSha = null, ?CarbonInterface $commitTime = null): NodeBuild
    {
        $superseded = collect();
        $build = DB::transaction(function () use ($workload, $user, $commitSha, $rebuildOf, $skipDeploy, $fromWebhook, $failoverSource, $beforeSha, $commitTime, &$superseded): NodeBuild {
            $workload = NodeWorkload::query()->lockForUpdate()->findOrFail($workload->id);
            // The build deploys its revision; refuse before the build, not after it.
            if ($workload->mountsContainerSocket()) {
                NodeStackCompose::ensureMayMountContainerSocket($user, (int) $workload->team_id);
            }
            // The admin tier of the Docker options (decision 0032), before the build, not after it.
            ContainerIsolation::ensureMayUseAdminTier($user, (int) $workload->team_id, $workload->runtimeSettings()['runtime_options'] ?? []);
            if ($workload->node_stack_id !== null) {
                // The isolation options of a stack service are in the Compose file (decision 0036).
                $yaml = $workload->stack()->withoutGlobalScopes()->first()?->compose_parsed ?? [];
                $service = $yaml['services'][$workload->stack_service] ?? null;
                if (is_array($service)) {
                    NodeStackCompose::ensureMayUseAdminIsolation($user, (int) $workload->team_id, ['services' => [$workload->stack_service => $service]], 'This stack');
                }
            }
            if ($user !== null) {
                SelectBuilderNode::ensureMayBuild($workload, $user);
            }
            if ($workload->gitlab_app_id !== null) {
                self::ensureBuildersSupport($workload, NodeImages::GIT_HTTPS_USERNAME_CAPABILITY);
            }
            $clusterId = collect($workload->clusterIds())->min();
            if ($rebuildOf !== null) {
                if ($workload->builds()->active()->exists()) {
                    throw new RuntimeException('A build of this application is running. Wait for it or cancel it, then roll back again.');
                }
                self::ensureQueueHasRoom($clusterId);

                return $workload->builds()->create([
                    'node_cluster_id' => $clusterId,
                    'requested_by_user_id' => $user?->id,
                    ...$rebuildOf->only(['source_type', 'git_repository', 'git_branch', 'commit_sha', 'base_directory', 'dockerfile_location', 'dockerfile']),
                    'skip_deploy' => $skipDeploy,
                    // An automatic failover moves the workload off this server after the build (decision 0039).
                    'failover_source_node_id' => $failoverSource?->id,
                    'status' => NodeBuildStatus::QUEUED,
                ]);
            }
            if (! $workload->buildsFromSource()) {
                throw new RuntimeException('This application has no source to build.');
            }
            $missingSource = $workload->source_type->usesGit()
                ? (blank($workload->git_repository) || blank($workload->git_branch) ? 'This application has no Git source to build.' : null)
                : (blank($workload->dockerfile) ? 'This application has no Dockerfile to build.' : null);
            if ($missingSource !== null) {
                throw new RuntimeException($missingSource);
            }
            $active = $workload->builds()->active()->orderBy('id')->get();
            if ($active->isNotEmpty() && ! $fromWebhook) {
                return $active->last();
            }
            $sameCommit = $commitSha === null ? null : $active->firstWhere('commit_sha', $commitSha);
            if ($sameCommit !== null) {
                return $sameCommit;
            }
            if ($fromWebhook && $commitSha !== null && self::isOlderCommit($workload, $commitSha, $beforeSha, $commitTime)) {
                throw new RuntimeException(self::OLDER_COMMIT);
            }
            $superseded = $active->filter(fn (NodeBuild $build): bool => $build->is_webhook && (
                $workload->is_auto_cancel_building_deployments_enabled
                || ($workload->is_auto_cancel_queued_deployments_enabled && $build->is_waiting)
            ));
            // The builds that this push cancels make room in the queue.
            self::ensureQueueHasRoom($clusterId, $superseded->filter(fn (NodeBuild $build): bool => $build->started_at === null)->count());

            return $workload->builds()->create([
                'node_cluster_id' => $clusterId,
                'is_webhook' => $fromWebhook,
                'is_waiting' => $active->count() > $superseded->count(),
                'requested_by_user_id' => $user?->id,
                'source_type' => $workload->source_type,
                'git_repository' => $workload->git_repository,
                // A preview builds the ref of its pull request; its git_branch is the base branch.
                'git_branch' => $workload->isPreview() && filled($workload->pull_request_ref) ? $workload->pull_request_ref : $workload->git_branch,
                // A pinned commit (Git Source page) builds unless a webhook names its pushed commit; a preview builds its pull request.
                'commit_sha' => $commitSha ?? ($workload->isPreview() ? null : $workload->git_commit_sha),
                'base_directory' => $workload->base_directory,
                'dockerfile_location' => $workload->dockerfile_location,
                'dockerfile' => $workload->dockerfile,
                'skip_deploy' => $skipDeploy,
                'status' => NodeBuildStatus::QUEUED,
            ]);
        });

        $superseded->each(fn (NodeBuild $old) => CancelNodeBuild::run($old, 'Cancelled by a newer push.'));
        if ($build->wasRecentlyCreated && $build->is_waiting) {
            $build->logLines()->create(['logged_at' => now(), 'line' => 'Waiting for the running build of this application.']);
        }
        if ($build->wasRecentlyCreated && ! $build->is_waiting) {
            self::dispatchBuild($build);
        }

        return $build;
    }

    /**
     * True when a webhook of this commit comes after a webhook of a newer commit: the commit was
     * built before the latest push build, or it was made before that build was queued. A push on
     * top of the latest build (`$beforeSha` is its commit), like a forced push back to an older
     * commit, is never older. A preview counts all its builds; an application its push builds.
     */
    public static function isOlderCommit(NodeWorkload $workload, string $commitSha, ?string $beforeSha, ?CarbonInterface $commitTime = null): bool
    {
        $builds = fn () => $workload->builds()->whereNotNull('commit_sha')->when(! $workload->isPreview(), fn ($query) => $query->where('is_webhook', true));
        $latest = $builds()->latest('id')->first();
        if ($latest === null || $latest->commit_sha === $commitSha || ($beforeSha !== null && $beforeSha === $latest->commit_sha)) {
            return false;
        }
        if ($builds()->where('commit_sha', $commitSha)->where('id', '<', $latest->id)->exists()) {
            return true;
        }

        return $commitTime !== null && $commitTime->lt($latest->created_at);
    }

    /** Refuses a build before it is queued when no builder server of the cluster reports the capability. */
    private static function ensureBuildersSupport(NodeWorkload $workload, string $capability): void
    {
        $builders = Node::query()->whereIn('node_cluster_id', $workload->clusterIds())->get()->filter(fn (Node $node): bool => $node->canBuild());
        if ($builders->isNotEmpty() && ! $builders->contains(fn (Node $node): bool => $node->supportsCapability($capability) === true)) {
            throw new RuntimeException("The Sentinel on the builder servers is too old for this build: {$builders->pluck('name')->implode(', ')}. Upgrade Sentinel to a version that supports {$capability}.");
        }
    }

    /**
     * Refuses a new build when its cluster has StartQueuedNodeBuilds::MAX_QUEUED builds that wait for
     * a builder or for a running build of their application. The lock on the cluster row makes two
     * new builds count one after the other.
     *
     * @param  int  $leaving  Waiting builds that this request cancels.
     */
    private static function ensureQueueHasRoom(?int $clusterId, int $leaving = 0): void
    {
        if ($clusterId === null) {
            return;
        }
        NodeCluster::query()->withoutGlobalScopes()->whereKey($clusterId)->lockForUpdate()->value('id');
        $waiting = NodeBuild::query()
            ->where('node_cluster_id', $clusterId)
            ->where('status', NodeBuildStatus::QUEUED->value)
            ->whereNull('started_at')
            ->count();
        if ($waiting - $leaving >= StartQueuedNodeBuilds::MAX_QUEUED) {
            throw new RuntimeException(StartQueuedNodeBuilds::QUEUE_FULL);
        }
    }

    public static function dispatchBuild(NodeBuild $build): void
    {
        match ($build->source_type) {
            NodeWorkloadSourceType::DOCKERFILE, NodeWorkloadSourceType::DOCKERFILE_INLINE => DeployDockerfileWorkloadJob::dispatch($build->id),
            NodeWorkloadSourceType::RAILPACK, NodeWorkloadSourceType::STATIC => DeployRailpackWorkloadJob::dispatch($build->id),
            NodeWorkloadSourceType::IMAGE => throw new RuntimeException('An image application is not built.'),
        };
    }
}
