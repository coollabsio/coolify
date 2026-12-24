<?php

namespace App\Support;

use App\Actions\Node\Build\CancelNodeBuild;
use App\Actions\Node\RollbackNodeWorkload;
use App\Enums\NodeBuildStatus;
use App\Enums\NodeOperationStatus;
use App\Models\Node;
use App\Models\NodeBuild;
use App\Models\NodeOperation;
use App\Models\NodeWorkload;
use App\Models\NodeWorkloadEvent;
use App\Models\User;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Support\Facades\Gate;

/**
 * The deployment history of a cluster application or cluster database with its search, filters, and sort, for both UIs:
 * Livewire Project\ClusterApplication\Show and Sections\ClusterDeploymentsSection (Svelte). ClusterDeploymentLog is the
 * log of one deployment.
 */
final class ClusterDeploymentHistory
{
    public const PER_PAGE = 10;

    /**
     * @param  list<string>  $filters  Like v4: `status:success` or `server:<node uuid>`.
     * @param  'newest'|'oldest'  $sort
     */
    public function __construct(
        private readonly NodeWorkload $workload,
        private readonly string $search = '',
        private readonly array $filters = [],
        private readonly string $sort = 'newest',
        private readonly bool $absoluteUrls = true,
    ) {}

    /** @return array{status: list<array{value: string, label: string}>, server: list<array{value: string, label: string}>} */
    public static function filterOptions(NodeWorkload $workload): array
    {
        return [
            'status' => [
                ['value' => 'status:success', 'label' => 'Success'],
                ['value' => 'status:failed', 'label' => 'Failed'],
                ['value' => 'status:active', 'label' => 'In progress'],
                ['value' => 'status:other', 'label' => 'Cancelled or uncertain'],
            ],
            'server' => $workload->nodes
                ->unique('id')
                ->map(fn (Node $node): array => ['value' => 'server:'.$node->uuid, 'label' => $node->name])
                ->values()
                ->all(),
        ];
    }

    /**
     * The log page of a row of this list: a deployment, or a build that deployed nothing.
     *
     * @return array{kind: 'deployment'|'build', uuid: string, url: string}|null
     */
    public function find(string $uuid): ?array
    {
        if ($this->deployments()->where('uuid', $uuid)->exists()) {
            return ['kind' => 'deployment', 'uuid' => $uuid, 'url' => $this->url('project.cluster-application.deployment.show', ['deployment_uuid' => $uuid])];
        }
        if ($this->builds()->where('uuid', $uuid)->exists()) {
            return ['kind' => 'build', 'uuid' => $uuid, 'url' => $this->url('project.cluster-application.build.show', ['build_uuid' => $uuid])];
        }

        return null;
    }

    /**
     * Rolls back to the image of an earlier deployment of this application (decision 0017). The result has the toast, or
     * the page to open: the deployment log, or the log of the build when the image must be built again.
     *
     * @return array{toasts: list<array{0: 'info', 1: null, 2: string}>, redirect: array{0: string, 1: array<string, string>}|null}
     */
    public static function rollback(NodeWorkload $workload, string $deploymentUuid, User $user): array
    {
        Gate::forUser($user)->authorize('deploy', $workload);
        $deployment = NodeOperation::query()
            ->where('node_workload_id', $workload->id)
            ->where('command_type', 'workload.deploy.v1')
            ->where('uuid', $deploymentUuid)
            ->whereNotNull('node_workload_revision_id')
            ->with('revision')
            ->firstOrFail();
        $rollback = RollbackNodeWorkload::run($workload, $deployment->revision, $user, $deployment);
        if ($rollback['build'] !== null) {
            return ['toasts' => [], 'redirect' => ['project.cluster-application.build.show', [...self::routeParameters($workload), 'build_uuid' => $rollback['build']->uuid]]];
        }
        if ($rollback['operation'] === null) {
            return ['toasts' => [['info', null, 'Rollback queued. It starts after the running operation.']], 'redirect' => null];
        }

        return ['toasts' => [], 'redirect' => ['project.cluster-application.deployment.show', [...self::routeParameters($workload), 'deployment_uuid' => $rollback['operation']->uuid]]];
    }

