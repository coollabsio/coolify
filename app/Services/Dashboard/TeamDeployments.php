<?php

namespace App\Services\Dashboard;

use App\Actions\Dashboard\LoadDashboardDeployments;
use App\Enums\ApplicationDeploymentStatus;
use App\Enums\NodeBuildStatus;
use App\Enums\NodeOperationStatus;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\Node;
use App\Models\NodeBuild;
use App\Models\NodeOperation;
use App\Models\NodeWorkload;
use App\Models\Project;
use App\Models\Server;
use Illuminate\Contracts\Pagination\LengthAwarePaginator;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Support\Collection;
use Illuminate\Support\Str;

/**
 * The Deployments page: every deployment of the current team, newest first, with its search and filters.
 * Livewire\Deployments\Index and its Svelte version (Web\Deployments\DeploymentsController) use this class.
 */
class TeamDeployments
{
    public const FILTERS = ['search', 'project', 'server', 'source', 'status'];

    /** The prefix of the value of a cluster Node in the server filter, so it cannot collide with a server id. */
    private const NODE_FILTER_PREFIX = 'node:';

    public function __construct(private readonly int $teamId) {}

    public static function forCurrentTeam(): self
    {
        return new self(currentTeam()->id);
    }

    /**
     * The page size between 10 and 100 rows.
     */
    public static function clampPerPage(int $perPage): int
    {
        return max(10, min(100, $perPage));
    }

    /**
     * The options of the filters. A project, server, or source filter with one choice or less is null (hidden).
     *
     * @return array{projectOptions: ?array<int, array{value: string, label: string}>, serverOptions: ?array<int, array{value: string, label: string}>, sourceOptions: ?array<int, array{value: string, label: string}>, statusOptions: array<int, array{value: string, label: string}>}
     */
    public function filterOptions(): array
    {
        $projects = Project::ownedByCurrentTeam()->orderBy('name')->get(['id', 'name']);
        $servers = Server::ownedByCurrentTeamCached()->sortBy('name')->values()
            ->map(fn ($s) => ['value' => (string) $s->id, 'label' => $s->name]);
        if (nodesEnabled()) {
            $servers = $servers->concat(Node::query()->where('team_id', $this->teamId)->orderBy('name')->get(['uuid', 'name'])
                ->map(fn (Node $node) => ['value' => self::NODE_FILTER_PREFIX.$node->uuid, 'label' => $node->name]));
        }
        $sources = $this->baseQuery()->whereNotNull('git_type')->distinct()->orderBy('git_type')->pluck('git_type');
        $statuses = collect(ApplicationDeploymentStatus::cases())->pluck('value');

        $options = fn (Collection $items, string $all): array => [
            ['value' => 'all', 'label' => $all],
            ...$items->all(),
        ];

        return [
            'projectOptions' => $projects->count() > 1 ? $options($projects->map(fn ($p) => ['value' => (string) $p->id, 'label' => $p->name]), 'All projects') : null,
            'serverOptions' => $servers->count() > 1 ? $options($servers, 'All servers') : null,
            'sourceOptions' => $sources->count() > 1 ? $options($sources->map(fn ($s) => ['value' => $s, 'label' => Str::headline($s)]), 'All sources') : null,
            'statusOptions' => $options($statuses->map(fn ($s) => ['value' => $s, 'label' => Str::headline($s)]), 'All statuses'),
        ];
    }

    /**
     * One timeline of the deployments on Docker servers, cluster deployments, and cluster builds that no deployment
     * uses, like the Deployments tab of a cluster application (without the Sentinel events).
     *
     * @param  array{search?: string, project?: string, server?: string, source?: string, status?: string}  $filters  'all' (or '' for search) means no filter
     * @return LengthAwarePaginator<int, array{key: string, href: ?string, name: ?string, detail: ?string, environment: string, server: ?string, status: string, statusType: string, spinning: bool, createdAt: mixed}>
     */
    public function paginate(array $filters, int $perPage): LengthAwarePaginator
    {
        $search = trim($filters['search'] ?? '');
        $filters += ['project' => 'all', 'server' => 'all', 'source' => 'all', 'status' => 'all'];

        $timeline = $this->applicationDeploymentQuery($filters, $search)
            ->toBase()->select(['id', 'created_at'])->selectRaw("'application' as kind");
        if (nodesEnabled()) {
            $workloadIds = $this->workloadIds($filters['project']);
            $timeline
                ->unionAll($this->clusterDeploymentQuery($workloadIds, $filters, $search)->toBase()->select(['id', 'created_at'])->selectRaw("'deployment' as kind"))
                ->unionAll($this->clusterBuildQuery($workloadIds, $filters, $search)->toBase()->select(['id', 'created_at'])->selectRaw("'build' as kind"));
        }

        $deployments = $timeline->newQuery()
            ->fromSub($timeline, 'timeline')
            ->orderByDesc('created_at')
            ->orderByDesc('kind')
            ->orderByDesc('id')
            ->paginate(self::clampPerPage($perPage));

        return $deployments->setCollection($this->timelineRows($deployments->getCollection()));
    }

