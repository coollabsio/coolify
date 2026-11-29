<?php

namespace App\Http\Middleware;

use Closure;
use Illuminate\Http\Request;
use Symfony\Component\HttpFoundation\Response;

/**
 * Cluster routes do not exist while Nodes are off in Settings > Advanced, like the cluster pages.
 */
class EnsureNodesEnabled
{
    /**
     * @param  Closure(Request): (Response)  $next
     */
    public function handle(Request $request, Closure $next): Response
    {
        abort_unless(nodesEnabled(), 404);

        return $next($request);
    }
}