    /** Cancels a build of this application. */
    public static function cancelBuild(NodeWorkload $workload, ?string $buildUuid, User $user): void
    {
        Gate::forUser($user)->authorize('deploy', $workload);
        CancelNodeBuild::run($workload->builds()->where('uuid', $buildUuid)->firstOrFail());
    }

    /**
     * One timeline of deployments and builds. A deployment of a built image shows the
     * commit of its build; a build is a row of its own only while no deployment uses
     * its image (it failed, was cancelled, still runs, or had no server).
     *
     * @return array{rows: list<array<string, mixed>>, total: int, currentPage: int, lastPage: int, from: int, to: int}
     */
    public function page(int $page): array
    {
        $deployments = $this->deployments()->toBase()->select(['id', 'created_at'])->selectRaw("'deployment' as kind");
        $builds = $this->builds()->toBase()->select(['id', 'created_at'])->selectRaw("'build' as kind");
        $events = $this->events()->toBase()->select(['id', 'observed_at as created_at'])->selectRaw("'event' as kind");
        $timeline = fn () => $deployments->newQuery()->fromSub($deployments->clone()->unionAll($builds)->unionAll($events), 'timeline');

        $total = $timeline()->count();
        $lastPage = max(1, (int) ceil($total / self::PER_PAGE));
        $currentPage = min(max(1, $page), $lastPage);
        $skip = ($currentPage - 1) * self::PER_PAGE;
        $direction = $this->sort === 'oldest' ? 'asc' : 'desc';
        $records = $timeline()
            ->orderBy('created_at', $direction)
            ->orderBy('kind', $direction)
            ->orderBy('id', $direction)
            ->skip($skip)
            ->take(self::PER_PAGE)
            ->get();
        $operations = NodeOperation::query()->with(['node', 'revision.build'])
            ->findMany($records->where('kind', 'deployment')->pluck('id'))->keyBy('id');
        $buildRows = NodeBuild::query()
            ->findMany($records->where('kind', 'build')->pluck('id'))->keyBy('id');
        $eventRows = NodeWorkloadEvent::query()->with(['node', 'revision'])
            ->findMany($records->where('kind', 'event')->pluck('id'))->keyBy('id');
        $runningImages = RollbackNodeWorkload::runningImages($this->workload);
        $rows = $records
            ->map(fn (object $row): array => match ($row->kind) {
                'build' => $this->buildRow($buildRows[$row->id]),
                'event' => $this->eventRow($eventRows[$row->id]),
                default => $this->deploymentRow($operations[$row->id], $runningImages),
            })
            ->values()
            ->all();

        return [
            'rows' => $rows,
            'total' => $total,
            'currentPage' => $currentPage,
            'lastPage' => $lastPage,
            'from' => $total === 0 ? 0 : $skip + 1,
            'to' => min($skip + count($rows), $total),
        ];
    }

    /**
     * @param  list<string>  $runningImages
     * @return array<string, mixed>
     */
    private function deploymentRow(NodeOperation $operation, array $runningImages): array
    {
        $build = $operation->revision?->build;
        // A rollback target: an earlier image that deployed successfully, also the same tag with another digest. A database is not rolled back.
        $canRollBack = $operation->command_type === 'workload.deploy.v1'
            && $operation->status === NodeOperationStatus::SUCCEEDED
            && $operation->revision !== null
            && ! $this->workload->isDatabase()
            && $runningImages !== []
            && ! in_array(RollbackNodeWorkload::targetImage($operation->revision, $operation), $runningImages, true);

        return [
            'kind' => 'deployment',
            'uuid' => $operation->uuid,
            'href' => $this->url('project.cluster-application.deployment.show', ['deployment_uuid' => $operation->uuid]),
            'status' => $operation->deploymentStatusLabel(),
            'statusType' => $operation->status->badgeType(),
            'source' => match (true) {
                $operation->command_type === 'workload.move.v1' => 'Move',
                $operation->requested_by_id !== null => 'Manual',
                default => 'Automatic',
            },
            'revision' => $build?->commit_sha
                ? substr($build->commit_sha, 0, 8)
                : ($operation->revision ? substr($operation->revision->uuid, 0, 7) : null),
            'commitUrl' => $build?->commitUrl(),
            'image' => $build ? $build->sourceLabel() : $operation->revision?->image,
            'imageTitle' => $operation->deployedImage(),
            'createdAt' => $operation->created_at,
            'duration' => match ($operation->status) {
                NodeOperationStatus::QUEUED, NodeOperationStatus::DISPATCHED => 'Waiting',
                NodeOperationStatus::RUNNING, NodeOperationStatus::VERIFYING => calculateDuration($operation->created_at, now()),
                default => $operation->completed_at ? calculateDuration($operation->created_at, $operation->completed_at) : '-',
            },
            'node' => $operation->node?->name,
            'rollbackDeploymentUuid' => $canRollBack ? $operation->uuid : null,
        ];
    }