    /**
     * Scoped by application, like the dashboard: a transferred server keeps the old team's deployment rows.
     */
    private function baseQuery(): Builder
    {
        return ApplicationDeploymentQueue::query()->ownedByTeam($this->teamId);
    }

    /**
     * @param  array{project: string, server: string, source: string, status: string}  $filters
     * @return Builder<ApplicationDeploymentQueue>
     */
    private function applicationDeploymentQuery(array $filters, string $search): Builder
    {
        $nodeFilter = str_starts_with($filters['server'], self::NODE_FILTER_PREFIX);

        return $this->baseQuery()
            ->when($search !== '', fn (Builder $query) => $query->where(fn (Builder $query) => $query
                ->whereLike('application_name', "%{$search}%")
                ->orWhereLike('server_name', "%{$search}%")
                ->orWhereLike('commit', "%{$search}%")
                ->orWhereLike('commit_message', "%{$search}%")))
            ->when($filters['project'] !== 'all', fn (Builder $query) => $query->whereIn('application_id', $this->projectApplicationIds((int) $filters['project'])))
            ->when($nodeFilter, fn (Builder $query) => $query->whereRaw('1 = 0'))
            ->when($filters['server'] !== 'all' && ! $nodeFilter, fn (Builder $query) => $query->where('server_id', (int) $filters['server']))
            ->when($filters['source'] !== 'all', fn (Builder $query) => $query->where('git_type', $filters['source']))
            ->when($filters['status'] !== 'all', fn (Builder $query) => $query->where('status', $filters['status']));
    }

    /**
     * The cluster applications and stack services of the team (previews included, like the v4 rows),
     * as a subquery. The access grant scope of NodeWorkload applies.
     *
     * @return Builder<NodeWorkload>
     */
    private function workloadIds(string $project): Builder
    {
        return NodeWorkload::query()
            ->where('team_id', $this->teamId)
            ->when($project !== 'all', fn (Builder $query) => $query->whereRelation('environment', 'project_id', (int) $project))
            ->select('id');
    }

    /**
     * The deployment operations, like ClusterApplication\Show::deploymentQuery(). Cluster rows have no
     * Git source type, so they match only the "All sources" filter.
     *
     * @param  Builder<NodeWorkload>  $workloadIds
     * @param  array{project: string, server: string, source: string, status: string}  $filters
     * @return Builder<NodeOperation>
     */
    private function clusterDeploymentQuery(Builder $workloadIds, array $filters, string $search): Builder
    {
        $statuses = match ($filters['status']) {
            'all' => null,
            ApplicationDeploymentStatus::QUEUED->value => [NodeOperationStatus::QUEUED, NodeOperationStatus::DISPATCHED],
            ApplicationDeploymentStatus::IN_PROGRESS->value => [NodeOperationStatus::RUNNING, NodeOperationStatus::VERIFYING],
            ApplicationDeploymentStatus::FINISHED->value => [NodeOperationStatus::SUCCEEDED],
            ApplicationDeploymentStatus::FAILED->value => [NodeOperationStatus::FAILED, NodeOperationStatus::TIMED_OUT],
            ApplicationDeploymentStatus::CANCELLED_BY_USER->value => [NodeOperationStatus::CANCELLED],
            default => [],
        };
        $nodeUuid = $this->clusterNodeUuid($filters['server']);

        return NodeOperation::query()
            ->whereIn('node_workload_id', $workloadIds)
            ->whereIn('command_type', NodeOperation::DEPLOYMENT_COMMAND_TYPES)
            // The deploy on the target of a move is part of the move row, not a row of its own.
            ->where(fn (Builder $query) => $query->whereNull('request->part_of_move')->orWhere('request->part_of_move', false))
            ->whereNotIn('uuid', NodeOperation::query()
                ->whereIn('node_workload_id', $workloadIds)
                ->where('command_type', 'workload.move.v1')
                ->whereNotNull('result->deployment_operation_uuid')
                ->select('result->deployment_operation_uuid'))
            ->when($filters['source'] !== 'all' || $statuses === [] || $nodeUuid === false, fn (Builder $query) => $query->whereRaw('1 = 0'))
            ->when($statuses, fn (Builder $query) => $query->whereIn('status', array_map(fn (NodeOperationStatus $status) => $status->value, $statuses)))
            ->when(is_string($nodeUuid), fn (Builder $query) => $query->whereRelation('node', 'uuid', $nodeUuid))
            ->when($search !== '', fn (Builder $query) => $query->where(fn (Builder $match) => $match
                ->whereHas('workload', fn (Builder $workload) => $workload->whereLike('name', "%{$search}%"))
                ->orWhereHas('node', fn (Builder $node) => $node->whereLike('name', "%{$search}%"))
                ->orWhereHas('revision.build', fn (Builder $build) => $build->whereLike('commit_sha', "%{$search}%"))));
    }

