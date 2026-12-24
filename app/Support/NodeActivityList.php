<?php

namespace App\Support;

use App\Actions\Node\Build\FetchNodeImage;
use App\Enums\NodeOperationStatus;
use App\Jobs\DeployNodeWorkloadJob;
use App\Jobs\ManageNodeWorkloadJob;
use App\Models\Node;
use App\Models\NodeOperation;
use App\Models\NodeWorkload;
use App\Models\User;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Support\Facades\Gate;

/**
 * The operations of the "Activity" page of a cluster server, for Livewire\Node\Activity and
 * Web\Cluster\NodePages\NodeActivityPage.
 */
final class NodeActivityList
{
    public const PER_PAGE = 25;

    /** @var array<string, string> */
    public const STATUS_FILTERS = [
        'succeeded' => 'Succeeded',
        'failed' => 'Failed',
        'active' => 'Active',
    ];

    /**
     * @param  list<string>  $statusFilters  Keys of STATUS_FILTERS.
     * @param  list<string>  $applicationFilters  UUIDs of applicationOptionsQuery().
     */
    public function __construct(private Node $node, private array $statusFilters = [], private array $applicationFilters = []) {}

    /**
     * One page of the list. A page after the last one gives the last page.
     *
     * @return array{rows: list<array<string, mixed>>, applicationOptions: list<array{value: string, label: string}>, statusOptions: list<array{value: string, label: string}>, hasActiveFilter: bool, pagination: array{total: int, currentPage: int, lastPage: int, from: int, to: int}}
     */
    public function page(int $page): array
    {
        $total = $this->operationsQuery()->count();
        $lastPage = max(1, (int) ceil($total / self::PER_PAGE));
        $page = min(max(1, $page), $lastPage);
        $skip = ($page - 1) * self::PER_PAGE;
        $operations = $this->operationsQuery()
            ->with(['workload.environment.project', 'requestedBy', 'node'])
            ->latest('id')
            ->skip($skip)
            ->take(self::PER_PAGE)
            ->get();
        $moveTargetNames = $this->moveTargetNames($operations->map->moveTargetUuid()
            ->merge($operations->where('command_type', FetchNodeImage::COMMAND)->map(fn (NodeOperation $copy): ?string => data_get($copy->request, 'source_node_uuid')))
            ->filter()->unique()->values()->all());

        return [
            'rows' => $operations->map(fn (NodeOperation $operation): array => $this->row($operation, $moveTargetNames))->all(),
            'applicationOptions' => $this->applicationOptionsQuery()->orderBy('name')->get(['uuid', 'name'])
                ->map(fn (NodeWorkload $workload): array => ['value' => $workload->uuid, 'label' => $workload->name])
                ->all(),
            'statusOptions' => collect(self::STATUS_FILTERS)
                ->map(fn (string $label, string $value): array => ['value' => $value, 'label' => $label])
                ->values()
                ->all(),
            'hasActiveFilter' => $this->statusFilters !== [] || $this->applicationFilters !== [],
            'pagination' => [
                'total' => $total,
                'currentPage' => $page,
                'lastPage' => $lastPage,
                'from' => $total === 0 ? 0 : $skip + 1,
                'to' => min($skip + $operations->count(), $total),
            ],
        ];
    }

    /** Applications with at least one operation on this server, including ones that moved away. */
    public function applicationOptionsQuery(): Builder
    {
        return NodeWorkload::query()
            ->where('team_id', $this->node->team_id)
            ->whereIn('id', NodeOperation::query()
                ->select('node_workload_id')
                ->where('node_id', $this->node->id)
                ->whereNotNull('node_workload_id'));
    }

    /**
     * Sends an operation whose result is uncertain to Sentinel again with the same identity.
     */
    public function retry(string $operationUuid, User $user): void
    {
        Gate::forUser($user)->authorize('update', $this->node);
        $operation = NodeOperation::query()
            ->where('node_id', $this->node->id)
            ->where('uuid', $operationUuid)
            ->whereIn('command_type', ['workload.deploy.v1', 'workload.lifecycle.v1'])
            ->where('status', NodeOperationStatus::UNCERTAIN)
            ->firstOrFail();
        match ($operation->command_type) {
            'workload.deploy.v1' => DeployNodeWorkloadJob::dispatch($operation->id),
            'workload.lifecycle.v1' => ManageNodeWorkloadJob::dispatch($operation->id),
        };
    }