    /** @return array<string, mixed> */
    private function buildRow(NodeBuild $build): array
    {
        return [
            'kind' => 'build',
            'uuid' => $build->uuid,
            'href' => $this->url('project.cluster-application.build.show', ['build_uuid' => $build->uuid]),
            'status' => $build->status->deploymentLabel(),
            'statusType' => $build->status->badgeType(),
            'source' => $build->requested_by_user_id !== null ? 'Manual' : 'Automatic',
            'revision' => $build->commit_sha ? substr($build->commit_sha, 0, 8) : null,
            'commitUrl' => $build->commitUrl(),
            'image' => $build->sourceLabel(),
            'imageTitle' => $build->git_repository,
            'createdAt' => $build->created_at,
            'duration' => match (true) {
                // The live place in the build queue of the cluster, as in the build log (decision 0035).
                $build->started_at === null => $build->status->isFinal() ? '-' : (($position = $build->builderQueuePosition()) === null ? 'Waiting' : "Waiting {$position['position']} of {$position['total']}"),
                ! $build->status->isFinal() => calculateDuration($build->started_at, now()),
                default => $build->finished_at ? calculateDuration($build->started_at, $build->finished_at) : '-',
            },
            'node' => null,
        ];
    }

    /**
     * A change that Sentinel made alone, such as a start after a crash or a reboot (decision 0026).
     *
     * @return array<string, mixed>
     */
    private function eventRow(NodeWorkloadEvent $event): array
    {
        return [
            'kind' => 'event',
            'uuid' => $event->event_id,
            'href' => null,
            'status' => ($event->reason ?: ucfirst($event->status)),
            'statusType' => match ($event->status) {
                'healthy' => 'success',
                'failed' => 'error',
                default => 'warning',
            },
            'source' => 'Sentinel',
            'revision' => $event->revision ? substr($event->revision->uuid, 0, 7) : null,
            'image' => $event->revision?->image,
            'imageTitle' => $event->reason,
            'createdAt' => $event->observed_at,
            'duration' => '-',
            'node' => $event->node?->name,
        ];
    }

    /**
     * The events of Sentinel for this application. A status filter or a search hides them; a server
     * filter shows the events of those servers.
     *
     * @return Builder<NodeWorkloadEvent>
     */
    private function events(): Builder
    {
        $filtered = collect($this->filters)->contains(fn (string $filter): bool => str_starts_with($filter, 'status:'))
            || trim($this->search) !== '';
        $serverUuids = collect($this->filters)
            ->filter(fn (string $filter): bool => str_starts_with($filter, 'server:'))
            ->map(fn (string $filter): string => substr($filter, 7))
            ->values();

        return NodeWorkloadEvent::query()
            ->where('node_workload_id', $this->workload->id)
            ->when($filtered, fn (Builder $query) => $query->whereRaw('1 = 0'))
            ->when($serverUuids->isNotEmpty(), fn (Builder $query) => $query->whereHas('node', fn (Builder $node) => $node->whereIn('uuid', $serverUuids->all())));
    }

