<?php

namespace App\Services;

use Illuminate\Redis\Connections\Connection;
use Illuminate\Support\Facades\Redis;
use RuntimeException;

/**
 * The Go worker nodes and the sizes of the Go queues, as backend/internal/live/status.go reads them.
 *
 * @phpstan-type Pool array{name: string, queues: list<string>, slots: int, busy: int}
 * @phpstan-type Job array{id: string, class: string, queue: string, attempt: int, started_at: int}
 * @phpstan-type Node array{id: string, host: string, version: string, state: string, scheduler: bool, started_at: int, seen_at: int, pools: list<Pool>, jobs: list<Job>}
 * @phpstan-type QueueSize array{name: string, waiting: int, delayed: int, running: int}
 */
class GoWorkers
{
    /**
     * handoff.Queues in backend/internal/handoff/handoff.go, the most urgent one first.
     */
    public const QUEUES = ['high', 'deployments', 'crons', 'webhooks', 'sentinel', 'default', 'maintenance'];

    /**
     * The counts of `sizes` in go.laravel.com/queue/redisqueue. A due job and an expired lease count as waiting.
     */
    private const SIZES = <<<'LUA'
        local due = redis.call('zcount', KEYS[2], '-inf', ARGV[1])
        local lapsed = redis.call('zcount', KEYS[3], '-inf', ARGV[1])
        return {
            redis.call('llen', KEYS[1]) + due + lapsed,
            redis.call('zcard', KEYS[2]) - due,
            redis.call('zcard', KEYS[3]) - lapsed,
        }
        LUA;

    /**
     * @return array{nodes: list<Node>, queues: list<QueueSize>}
     */
    public function status(): array
    {
        $redis = Redis::connection();

        return ['nodes' => $this->nodes($redis), 'queues' => $this->queues($redis)];
    }

    /**
     * The workers that reported in the last 45 seconds. The key of an older one has expired.
     *
     * @return list<Node>
     */
    private function nodes(Connection $redis): array
    {
        $ids = $redis->zrange('go-workers:nodes', 0, -1);
        if (! $ids) {
            return [];
        }

        $nodes = [];
        foreach ($redis->mget(array_map(fn (string $id): string => "go-workers:node:{$id}", $ids)) as $value) {
            $node = is_string($value) ? json_decode($value, true) : null;
            if (is_array($node)) {
                $nodes[] = $node;
            }
        }
        usort($nodes, fn (array $a, array $b): int => strcmp($a['host'], $b['host'])
            ?: $a['started_at'] <=> $b['started_at']
            ?: strcmp($a['id'], $b['id']));

        return $nodes;
    }

    /**
     * @return list<QueueSize>
     */
    private function queues(Connection $redis): array
    {
        $prefix = 'go-queues:'.config('database.redis.options.prefix');
        $queues = [$this->size($redis, 'inbox', "{$prefix}inbox")];
        foreach (self::QUEUES as $name) {
            $queues[] = $this->size($redis, $name, "{$prefix}ready:{$name}");
        }

        return $queues;
    }

    /**
     * rawCommand() does not add the prefix of the connection, which these keys do not have.
     *
     * @return QueueSize
     */
    private function size(Connection $redis, string $name, string $queue): array
    {
        $key = "queues:{{$queue}}";
        $counts = $redis->command('rawCommand', [
            'EVAL', self::SIZES, 3, $key, "{$key}:delayed", "{$key}:reserved", now()->getTimestampMs(),
        ]);
        if (! is_array($counts)) {
            throw new RuntimeException('Cannot read the Go queues.');
        }

        return ['name' => $name, 'waiting' => $counts[0], 'delayed' => $counts[1], 'running' => $counts[2]];
    }
}