    /**
     * The builds that no deployment uses, like ClusterApplication\Show::buildTimelineQuery(). They
     * deployed to no server, so a server filter hides them.
     *
     * @param  Builder<NodeWorkload>  $workloadIds
     * @param  array{project: string, server: string, source: string, status: string}  $filters
     * @return Builder<NodeBuild>
     */
    private function clusterBuildQuery(Builder $workloadIds, array $filters, string $search): Builder
    {
        $statuses = match ($filters['status']) {
            'all' => null,
            ApplicationDeploymentStatus::QUEUED->value => [NodeBuildStatus::QUEUED],
            ApplicationDeploymentStatus::IN_PROGRESS->value => [NodeBuildStatus::RUNNING],
            ApplicationDeploymentStatus::FINISHED->value => [NodeBuildStatus::SUCCEEDED],
            ApplicationDeploymentStatus::FAILED->value => [NodeBuildStatus::FAILED],
            ApplicationDeploymentStatus::CANCELLED_BY_USER->value => [NodeBuildStatus::CANCELLED],
            default => [],
        };

        return NodeBuild::query()
            ->whereIn('node_workload_id', $workloadIds)
            ->whereDoesntHave('revision.operations', fn (Builder $operation) => $operation->whereIn('command_type', NodeOperation::DEPLOYMENT_COMMAND_TYPES))
            ->when($filters['source'] !== 'all' || $statuses === [] || $filters['server'] !== 'all', fn (Builder $query) => $query->whereRaw('1 = 0'))
            ->when($statuses, fn (Builder $query) => $query->whereIn('status', array_map(fn (NodeBuildStatus $status) => $status->value, $statuses)))
            ->when($search !== '', fn (Builder $query) => $query->where(fn (Builder $match) => $match
                ->whereHas('workload', fn (Builder $workload) => $workload->whereLike('name', "%{$search}%"))
                ->orWhereLike('commit_sha', "%{$search}%")));
    }

    /**
     * The uuid of the cluster Node in the server filter, null without a server filter, or false for a v4 server.
     */
    private function clusterNodeUuid(string $server): string|false|null
    {
        return match (true) {
            $server === 'all' => null,
            str_starts_with($server, self::NODE_FILTER_PREFIX) => substr($server, strlen(self::NODE_FILTER_PREFIX)),
            default => false,
        };
    }

    /**
     * Loads the models of one page of the timeline and maps them to the rows of the view.
     *
     * @param  Collection<int, object{id: int, created_at: string, kind: string}>  $page
     * @return Collection<int, array{key: string, href: ?string, name: ?string, detail: ?string, environment: string, server: ?string, status: string, statusType: string, spinning: bool, createdAt: mixed}>
     */
    private function timelineRows(Collection $page): Collection
    {
        $workloadRelations = ['workload:id,uuid,name,environment_id,pull_request_id', 'workload.environment.project'];
        $applicationDeployments = ApplicationDeploymentQueue::query()
            ->with([
                'application' => fn ($query) => $query->withoutGlobalScope('withRelations')->select(['id', 'environment_id']),
                'application.environment.project',
            ])
            ->findMany($page->where('kind', 'application')->pluck('id'))->keyBy('id');
        $operations = NodeOperation::query()->with([...$workloadRelations, 'node:id,name', 'revision.build'])
            ->findMany($page->where('kind', 'deployment')->pluck('id'))->keyBy('id');
        $builds = NodeBuild::query()->with($workloadRelations)
            ->findMany($page->where('kind', 'build')->pluck('id'))->keyBy('id');

        return $page
            ->map(fn (object $row): ?array => match ($row->kind) {
                'application' => ($deployment = $applicationDeployments->get($row->id)) ? $this->applicationDeploymentRow($deployment) : null,
                'deployment' => ($operation = $operations->get($row->id)) ? $this->clusterDeploymentRow($operation) : null,
                default => ($build = $builds->get($row->id)) ? $this->clusterBuildRow($build) : null,
            })
            ->filter()
            ->values();
    }

