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
 * @phpstan-type QueuedJob array{id: string, class: string, queue: string, queued_at: ?int, available_at: ?int}
 */
class GoWorkers
{
    /**
     * handoff.Queues in backend/internal/handoff/handoff.go, the most urgent one first.
     */
    public const QUEUES = ['high', 'deployments', 'crons', 'webhooks', 'sentinel', 'default', 'maintenance'];

    /** Must be equal to pausedFor in backend/internal/live/nodes.go. */
    private const PAUSE_SECONDS = 7 * 24 * 60 * 60;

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

    private const QUEUED_PER_QUEUE = 50;

    /**
     * The next jobs of a queue in the order in which the Go worker takes them. backend/internal/live/status.go has the
     * same script.
     */
    private const QUEUED = <<<'LUA'
        local now, limit, jobs = ARGV[1], tonumber(ARGV[2]), {}
        local function add(id, due)
            if #jobs >= limit then return end
            local ok, job = pcall(cjson.decode, redis.call('hget', KEYS[4], id) or '')
            if not ok or type(job) ~= 'table' then job = {} end
            jobs[#jobs + 1] = {
                type(job.id) == 'string' and job.id or id, type(job.class) == 'string' and job.class or 'Unknown',
                tonumber(job.created_at) or 0, due,
            }
        end
        for _, id in ipairs(redis.call('zrangebyscore', KEYS[3], '-inf', now, 'limit', 0, limit)) do add(id, 0) end
        for _, id in ipairs(redis.call('lrange', KEYS[1], 0, limit - 1)) do add(id, 0) end
        for _, id in ipairs(redis.call('zrangebyscore', KEYS[2], '-inf', now, 'limit', 0, limit)) do add(id, 0) end
        local later = redis.call('zrangebyscore', KEYS[2], '(' .. now, '+inf', 'withscores', 'limit', 0, limit)
        for i = 1, #later, 2 do add(later[i], math.ceil(tonumber(later[i + 1]) / 1000)) end
        return jobs
        LUA;

    /**
     * @return array{nodes: list<Node>, queues: list<QueueSize>, queued_jobs: list<QueuedJob>}
     */
    public function status(): array
    {
        $redis = Redis::connection();

        $prefix = 'go-queues:'.config('database.redis.options.prefix');
        $queues = $jobs = [];
        foreach (['inbox' => "{$prefix}inbox"] + array_combine(self::QUEUES, array_map(fn (string $name): string => "{$prefix}ready:{$name}", self::QUEUES)) as $name => $queue) {
            $queues[] = $this->size($redis, $name, $queue);
            array_push($jobs, ...$this->queued($redis, $name, $queue));
        }

        return ['nodes' => $this->nodes($redis), 'queues' => $queues, 'queued_jobs' => $jobs];
    }

    /**
     * A paused worker finishes its running jobs and takes no new one, until it continues or restarts. Returns false when
     * no worker of the host reported.
     */
    public function setPaused(string $host, bool $paused, string $source): bool
    {
        $redis = Redis::connection();
        if (! in_array($host, array_column($this->nodes($redis), 'host'), true)) {
            return false;
        }
        $paused ? self::pause($host) : self::continue($host);
        auditLog($source.'.worker.'.($paused ? 'paused' : 'continued'), ['team_id' => null, 'resource' => 'instance', 'host' => $host]);

        return true;
    }

    public static function pause(string $host): void
    {
        Redis::connection()->setex("go-workers:paused:{$host}", self::PAUSE_SECONDS, time());
    }

    /**
     * Returns false when the host was not paused.
     */
    public static function continue(string $host): bool
    {
        return (bool) Redis::connection()->del("go-workers:paused:{$host}");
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
     * The arguments of a job can hold secrets, so they are not in the list.
     *
     * @return list<QueuedJob>
     */
    private function queued(Connection $redis, string $name, string $queue): array
    {
        $key = "queues:{{$queue}}";
        $jobs = $redis->command('rawCommand', [
            'EVAL', self::QUEUED, 4, $key, "{$key}:delayed", "{$key}:reserved", "{$key}:payloads", now()->getTimestampMs(), self::QUEUED_PER_QUEUE,
        ]);
        if (! is_array($jobs)) {
            throw new RuntimeException('Cannot read the Go queues.');
        }

        return array_map(fn (array $job): array => [
            'id' => $job[0], 'class' => $job[1], 'queue' => $name, 'queued_at' => $job[2] ?: null, 'available_at' => $job[3] ?: null,
        ], $jobs);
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
