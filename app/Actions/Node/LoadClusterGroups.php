<?php

namespace App\Actions\Node;

use App\Models\Node;
use App\Models\NodeCluster;
use Illuminate\Database\Eloquent\Collection;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The cluster groups of the Servers page: the clusters of a team with their servers (Node models), and the servers
 * without a cluster. Livewire\NodeCluster\Index and its Svelte version (Web\ServerController::index()) use it.
 */
class LoadClusterGroups
{
    use AsAction;

    /**
     * @return array{clusters: Collection<int, NodeCluster>, unassignedNodes: Collection<int, Node>, sentinelRelease: array{version: string, digest: string, image: string}|null}
     */
    public function handle(int $teamId): array
    {
        return [
            'clusters' => NodeCluster::query()
                ->where('team_id', $teamId)
                ->with(['nodes' => fn ($query) => $query->where('team_id', $teamId)->orderBy('name')])
                ->orderBy('name')
                ->get(),
            'unassignedNodes' => Node::query()->where('team_id', $teamId)->whereNull('node_cluster_id')->orderBy('name')->get(),
            // The server table marks each server that needs a Sentinel upgrade.
            'sentinelRelease' => FetchLatestSentinelRelease::run(),
        ];
    }
}
