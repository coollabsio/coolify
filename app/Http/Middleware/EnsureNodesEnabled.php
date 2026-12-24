<?php

namespace App\Http\Middleware;

use Closure;
use Illuminate\Http\Request;
use Symfony\Component\HttpFoundation\Response;

/**
 * Cluster routes do not exist while Nodes are off in Settings > Advanced and no Node exists, like
 * the cluster pages. When Nodes exist, the routes stay so that owners can stop and delete them
 * (nodesInUse()). The `create` mode (`nodes.enabled:create`) needs Nodes on: it guards the routes
 * that add clusters, Nodes, cluster workloads, previews, or volumes.
 */
class EnsureNodesEnabled
{
    /**
     * @param  Closure(Request): (Response)  $next
     */
    public function handle(Request $request, Closure $next, ?string $mode = null): Response
    {
        abort_unless($mode === 'create' ? nodesEnabled() : nodesInUse(), 404);

        return $next($request);
    }
}
