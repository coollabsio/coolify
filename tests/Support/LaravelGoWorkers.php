<?php

namespace Tests\Support;

use App\Jobs\RemoveContainerJob;
use App\Models\Server;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Queue;
use Redis;

/**
 * Two Go worker nodes and jobs on the Go queues of the disposable Redis, for the workers page, API route and MCP tool.
 */
final class LaravelGoWorkers
{
    /** What fill() writes: name => [waiting, delayed, running]. */
    public const array QUEUES = [
        'inbox' => [1, 0, 0], 'high' => [2, 0, 1], 'deployments' => [0, 3, 0], 'crons' => [2, 1, 1], 'webhooks' => [0, 0, 0], 'sentinel' => [0, 0, 0], 'default' => [0, 0, 0], 'maintenance' => [0, 0, 0],
    ];

    private const array SCHEDULE = [
        ['name' => 'App\\Jobs\\PullChangelog', 'cron' => '0 * * * *', 'timezone' => 'Europe/Budapest', 'next_run_at' => 4_102_444_800],
        ['name' => 'uploads:clear', 'cron' => 'never', 'timezone' => 'UTC', 'next_run_at' => null],
    ];

    public static function fill(): void
    {
        $redis = self::redis();
        $redis->set(self::key('go-scheduler:schedule'), json_encode(self::SCHEDULE, JSON_THROW_ON_ERROR));
        // The order of the scores differs from the order of the page, and one ID has no report anymore.
        foreach (self::nodes() as $at => $node) {
            $redis->zAdd(self::key('go-workers:nodes'), time() - $at, $node['id']);
            $redis->set(self::key('go-workers:node:'.$node['id']), json_encode($node, JSON_THROW_ON_ERROR));
        }
        $redis->zAdd(self::key('go-workers:nodes'), time(), 'gone');

        $waiting = ['inbox' => 1, 'high' => 2];
        // The runtimes have different clocks in some tests, so each time is far away.
        [$past, $future] = [1, 4_102_444_800_000];
        foreach ($waiting as $name => $count) {
            foreach (range(1, $count) as $id) {
                $redis->rPush(self::queue($name), "waiting-$id");
            }
        }
        $redis->zAdd(self::queue('high').':reserved', $future, 'running');
        foreach (['a', 'b', 'c'] as $id) {
            $redis->zAdd(self::queue('deployments').':delayed', $future, $id);
        }
        $redis->hSet(self::queue('high').':payloads', 'waiting-1', json_encode(['class' => 'App\\Jobs\\ServerCheckJob', 'args' => 'secret', 'id' => 'job-2', 'created_at' => 1_790_000_010]));
        $redis->hSet(self::queue('high').':payloads', 'waiting-2', 'broken');
        $redis->hSet(self::queue('deployments').':payloads', 'b', json_encode(['class' => 'App\\Jobs\\ApplicationDeploymentJob', 'args' => 'secret', 'id' => 'job-3', 'created_at' => 1_790_000_020]));
        // A due job and the job of a dead worker wait again.
        foreach (['delayed', 'reserved'] as $set) {
            $redis->zAdd(self::queue('crons').":$set", $past, 'old', $future, 'new');
        }
    }

    /** One running worker on this host with the pool "default". */
    public static function report(string $host): void
    {
        $node = ['id' => $host, 'host' => $host, 'version' => '4.7.13', 'state' => 'running', 'scheduler' => false, 'started_at' => 1_790_000_000, 'seen_at' => 1_790_000_100,
            'pools' => [['name' => 'default', 'queues' => ['default'], 'slots' => 2, 'default_slots' => 2, 'busy' => 0]], 'jobs' => []];
        self::redis()->zAdd(self::key('go-workers:nodes'), time(), $host);
        self::redis()->set(self::key("go-workers:node:$host"), json_encode($node, JSON_THROW_ON_ERROR));
    }

