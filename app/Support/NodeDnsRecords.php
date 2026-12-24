<?php

namespace App\Support;

use App\Actions\Node\FetchNodeDiscoveryEndpoints;
use App\Models\Node;
use Throwable;

/**
 * The records of the "Internal DNS" page of a cluster server, for Livewire\Node\InternalDns and
 * Web\Cluster\NodePages\NodeInternalDnsPage.
 */
final class NodeDnsRecords
{
    /** @return array<string, string> The names of the servers of the cluster by private address. */
    public static function nodeNamesByAddress(Node $node): array
    {
        return $node->cluster?->nodes
            ->where('team_id', $node->team_id)
            ->pluck('name', 'wireguard_ip')
            ->all() ?? [];
    }

    /** @return array{endpoints: array<int, array<string, mixed>>, loadError: string|null} */
    public static function read(Node $node): array
    {
        try {
            return ['endpoints' => FetchNodeDiscoveryEndpoints::run($node), 'loadError' => null];
        } catch (Throwable) {
            return ['endpoints' => [], 'loadError' => 'Could not read internal DNS records from this Node.'];
        }
    }

    /**
     * The status badge of a record.
     *
     * @param  array<string, mixed>  $endpoint
     * @return array{status: string, type: 'success'|'error'|'warning'}
     */
    public static function badge(array $endpoint): array
    {
        $isExpired = data_get($endpoint, 'expires_at', 0) <= now()->timestamp;
        $health = $isExpired ? 'expired' : data_get($endpoint, 'health', 'unknown');
        $status = $health === 'unknown' ? data_get($endpoint, 'state', 'unknown') : $health;

        return [
            'status' => str($status)->title()->toString(),
            'type' => match ($status) {
                'healthy', 'running' => 'success',
                'expired', 'unhealthy' => 'error',
                default => 'warning',
            },
        ];
    }
}