    /**
     * The builds that no deployment of this application uses. A build that a deployment
     * uses is shown in the row of that deployment.
     *
     * @return Builder<NodeBuild>
     */
    private function builds(): Builder
    {
        $statuses = collect($this->filters)
            ->filter(fn (string $filter): bool => str_starts_with($filter, 'status:'))
            ->flatMap(fn (string $filter): array => match (substr($filter, 7)) {
                'success' => [NodeBuildStatus::SUCCEEDED],
                'failed' => [NodeBuildStatus::FAILED],
                'active' => [NodeBuildStatus::QUEUED, NodeBuildStatus::RUNNING],
                'other' => [NodeBuildStatus::CANCELLED],
                default => [],
            })
            ->map(fn (NodeBuildStatus $status): string => $status->value)
            ->unique()
            ->values();
        $serverUuids = collect($this->filters)
            ->filter(fn (string $filter): bool => str_starts_with($filter, 'server:'))
            ->map(fn (string $filter): string => substr($filter, 7))
            ->values();
        $search = trim($this->search);

        return NodeBuild::query()
            ->where('node_workload_id', $this->workload->id)
            ->whereDoesntHave('revision.operations', fn (Builder $operation) => $operation->whereIn('command_type', NodeOperation::DEPLOYMENT_COMMAND_TYPES))
            ->when($statuses->isNotEmpty(), fn (Builder $query) => $query->whereIn('status', $statuses->all()))
            // These builds deployed to no server, so a server filter hides them.
            ->when($serverUuids->isNotEmpty(), fn (Builder $query) => $query->whereRaw('1 = 0'))
            ->when($search !== '', fn (Builder $query) => $query->where(fn (Builder $match) => $match
                ->where('uuid', 'like', $search.'%')
                ->orWhere('commit_sha', 'like', $search.'%')
                ->orWhere('git_branch', 'like', '%'.$search.'%')));
    }

    private function deployments(): Builder
    {
        $statuses = collect($this->filters)
            ->filter(fn (string $filter): bool => str_starts_with($filter, 'status:'))
            ->flatMap(fn (string $filter): array => match (substr($filter, 7)) {
                'success' => [NodeOperationStatus::SUCCEEDED],
                'failed' => [NodeOperationStatus::FAILED, NodeOperationStatus::TIMED_OUT],
                'active' => [NodeOperationStatus::QUEUED, NodeOperationStatus::DISPATCHED, NodeOperationStatus::RUNNING, NodeOperationStatus::VERIFYING],
                'other' => [NodeOperationStatus::CANCELLED, NodeOperationStatus::UNCERTAIN],
                default => [],
            })
            ->map(fn (NodeOperationStatus $status): string => $status->value)
            ->unique()
            ->values();
        $serverUuids = collect($this->filters)
            ->filter(fn (string $filter): bool => str_starts_with($filter, 'server:'))
            ->map(fn (string $filter): string => substr($filter, 7))
            ->values();
        $search = trim($this->search);

        return ClusterLifecycle::deployments($this->workload)
            ->when($statuses->isNotEmpty(), fn (Builder $query) => $query->whereIn('status', $statuses->all()))
            ->when($serverUuids->isNotEmpty(), fn (Builder $query) => $query->whereHas('node', fn (Builder $node) => $node->whereIn('uuid', $serverUuids->all())))
            ->when($search !== '', fn (Builder $query) => $query->where(fn (Builder $match) => $match
                ->where('uuid', 'like', $search.'%')
                ->orWhereHas('revision', fn (Builder $revision) => $revision
                    ->where('uuid', 'like', $search.'%')
                    ->orWhere('image', 'like', '%'.$search.'%')
                    ->orWhereHas('build', fn (Builder $build) => $build
                        ->where('commit_sha', 'like', $search.'%')
                        ->orWhere('git_branch', 'like', '%'.$search.'%')))
                ->orWhereHas('node', fn (Builder $node) => $node->where('name', 'like', '%'.$search.'%'))));
    }

    /**
     * @param  array<string, string>  $parameters
     */
    private function url(string $routeName, array $parameters): string
    {
        return route($routeName, [...self::routeParameters($this->workload), ...$parameters], $this->absoluteUrls);
    }

    /**
     * @return array{project_uuid: string, environment_uuid: string, workload_uuid: string}
     */
    private static function routeParameters(NodeWorkload $workload): array
    {
        return ['project_uuid' => $workload->project->uuid, 'environment_uuid' => $workload->environment->uuid, 'workload_uuid' => $workload->uuid];
    }
}