    /**
     * Three failed jobs, the oldest one first: one of PHP that can run again, one of Go, and one with a broken payload.
     *
     * @return list<string> the UUIDs
     */
    public static function fail(): array
    {
        LaravelGoQueue::clear();
        Queue::connection('redis')->push(new RemoveContainerJob(Server::query()->orderBy('id')->firstOrFail()->id, 'failed'));
        [[$queue, $payload]] = LaravelGoQueue::payloads();
        LaravelGoQueue::clear();
        $rows = [
            '00000000-0000-4000-8000-000000000001' => [$queue, $payload, "RuntimeException: Größe unknown in /app/x.php:1\nStack trace:\n#0 secret"],
            '00000000-0000-4000-8000-000000000002' => ['high', json_encode(['displayName' => 'App\\Queue\\GoHandoff', 'data' => ['class' => 'App\\Jobs\\DatabaseBackupJob', 'args' => 'secret'], 'tags' => ['App\\Models\\Server:1']]), str_repeat('ß', 600)],
            '00000000-0000-4000-8000-000000000003' => ['default', 'broken', ''],
        ];
        foreach ($rows as $uuid => [$queue, $payload, $exception]) {
            DB::table('failed_jobs')->insert(['uuid' => $uuid, 'connection' => 'redis', 'queue' => $queue, 'payload' => $payload, 'exception' => $exception, 'failed_at' => '2026-01-02 03:04:05']);
        }

        return array_keys($rows);
    }

    /** @return list<array{uuid: string, class: string, error: string, failed_at: int}> what the page and the API show after fail() */
    public static function failed(): array
    {
        return [
            ['uuid' => '00000000-0000-4000-8000-000000000003', 'class' => 'Unknown', 'error' => '', 'failed_at' => 1_767_323_045],
            ['uuid' => '00000000-0000-4000-8000-000000000002', 'class' => 'App\\Jobs\\DatabaseBackupJob', 'error' => str_repeat('ß', 500), 'failed_at' => 1_767_323_045],
            ['uuid' => '00000000-0000-4000-8000-000000000001', 'class' => 'App\\Jobs\\RemoveContainerJob', 'error' => 'RuntimeException: Größe unknown in /app/x.php:1', 'failed_at' => 1_767_323_045],
        ];
    }

    /** @return array<string, array<string, mixed>> what the page shows for each failed job after fail(), by UUID */
    public static function details(): array
    {
        [$broken, $go, $php] = self::failed();

        return array_column([
            [...$broken, 'queue' => 'default', 'tags' => [], 'exception' => ''],
            [...$go, 'queue' => null, 'tags' => ['App\\Models\\Server:1'], 'exception' => str_repeat('ß', 600)],
            [...$php, 'queue' => 'default', 'tags' => [], 'exception' => "RuntimeException: Größe unknown in /app/x.php:1\nStack trace:\n#0 secret"],
        ], null, 'uuid');
    }

    /** Makes each read of the queues fail. */
    public static function breakQueues(): void
    {
        self::clear();
        self::redis()->set(self::queue('inbox'), 'no list');
    }

    /** @return list<string> the hosts that must not start a job */
    public static function paused(): array
    {
        $hosts = [];
        foreach (self::redis()->keys(self::key('go-workers:paused:*')) as $key) {
            // The worker reads any value. A pause without an end would stay after the node is gone.
            expect(self::redis()->ttl($key))->toBeGreaterThan(6 * 86400)->toBeLessThanOrEqual(7 * 86400);
            $hosts[] = substr($key, strlen(self::key('go-workers:paused:')));
        }
        sort($hosts);

        return $hosts;
    }

    /** @return array<string, string> the saved slots by pool of a self-hosted instance */
    public static function slots(): array
    {
        return self::redis()->hGetAll(self::key('go-workers:slots'));
    }

    public static function clear(): void
    {
        $redis = self::redis();
        foreach ([...$redis->keys(self::key('go-workers:*')), ...$redis->keys('queues:{go-queues:*'), self::key('go-scheduler:schedule')] as $key) {
            $redis->del($key);
        }
    }

