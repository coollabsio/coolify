<?php

namespace App\Support;

use App\Actions\Node\NotifyNodeReachability;
use App\Actions\Node\ReadImageArchitectures;
use App\Actions\Node\ScaleNodeWorkload;
use App\Enums\NodeOperationStatus;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\NodeOperation;
use App\Models\NodeWorkload;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;

/**
 * What the Scaling page of a cluster application shows, for both UIs: Livewire Project\ClusterApplication\Show and
 * Sections\ClusterScalingSection (Svelte). ScaleNodeWorkload and UpdateNodeWorkloadProxyOptions save it.
 */
final class ClusterScaling
{
    /** The page polls with this interval while replicas deploy or drain. */
    public const POLL_INTERVAL_MS = 3000;

    /**
     * The placements of the workload, one Node for each replica, and the same Nodes without duplicates.
     *
     * @return array{servers: Collection<int, Node>, serverReplicas: array<string, int>, placements: list<array{node: Node, instance: int, label: string}>}
     */
    public static function placements(NodeWorkload $workload): array
    {
        return [
            'servers' => $workload->nodes->unique('id')->sortBy('name')->values(),
            'serverReplicas' => $workload->nodes->countBy('uuid')->all(),
            'placements' => ScaleNodeWorkload::labelledPlacements($workload->nodes),
        ];
    }

    /** The replicas with an unfinished deploy, for example a new replica after a scale up. */
    public static function deployingReplicas(NodeWorkload $workload): int
    {
        return NodeOperation::query()
            ->where('node_workload_id', $workload->id)
            ->whereIn('command_type', NodeOperation::DEPLOYMENT_COMMAND_TYPES)
            ->whereIn('status', array_filter(NodeOperationStatus::cases(), fn (NodeOperationStatus $status): bool => $status->isActive()))
            ->get(['node_id', 'request'])
            ->unique(fn (NodeOperation $operation): string => $operation->node_id.'#'.$operation->instance())
            ->count();
    }

    /**
     * The servers that the user can select for the replicas: workload servers of the cluster. A
     * server of another CPU architecture, or where the user may not place resources, is disabled
     * unless it is selected already (decision 0042).
     *
     * @return list<array{uuid: string, name: string, ip: ?string, replicas: int, offline: bool, description: ?string, disabled: bool}>
     */
    public static function serverOptions(NodeWorkload $workload): array
    {
        $cluster = $workload->cluster();
        if ($cluster === null) {
            return [];
        }
        $architectures = ReadImageArchitectures::forWorkload($workload);
        $selected = $workload->selectedNodes()->pluck('nodes.id');
        $replicas = $workload->nodes()->pluck('nodes.id')->countBy();

        return $cluster->nodes()
            ->where('team_id', $workload->team_id)
            ->orderBy('name')
            ->get()
            ->filter(fn (Node $node): bool => $node->role->runsWorkloads())
            ->map(function (Node $node) use ($architectures, $selected, $replicas): array {
                $reason = CpuArchitecture::mismatch($node, $architectures)
                    ?? (! $selected->contains($node->id) && ! Gate::allows('placeResource', $node) ? 'You may not place resources on this server.' : null);

                return [
                    'uuid' => $node->uuid,
                    'name' => $node->name,
                    'ip' => $node->ip,
                    'replicas' => (int) ($replicas[$node->id] ?? 0),
                    'offline' => NotifyNodeReachability::isOffline($node),
                    'description' => $reason,
                    'disabled' => $reason !== null,
                ];
            })
            ->values()
            ->all();
    }

    /**
     * The servers of the clusters of this application without `ingress.sticky_sessions.v1`.
     *
     * @return list<string>
     */
    public static function serversWithoutStickySessions(NodeWorkload $workload): array
    {
        return NodeCluster::query()->whereKey($workload->clusterIds())->get()
            ->flatMap(fn (NodeCluster $cluster): array => $cluster->nodesWithoutIngressStickySessions())
            ->unique()
            ->values()
            ->all();
    }
}
