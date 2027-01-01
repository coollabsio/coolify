<?php

namespace App\Http\Controllers\Web\Cluster;

use App\Models\Node;
use App\Models\NodeCluster;
use Illuminate\Http\Request;

/**
 * Finds the cluster or the Node of a Svelte page. A page visit looks in the current team, like the Livewire mount().
 * An action or a poll of an open page looks in all teams of the user, like a mounted Livewire component: the user can
 * switch teams in another tab while the page stays open. The policies then check the role in the team of the record.
 */
trait FindsClusterRecords
{
    protected function findCluster(Request $request, string $uuid): NodeCluster
    {
        abort_unless(nodesInUse(), 404);
        $cluster = NodeCluster::query()->whereIn('team_id', $this->teamIds($request))->where('uuid', $uuid)->firstOrFail();
        $this->authorize('view', $cluster);

        return $cluster;
    }

    protected function findNode(Request $request, string $uuid): Node
    {
        abort_unless(nodesInUse(), 404);
        $node = Node::query()->whereIn('team_id', $this->teamIds($request))->where('uuid', $uuid)->firstOrFail();
        $this->authorize('view', $node);

        return $node;
    }

    /** @return list<int> */
    private function teamIds(Request $request): array
    {
        $isPageVisit = $request->isMethod('GET') && ! $request->hasHeader('X-Inertia-Partial-Component') && ! $request->expectsJson();

        return $isPageVisit
            ? [currentTeam()->id]
            : $request->user()->teams()->pluck('teams.id')->all();
    }
}
