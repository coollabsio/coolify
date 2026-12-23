<?php

namespace App\Actions\Tag;

use App\Enums\NodeOperationStatus;
use App\Models\ApplicationDeploymentQueue;
use App\Models\NodeOperation;
use App\Models\NodeStack;
use App\Models\NodeWorkload;
use Illuminate\Support\Collection;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The queued and running deployments of the applications and cluster resources of a tag (the "Active deployments" table of a tag page),
 * for Livewire\Tags\Show and Web\Tags\TagController.
 */
class LoadTagDeployments
{
    use AsAction;

    public const array SORTS = ['resource-asc', 'resource-desc', 'server-asc', 'server-desc', 'status-asc', 'status-desc'];

    /**
     * The deployments grouped by server name, in the order of their id.
     *
     * @param  Collection<int, int>  $applicationIds
     * @param  Collection<int, NodeWorkload>  $clusterApplications
     * @param  Collection<int, NodeStack>  $clusterStacks
     * @return array<string, list<array<string, mixed>>>
     */
    public function handle(Collection $applicationIds, Collection $clusterApplications = new Collection, Collection $clusterStacks = new Collection): array
    {
        return ApplicationDeploymentQueue::whereIn('status', ['in_progress', 'queued'])->whereIn('application_id', $applicationIds)->get([
            'id',
            'application_id',
            'application_name',
            'deployment_url',
            'pull_request_id',
            'server_name',
            'server_id',
            'status',
        ])->toBase()->map(fn (ApplicationDeploymentQueue $deployment): array => $deployment->toArray())
            ->concat($this->clusterDeployments($clusterApplications, $clusterStacks))
            ->sortBy('id')->groupBy('server_name')->toArray();
    }

    /**
     * The queued and running deployments of the tagged cluster applications, databases, and stack
     * services, in the shape of an ApplicationDeploymentQueue row.
     *
     * @param  Collection<int, NodeWorkload>  $clusterApplications
     * @param  Collection<int, NodeStack>  $clusterStacks
     * @return Collection<int, array{id: int, application_name: string, deployment_url: string, server_name: string, status: string}>
     */
    private function clusterDeployments(Collection $clusterApplications, Collection $clusterStacks): Collection
    {
        $workloadIds = $clusterApplications->pluck('id')
            ->concat(NodeWorkload::query()->whereIn('node_stack_id', $clusterStacks->pluck('id'))->pluck('id'));
        if ($workloadIds->isEmpty()) {
            return collect();
        }

        return NodeOperation::query()
            ->with(['node', 'workload.environment.project', 'workload.stack'])
            ->whereIn('node_workload_id', $workloadIds->unique())
            ->whereIn('command_type', NodeOperation::DEPLOYMENT_COMMAND_TYPES)
            ->whereIn('status', [NodeOperationStatus::QUEUED, NodeOperationStatus::DISPATCHED, NodeOperationStatus::RUNNING, NodeOperationStatus::VERIFYING])
            ->get()
            ->map(function (NodeOperation $operation): array {
                $workload = $operation->workload;
                $routeParameters = ['project_uuid' => $workload->environment->project->uuid, 'environment_uuid' => $workload->environment->uuid];

                return [
                    'id' => $operation->id,
                    'application_name' => $workload->stack === null ? $workload->name : "{$workload->stack->name} / {$workload->name}",
                    'deployment_url' => $workload->stack === null
                        ? route('project.cluster-application.deployment.show', [...$routeParameters, 'workload_uuid' => $workload->uuid, 'deployment_uuid' => $operation->uuid])
                        : route('project.cluster-stack.deployments', [...$routeParameters, 'stack_uuid' => $workload->stack->uuid]),
                    'server_name' => $operation->node?->name ?? '-',
                    'status' => in_array($operation->status, [NodeOperationStatus::RUNNING, NodeOperationStatus::VERIFYING], true) ? 'in_progress' : 'queued',
                ];
            });
    }

    /**
     * The grouped deployments as one list, in the order of a table sort such as `resource-asc` (null: grouped by server).
     *
     * @param  array<string, list<array<string, mixed>>>|null  $grouped
     * @return Collection<int, array<string, mixed>>
     */
    public static function sorted(?array $grouped, ?string $sort): Collection
    {
        $deployments = collect($grouped ?? [])->flatten(1);
        if ($sort === null) {
            return $deployments->values();
        }

        [$column, $direction] = explode('-', $sort, 2);
        $field = ['resource' => 'application_name', 'server' => 'server_name', 'status' => 'status'][$column];
        $order = $direction === 'desc' ? -1 : 1;

        return $deployments
            ->sort(fn (array $left, array $right): int => ($order * strcasecmp((string) $left[$field], (string) $right[$field]))
                ?: $left['id'] <=> $right['id'])
            ->values();
    }
}
