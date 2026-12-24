<?php

namespace App\Support;

use App\Actions\Node\DetermineWorkloadState;
use App\Actions\Node\ReadImageArchitectures;
use App\Enums\NodeOperationStatus;
use App\Enums\NodeWorkloadState;
use App\Models\Node;
use App\Models\NodeOperation;
use App\Models\NodeWorkload;

/**
 * The rows of the "Applications" page of a cluster server, for Livewire\Node\Show and Web\Cluster\NodePages\NodeWorkloadsPage.
 */
final class NodeWorkloadRows
{
    /**
     * Builds the rows with a fixed number of queries, however many applications run on the server.
     *
     * @return list<array<string, mixed>>
     */
    public static function for(Node $node): array
    {
        $workloads = $node->workloads()
            ->where('node_workloads.team_id', $node->team_id)
            ->with([
                'environment.project',
                // chaperone(): the image architectures of a revision read its application.
                'revisions' => fn ($query) => $query->latest('id')->limit(1)->chaperone('workload'),
                'containers' => fn ($query) => $query->where('node_id', $node->id)->where('is_managed', true),
            ])
            ->orderBy('node_workloads.name')
            ->get()
            // One row for each application, also when the server runs more than one replica of it (decision 0042).
            ->unique('id')
            ->values();
        $latestOperations = $workloads->isEmpty() ? collect() : NodeOperation::query()
            ->whereIn('id', NodeOperation::query()
                ->selectRaw('max(id)')
                ->where('node_id', $node->id)
                ->whereIn('node_workload_id', $workloads->modelKeys())
                ->groupBy('node_workload_id'))
            ->get()
            ->keyBy('node_workload_id');
        // The applications of a Node run in its cluster, so one lookup serves the links of every row.
        $cluster = $node->cluster;
        $domainCertificates = $cluster !== null && $workloads->contains(fn (NodeWorkload $workload): bool => filled($workload->domains)) && $cluster->supportsIngressTls()
            ? $cluster->ingressCertificates()
            : [];

        $workloadRows = $workloads->map(function (NodeWorkload $workload) use ($node, $latestOperations, $domainCertificates): array {
            $state = DetermineWorkloadState::make()->fromInventory(
                $node,
                fn () => $workload->revisions->first(),
                fn () => $workload->containers,
                $workload->isRunning(),
            );
            $project = $workload->environment?->project;
            $routeParameters = $project ? [
                'project_uuid' => $project->uuid,
                'environment_uuid' => $workload->environment->uuid,
                'workload_uuid' => $workload->uuid,
            ] : null;

            return [
                'workload' => $workload,
                'domainCertificates' => collect($domainCertificates)->only($workload->domains ?? [])->all(),
                'revision' => $workload->revisions->first(),
                'status' => str($state->value)->title()->toString(),
                'statusType' => $state->badgeType(),
                'isRunning' => in_array($state, [NodeWorkloadState::RUNNING, NodeWorkloadState::RESTARTING], true),
                'containerPresent' => $workload->containers->isNotEmpty(),
                'href' => $routeParameters ? route('project.cluster-application.show', $routeParameters) : null,
                'lastActivity' => self::lastActivity($node, $latestOperations->get($workload->id), $routeParameters),
            ];
        })->values()->all();

        $moveTargets = $node->node_cluster_id === null ? collect() : Node::query()
            ->where('team_id', $node->team_id)
            ->where('node_cluster_id', $node->node_cluster_id)
            ->whereKeyNot($node->id)
            ->orderBy('name')
            ->get(['id', 'uuid', 'name', 'metadata']);

        // Each application lists the targets of the CPU architectures of its image (decision 0020).
        // The architectures are cached, but each row reads its build or registry credential.
        return array_map(function (array $row) use ($moveTargets): array {
            $architectures = $moveTargets->isEmpty() || $row['revision'] === null ? null : ReadImageArchitectures::forRevision($row['revision']);

            return [...$row, 'moveTargetOptions' => $moveTargets->map(fn (Node $target): array => CpuArchitecture::nodeOption($target, $architectures))->all()];
        }, $workloadRows);
    }

    /**
     * @param  array{project_uuid: string, environment_uuid: string, workload_uuid: string}|null  $routeParameters
     * @return array{text: string, tone: string, time: string, timestamp: string, href: ?string}|null
     */
    private static function lastActivity(Node $node, ?NodeOperation $operation, ?array $routeParameters): ?array
    {
        if ($operation === null) {
            return null;
        }
        $summary = $operation->activitySummary();

        return [
            'text' => $summary['text'],
            'tone' => $summary['tone'],
            'time' => $summary['at']->diffForHumans(),
            'timestamp' => $summary['at']->toIso8601String(),
            'href' => match (true) {
                $operation->isDeployment() && $routeParameters !== null => route(
                    'project.cluster-application.deployment.show',
                    [...$routeParameters, 'deployment_uuid' => $operation->uuid],
                ),
                $operation->status === NodeOperationStatus::UNCERTAIN => route('node.activity', ['node_uuid' => $node->uuid]),
                default => null,
            },
        ];
    }
}
