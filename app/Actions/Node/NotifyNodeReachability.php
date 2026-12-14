<?php

namespace App\Actions\Node;

use App\Jobs\SyncNodeClusterDnsRecordsJob;
use App\Models\Node;
use App\Notifications\Node\Reachable;
use App\Notifications\Node\Unreachable;
use Illuminate\Support\Carbon;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Notifies the owning team once per outage when a Node has had no Flux
 * heartbeat for longer than the grace period, and once when it recovers.
 * The grace period absorbs short Sentinel restarts and upgrades. A longer
 * outage of a live Node does not start a failover: the witness check of
 * FailOverNode sees its WireGuard handshakes.
 */
class NotifyNodeReachability
{
    use AsAction;

    public const GRACE_PERIOD_SECONDS = 60;

    /** About how long after its last heartbeat a Node counts as offline and the team gets the unreachable notification. */
    public const OFFLINE_AFTER_SECONDS = Node::FLUX_HEARTBEAT_WINDOW_SECONDS + self::GRACE_PERIOD_SECONDS;

    /**
     * Offline for applications and recovery moves (decision 0014): the team got the unreachable
     * notification after the grace period, and Sentinel still sends no heartbeat.
     */
    public static function isOffline(Node $node): bool
    {
        return $node->unreachable_notified_at !== null && ! $node->hasRecentFluxHeartbeat();
    }

    public function handle(Node $node): void
    {
        if ($node->hasRecentFluxHeartbeat()) {
            $this->handleReachable($node);

            return;
        }

        $this->handleUnreachable($node);
    }

    private function handleReachable(Node $node): void
    {
        // A running failover ends on its own and tells what it moved (decision 0039), unless its job died.
        $staleRun = $node->failover_state === FailOverNode::STATE_RUNNING
            && ($node->failover_started_at === null || $node->failover_started_at->isBefore(now()->subSeconds(FailOverNode::RUN_LIMIT_SECONDS)));
        if ($node->failover_state !== null && ($node->failover_state !== FailOverNode::STATE_RUNNING || $staleRun)) {
            Node::query()->whereKey($node->getKey())->where('failover_state', $node->failover_state)
                ->update(['failover_state' => null, 'failover_started_at' => null]);
        }
        if ($node->unreachable_notified_at !== null) {
            $claimed = Node::query()
                ->whereKey($node->getKey())
                ->whereNotNull('unreachable_notified_at')
                ->update(['unreachable_since' => null, 'unreachable_notified_at' => null]);

            if ($claimed === 1) {
                $node->team?->notify(new Reachable($node));
                $this->syncDnsRecords($node);
            }

            return;
        }

        if ($node->unreachable_since !== null) {
            Node::query()->whereKey($node->getKey())->update(['unreachable_since' => null]);
        }
    }

    private function handleUnreachable(Node $node): void
    {
        if ($node->unreachable_notified_at !== null) {
            return;
        }

        if ($node->unreachable_since === null) {
            Node::query()
                ->whereKey($node->getKey())
                ->whereNull('unreachable_since')
                ->update(['unreachable_since' => now()]);

            return;
        }

        if (Carbon::parse($node->unreachable_since)->isAfter(now()->subSeconds(self::GRACE_PERIOD_SECONDS))) {
            return;
        }

        $claimed = Node::query()
            ->whereKey($node->getKey())
            ->whereNull('unreachable_notified_at')
            ->update(['unreachable_notified_at' => now()]);

        if ($claimed === 1) {
            $node->team?->notify(new Unreachable($node));
            $this->syncDnsRecords($node);
        }
    }

    /** The managed DNS records of the cluster leave out offline ingress Nodes (NodeWorkloadDnsRecords::ingressAddresses()). */
    private function syncDnsRecords(Node $node): void
    {
        if ($node->is_ingress && $node->node_cluster_id !== null) {
            SyncNodeClusterDnsRecordsJob::dispatch($node->node_cluster_id);
        }
    }
}