    /** @return array{nodes: list<array<string, mixed>>, queues: list<array<string, mixed>>, queued_jobs: list<array<string, mixed>>, delayed_jobs: list<array<string, mixed>>, schedule: list<array<string, mixed>>} */
    public static function expected(): array
    {
        [$second, $paused, $first] = self::nodes();

        $job = fn (string $queue, string $id, string $class = 'Unknown', ?int $queuedAt = null): array => ['id' => $id, 'class' => $class, 'queue' => $queue, 'queued_at' => $queuedAt];

        return ['nodes' => [$paused, $first, $second], 'queues' => self::queues(self::QUEUES), 'queued_jobs' => [
            $job('inbox', 'waiting-1'),
            $job('high', 'job-2', 'App\\Jobs\\ServerCheckJob', 1_790_000_010), $job('high', 'waiting-2'),
            $job('crons', 'old'), $job('crons', 'old'),
        ], 'delayed_jobs' => array_map(fn (array $job): array => [...$job, 'available_at' => 4_102_444_800], [
            $job('deployments', 'a'), $job('deployments', 'job-3', 'App\\Jobs\\ApplicationDeploymentJob', 1_790_000_020), $job('deployments', 'c'), $job('crons', 'new'),
        ]), 'schedule' => self::SCHEDULE];
    }

    /** @return array{nodes: list<array<string, mixed>>, queues: list<array<string, mixed>>, queued_jobs: list<array<string, mixed>>, delayed_jobs: list<array<string, mixed>>, schedule: list<array<string, mixed>>} */
    public static function nothing(): array
    {
        return ['nodes' => [], 'queues' => self::queues(array_map(fn (): array => [0, 0, 0], self::QUEUES)), 'queued_jobs' => [], 'delayed_jobs' => [], 'schedule' => []];
    }

    /**
     * @param  array<string, array{int, int, int}>  $sizes
     * @return list<array<string, mixed>>
     */
    private static function queues(array $sizes): array
    {
        return array_map(fn (string $name, array $size): array => ['name' => $name, 'waiting' => $size[0], 'delayed' => $size[1], 'running' => $size[2]], array_keys($sizes), $sizes);
    }

    /** @return list<array<string, mixed>> */
    private static function nodes(): array
    {
        $queues = ['high', 'deployments', 'crons', 'webhooks', 'sentinel', 'default', 'maintenance'];
        $node = ['version' => '4.7.13', 'state' => 'running', 'scheduler' => false, 'started_at' => 1_790_000_000, 'seen_at' => 1_790_000_100, 'pools' => [], 'jobs' => []];

        return [
            ['id' => 'n-1', 'host' => 'node-b', ...$node, 'started_at' => 1_790_000_050],
            ['id' => 'n-3', 'host' => 'node-a', ...$node, 'state' => 'paused', 'pools' => [['name' => 'default', 'queues' => $queues, 'slots' => 4, 'default_slots' => 4, 'busy' => 0]]],
            ['id' => 'n-2', 'host' => 'node-b', ...$node, 'scheduler' => true,
                'pools' => [['name' => 'deployments', 'queues' => ['deployments'], 'slots' => 2, 'default_slots' => 2, 'busy' => 0], ['name' => 'rest', 'queues' => ['high', 'crons'], 'slots' => 8, 'default_slots' => 8, 'busy' => 1]],
                'jobs' => [['id' => 'job-1', 'class' => 'App\\Jobs\\DatabaseBackupJob', 'queue' => 'crons', 'attempt' => 2, 'started_at' => 1_790_000_090]]],
        ];
    }

    private static function key(string $name): string
    {
        return getenv('REDIS_PREFIX').$name;
    }

    private static function queue(string $name): string
    {
        return 'queues:{go-queues:'.getenv('REDIS_PREFIX').($name === 'inbox' ? 'inbox' : "ready:$name").'}';
    }

    private static function redis(): Redis
    {
        $redis = new Redis;
        $redis->connect('127.0.0.1', (int) getenv('REDIS_PORT'));
        $redis->select((int) getenv('REDIS_DB'));

        return $redis;
    }
}