    /**
     * Operations of this server that people care about. Background commands only appear when they fail.
     */
    private function operationsQuery(): Builder
    {
        return NodeOperation::query()
            ->where(fn (Builder $query) => $query
                ->where('node_id', $this->node->id)
                // A copy of an image is on the target; the source shows it too (decision 0030).
                ->orWhere(fn (Builder $copies) => $copies
                    ->where('command_type', FetchNodeImage::COMMAND)
                    ->where('request->source_node_uuid', $this->node->uuid)
                    ->whereHas('node', fn (Builder $nodes) => $nodes->where('team_id', $this->node->team_id))))
            ->userFacing()
            ->when($this->statusFilters !== [], fn (Builder $query) => $query->whereIn('status', $this->filteredStatuses()))
            ->when($this->applicationFilters !== [], fn (Builder $query) => $query->whereHas('workload', fn (Builder $workloads) => $workloads
                ->where('team_id', $this->node->team_id)
                ->whereIn('uuid', $this->applicationFilters)));
    }

    /** @return list<NodeOperationStatus> */
    private function filteredStatuses(): array
    {
        return collect($this->statusFilters)
            ->flatMap(fn (string $filter): array => match ($filter) {
                'succeeded' => [NodeOperationStatus::SUCCEEDED],
                'failed' => [NodeOperationStatus::FAILED, NodeOperationStatus::TIMED_OUT, NodeOperationStatus::UNCERTAIN],
                'active' => [NodeOperationStatus::QUEUED, NodeOperationStatus::DISPATCHED, NodeOperationStatus::RUNNING, NodeOperationStatus::VERIFYING],
                default => [],
            })
            ->unique()
            ->values()
            ->all();
    }

    /**
     * @param  list<string>  $uuids
     * @return array<string, string>
     */
    private function moveTargetNames(array $uuids): array
    {
        if ($uuids === []) {
            return [];
        }

        return Node::query()
            ->where('team_id', $this->node->team_id)
            ->whereIn('uuid', $uuids)
            ->pluck('name', 'uuid')
            ->all();
    }

    /**
     * @param  array<string, string>  $moveTargetNames
     * @return array<string, mixed>
     */
    private function row(NodeOperation $operation, array $moveTargetNames): array
    {
        $workload = $operation->workload?->team_id === $this->node->team_id ? $operation->workload : null;
        $project = $workload?->environment?->project;
        $routeParameters = $project ? [
            'project_uuid' => $project->uuid,
            'environment_uuid' => $workload->environment->uuid,
            'workload_uuid' => $workload->uuid,
        ] : null;
        $requestedBy = $operation->requestedBy;

        $action = $operation->actionLabel($moveTargetNames[$operation->moveTargetUuid()] ?? null);
        $logUuid = $operation->isDeployment() ? $operation->uuid : null;
        if ($operation->command_type === FetchNodeImage::COMMAND) {
            $size = (int) data_get($operation->result, 'size_bytes', 0);
            $sent = (int) data_get($operation->result, 'bytes_sent', 0);
            $action = ($operation->node_id === $this->node->id
                ? 'Copy image from '.($moveTargetNames[data_get($operation->request, 'source_node_uuid')] ?? 'another server')
                : 'Send image to '.($operation->node?->name ?? 'another server'))
                .($size > 0 ? ' ('.formatBytes($sent).' of '.formatBytes($size).')' : '');
            $logUuid = $this->copyLogUuid($operation);
        }

        return [
            'uuid' => $operation->uuid,
            'action' => $action,
            'actionHref' => $logUuid !== null && $routeParameters
                ? route('project.cluster-application.deployment.show', [...$routeParameters, 'deployment_uuid' => $logUuid])
                : null,
            'application' => $workload?->name,
            'applicationHref' => $routeParameters ? route('project.cluster-application.show', $routeParameters) : null,
            'status' => $operation->status->label(),
            'statusType' => $operation->status->badgeType(),
            'error' => $operation->error,
            'canRecover' => $operation->status === NodeOperationStatus::UNCERTAIN
                && in_array($operation->command_type, ['workload.deploy.v1', 'workload.lifecycle.v1'], true),
            'requestedBy' => $requestedBy ? ($requestedBy->name ?: $requestedBy->email) : ($operation->isAutomaticFailover() ? 'Automatic failover' : 'Coolify'),
            'createdAt' => $operation->created_at,
        ];
    }

    /**
     * The log that shows a copy: the deploy that needed the image, or the move that ran that deploy.
     */
    private function copyLogUuid(NodeOperation $copy): ?string
    {
        $deployUuid = data_get($copy->request, 'for_operation_uuid');
        if (! is_string($deployUuid)) {
            return null;
        }
        $move = NodeOperation::query()
            ->where('node_workload_id', $copy->node_workload_id)
            ->where('command_type', 'workload.move.v1')
            ->where('result->deployment_operation_uuid', $deployUuid)
            ->value('uuid');

        return $move ?? $deployUuid;
    }
}
