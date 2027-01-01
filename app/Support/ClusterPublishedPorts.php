<?php

namespace App\Support;

use App\Actions\Node\PublishNodeWorkloadPort;
use App\Models\Node;
use App\Models\NodePublishedPort;
use App\Models\NodeWorkload;

/**
 * What the Published Ports page of a cluster application or cluster database shows, for both UIs: Livewire
 * Project\ClusterApplication\Show and Sections\ClusterPortsSection (Svelte).
 */
final class ClusterPublishedPorts
{
    /**
     * The published ports, and the servers whose addresses serve them: every server of the cluster.
     *
     * @return array{publishedPorts: list<array{uuid: string, label: string, protocol: string, hostPort: int, containerPort: int, sources: list<string>}>, publishedPortServers: list<array{name: string, ip: string, runsApplication: bool}>, publishedPortsSupported: bool, outboundBlockingSupported: bool}
     */
    public static function for(NodeWorkload $workload): array
    {
        $cluster = $workload->cluster();
        $placements = $workload->nodes->pluck('id')->all();

        return [
            'publishedPorts' => $workload->publishedPorts()->get()->map(fn (NodePublishedPort $port): array => [
                'uuid' => $port->uuid,
                'label' => PublishNodeWorkloadPort::label($port->spec()),
                'protocol' => strtoupper($port->protocol),
                'hostPort' => $port->host_port,
                'containerPort' => $port->container_port,
                'sources' => array_values($port->source_cidrs ?? []),
            ])->all(),
            'publishedPortServers' => $cluster === null ? [] : $cluster->nodes()
                ->where('team_id', $workload->team_id)
                ->orderBy('name')
                ->get()
                ->filter(fn (Node $node): bool => filter_var($node->ip, FILTER_VALIDATE_IP, FILTER_FLAG_IPV4) !== false)
                ->map(fn (Node $node): array => ['name' => $node->name, 'ip' => $node->ip, 'runsApplication' => in_array($node->id, $placements, true)])
                ->values()
                ->all(),
            'publishedPortsSupported' => $cluster?->supportsPublishedPorts() ?? false,
            'outboundBlockingSupported' => $cluster?->supportsOutboundBlocking() ?? false,
        ];
    }
}
