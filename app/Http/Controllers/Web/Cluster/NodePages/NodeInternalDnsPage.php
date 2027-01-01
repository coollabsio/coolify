<?php

namespace App\Http\Controllers\Web\Cluster\NodePages;

use App\Models\Node;
use App\Support\NodeDnsRecords;
use Carbon\Carbon;
use Illuminate\Http\Request;
use Illuminate\Support\Str;

/**
 * The "Internal DNS" page of a cluster server (Livewire\Node\InternalDns).
 */
class NodeInternalDnsPage extends NodePage
{
    public static function routeName(): string
    {
        return 'node.internal-dns';
    }

    public static function component(): string
    {
        return 'Node/InternalDns';
    }

    public function title(Node $node): string
    {
        return 'Internal DNS | '.Str::limit($node->name, 24).' | Coolify';
    }

    public function props(Node $node, Request $request): array
    {
        abort_unless(nodesEnabled(), 404);

        return ['records' => fn () => $this->records($node)];
    }

    /** @return array{error: string|null, endpoints: list<array<string, mixed>>} */
    private function records(Node $node): array
    {
        $nodeNames = NodeDnsRecords::nodeNamesByAddress($node);
        ['endpoints' => $endpoints, 'loadError' => $loadError] = NodeDnsRecords::read($node);

        return [
            'error' => $loadError,
            'endpoints' => array_map(function (array $endpoint) use ($nodeNames): array {
                $ownerNodeIp = data_get($endpoint, 'owner_node_ip');
                $updatedAt = Carbon::createFromTimestamp(data_get($endpoint, 'updated_at'));

                return [
                    'hostname' => data_get($endpoint, 'hostname'),
                    'address' => data_get($endpoint, 'container_ip'),
                    'server' => $nodeNames[$ownerNodeIp] ?? 'Unknown server',
                    'serverAddress' => $ownerNodeIp,
                    'badge' => NodeDnsRecords::badge($endpoint),
                    'updatedAt' => $updatedAt->toIso8601String(),
                    'updated' => $updatedAt->diffForHumans(),
                ];
            }, array_values($endpoints)),
        ];
    }
}
