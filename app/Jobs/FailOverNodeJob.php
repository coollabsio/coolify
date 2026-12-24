<?php

namespace App\Jobs;

use App\Actions\Node\FailOverNode;
use App\Models\Node;
use Illuminate\Contracts\Queue\ShouldBeUnique;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;
use Illuminate\Support\Carbon;

/**
 * Runs the automatic failover of one offline Node (decision 0039) step by step. Each step starts
 * at most FailOverNode::CONCURRENCY moves, then the job comes back until every move ended.
 */
class FailOverNodeJob implements ShouldBeUnique, ShouldQueue
{
    use Queueable;

    public int $timeout = 300;

    public int $uniqueFor = FailOverNode::RUN_LIMIT_SECONDS;

    public function __construct(public int $nodeId) {}

    public function uniqueId(): string
    {
        return (string) $this->nodeId;
    }

    /** A rebuild and its move can take long; the run ends after three hours. */
    public function retryUntil(): Carbon
    {
        return now()->addSeconds(FailOverNode::RUN_LIMIT_SECONDS);
    }

    /** A run that ends without FailOverNode::finish() must not leave `running`, or the next outage skips the witness and the delay. */
    public function failed(): void
    {
        Node::query()->whereKey($this->nodeId)->where('failover_state', FailOverNode::STATE_RUNNING)
            ->update(['failover_state' => FailOverNode::STATE_DONE]);
    }

    public function handle(): void
    {
        $node = Node::query()->find($this->nodeId);
        if ($node === null) {
            return;
        }
        $delay = FailOverNode::run($node);
        if ($delay !== null) {
            $this->release($delay);
        }
    }
}
