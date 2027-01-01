<?php

namespace App\Support;

use App\Models\NodeOperation;
use Illuminate\Support\Facades\Cache;

/**
 * Tells stale operation recovery (RecoverStaleOperations) that the worker of an operation still
 * runs. A beat touches `updated_at`. Before a call that can block longer than the stale limit, such
 * as a pre-deployment command, the worker promises its next beat within `$busySeconds`, and
 * recovery skips the operation until then. A worker that runs another job inline, like a move that
 * deploys its target, beats for its own operation too.
 *
 * A job that waits in the queue cannot beat. Its dispatch calls queued(), so recovery neither
 * times out nor replays the operation until the worker starts and beats.
 */
class NodeOperationHeartbeat
{
    /** Fewest seconds between two writes of a poll loop. */
    private const INTERVAL_SECONDS = 30;

    /**
     * Longest wait in the queue that recovery allows: the longest job, a stateful move, can hold a
     * worker this long. After it, recovery treats the job as lost; the job then finds its operation
     * closed or dispatched again and exits.
     */
    public const QUEUE_WAIT_SECONDS = 21600;

    /** @var array<int, int> The time of the last write, by operation ID. */
    private static array $lastBeat = [];

    /** @param  list<int|null>  $operationIds */
    public static function beat(array $operationIds, int $busySeconds = 0): void
    {
        $ids = array_values(array_unique(array_filter($operationIds)));
        if ($busySeconds === 0) {
            $ids = array_values(array_filter($ids, fn (int $id): bool => (self::$lastBeat[$id] ?? 0) <= time() - self::INTERVAL_SECONDS));
        }
        if ($ids === []) {
            return;
        }
        NodeOperation::query()->whereKey($ids)->whereIn('status', NodeOperation::ACTIVE_MOVE_STATUSES)->update(['updated_at' => now()]);
        foreach ($ids as $id) {
            if ($busySeconds > 0) {
                // The next normal beat writes again and ends the promise.
                unset(self::$lastBeat[$id]);
                Cache::put(self::key($id), true, now()->addSeconds($busySeconds + 60));
            } else {
                self::$lastBeat[$id] = time();
                Cache::forget(self::key($id));
            }
        }
    }

    /** A job for the operation was queued. The first beat of its worker ends the promise. */
    public static function queued(int $operationId): void
    {
        unset(self::$lastBeat[$operationId]);
        Cache::put(self::key($operationId), true, now()->addSeconds(self::QUEUE_WAIT_SECONDS));
    }

    public static function isBusy(int $operationId): bool
    {
        return Cache::has(self::key($operationId));
    }

    private static function key(int $operationId): string
    {
        return "node-operation-busy:{$operationId}";
    }
}
