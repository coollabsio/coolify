<?php

namespace App\Actions\Node;

use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\User;
use DomainException;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Makes an ingress Node the certificate issuer of its cluster. The Node keeps the role until it
 * cannot issue; SyncNodeReachability then moves the role to another ingress Node.
 */
class SetNodeTlsIssuer
{
    use AsAction;

    public function handle(NodeCluster $cluster, Node $node, User $user): void
    {
        Gate::forUser($user)->authorize('update', $cluster);
        if ($node->team_id !== $cluster->team_id || $node->node_cluster_id !== $cluster->id) {
            throw new DomainException('The server does not belong to this cluster.');
        }
        if ($cluster->ingress_tls_issuer_node_id === $node->id) {
            return;
        }
        if (! $cluster->supportsIngressTls() || ! $cluster->canIssueTls($node)) {
            throw new DomainException('Only an online ingress server with HTTPS can be the certificate issuer.');
        }
        if ($cluster->isRotatingIngressTlsKey()) {
            throw new DomainException('Wait until the HTTPS key rotation is done.');
        }

        $cluster->update(['ingress_tls_issuer_node_id' => $node->id]);
        QueueNodeClusterNetworkRevision::run($cluster, $user);
    }
}
