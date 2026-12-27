<?php

namespace Tests\Support;

use Illuminate\Redis\Connections\PhpRedisConnection;
use Illuminate\Support\Facades\Redis;

/**
 * Gives App\Services\GoWorkers the Redis values of a Go worker without a Redis server. The queue sizes are fixed: the
 * real script is in tests/Feature/GoWorkersRedisTest.php.
 */
final class FakeGoWorkersRedis extends PhpRedisConnection
{
    /** @var array<string, int> the seconds of each pause, by key */
    public static array $pauses = [];

    /**
     * @param  array<string, string>  $values  Node JSON by node ID; the order is the order of the last reports.
     * @param  list<int>  $sizes  waiting, delayed and running of each queue
     * @param  list<array{string, string, int, int}>  $queued  ID, class, time and start of the jobs in the inbox. A start of 0 is a waiting job
     * @param  list<array<string, mixed>>  $schedule
     */
    private function __construct(private array $values, private array $sizes, private array $queued, private array $schedule) {}

    /**
     * @param  list<array<string, mixed>>  $nodes
     * @param  list<int>  $sizes
     */
    public static function use(array $nodes = [], array $sizes = [0, 0, 0], array $queued = [], array $schedule = []): void
    {
        self::$pauses = [];
        $values = array_column(array_map(fn (array $node): array => [$node['id'], json_encode($node)], $nodes), 1, 0);
        Redis::shouldReceive('connection')->andReturn(new self($values, $sizes, $queued, $schedule));
    }

    public function zrange($key, $start, $stop, $options = []): array
    {
        return array_map(strval(...), array_keys($this->values));
    }

    public function get($key): ?string
    {
        return $key === 'go-scheduler:schedule' && $this->schedule !== [] ? json_encode($this->schedule) : null;
    }

    public function mget(array $keys): array
    {
        return array_map(fn (string $key): ?string => $this->values[str_replace('go-workers:node:', '', $key)] ?? null, $keys);
    }

    /** Keeps only the pauses: the worker, which is not here, reports the new state. */
    public function setex($key, $seconds, $value): bool
    {
        self::$pauses[$key] = $seconds;

        return true;
    }

    public function del(...$keys): int
    {
        $count = count(array_intersect_key(self::$pauses, array_flip($keys)));
        self::$pauses = array_diff_key(self::$pauses, array_flip($keys));

        return $count;
    }

    public function command($method, array $parameters = []): array
    {
        // The script for the queued jobs has four keys, and the one for the sizes has three.
        return match (true) {
            $parameters[2] === 3 => $this->sizes,
            str_ends_with($parameters[3], 'inbox}') => array_map(array_values(...), [
                array_filter($this->queued, fn (array $job): bool => $job[3] === 0), array_filter($this->queued, fn (array $job): bool => $job[3] > 0),
            ]),
            default => [[], []],
        };
    }
}