    /** @return array<string, mixed> */
    private function applicationDeploymentRow(ApplicationDeploymentQueue $deployment): array
    {
        [$status, $statusType] = LoadDashboardDeployments::statusMeta($deployment);

        return [
            'key' => 'deployment-'.$deployment->deployment_uuid,
            'href' => $deployment->deployment_url,
            'name' => $deployment->application_name,
            'detail' => $deployment->pull_request_id ? "Pull request #{$deployment->pull_request_id}" : null,
            'environment' => $this->environmentPath($deployment->application?->environment),
            'server' => $deployment->server_name,
            'status' => $status,
            'statusType' => $statusType,
            'spinning' => $deployment->status === ApplicationDeploymentStatus::IN_PROGRESS->value,
            'createdAt' => $deployment->created_at,
        ];
    }

    /** @return array<string, mixed> */
    private function clusterDeploymentRow(NodeOperation $operation): array
    {
        $commit = $operation->revision?->build?->commit_sha;

        return [
            'key' => 'cluster-deployment-'.$operation->uuid,
            'href' => $this->clusterRoute($operation->workload, 'project.cluster-application.deployment.show', ['deployment_uuid' => $operation->uuid]),
            'name' => $operation->workload?->name,
            'detail' => $this->clusterDetail($operation->workload, $commit),
            'environment' => $this->environmentPath($operation->workload?->environment),
            'server' => $operation->node?->name,
            'status' => $operation->deploymentStatusLabel(),
            'statusType' => $operation->status->badgeType(),
            'spinning' => $operation->deploymentStatusLabel() === NodeOperationStatus::RUNNING->label(),
            'createdAt' => $operation->created_at,
        ];
    }

    /** @return array<string, mixed> */
    private function clusterBuildRow(NodeBuild $build): array
    {
        return [
            'key' => 'cluster-build-'.$build->uuid,
            'href' => $this->clusterRoute($build->workload, 'project.cluster-application.build.show', ['build_uuid' => $build->uuid]),
            'name' => $build->workload?->name,
            'detail' => $this->clusterDetail($build->workload, $build->commit_sha),
            'environment' => $this->environmentPath($build->workload?->environment),
            'server' => null,
            'status' => $build->status->deploymentLabel(),
            'statusType' => $build->status->badgeType(),
            'spinning' => $build->status === NodeBuildStatus::RUNNING,
            'createdAt' => $build->created_at,
        ];
    }

    /** @param  array<string, string>  $parameters */
    private function clusterRoute(?NodeWorkload $workload, string $name, array $parameters): ?string
    {
        $environment = $workload?->environment;
        if ($environment?->project === null) {
            return null;
        }

        return route($name, [
            'project_uuid' => $environment->project->uuid,
            'environment_uuid' => $environment->uuid,
            'workload_uuid' => $workload->uuid,
            ...$parameters,
        ]);
    }

    private function clusterDetail(?NodeWorkload $workload, ?string $commit): ?string
    {
        return collect([
            $workload?->pull_request_id ? "Pull request #{$workload->pull_request_id}" : null,
            filled($commit) ? 'Commit '.substr($commit, 0, 8) : null,
        ])->filter()->join(' · ') ?: null;
    }

    private function environmentPath(?Environment $environment): string
    {
        return collect([$environment?->project?->name, $environment?->name])->filter()->join(' / ');
    }

    /**
     * application_id is varchar, so a whereHas join to applications.id (bigint) fails on PostgreSQL.
     *
     * @return Collection<int, string>
     */
    private function projectApplicationIds(int $projectId): Collection
    {
        return Application::withTrashed()
            ->withoutGlobalScope('withRelations')
            ->whereRelation('environment', 'project_id', $projectId)
            ->pluck('id')
            ->map(fn ($id) => (string) $id);
    }
}
