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
    /**
     * @param  array<string, string>  $values  Node JSON by node ID; the order is the order of the last reports.
     * @param  list<int>  $sizes  waiting, delayed and running of each queue
     */
    private function __construct(private array $values, private array $sizes) {}

    /**
     * @param  list<array<string, mixed>>  $nodes
     * @param  list<int>  $sizes
     */
    public static function use(array $nodes = [], array $sizes = [0, 0, 0]): void
    {
        $values = array_column(array_map(fn (array $node): array => [$node['id'], json_encode($node)], $nodes), 1, 0);
        Redis::shouldReceive('connection')->andReturn(new self($values, $sizes));
    }

    public function zrange($key, $start, $stop, $options = []): array
    {
        return array_map(strval(...), array_keys($this->values));
    }

    public function mget(array $keys): array
    {
        return array_map(fn (string $key): ?string => $this->values[str_replace('go-workers:node:', '', $key)] ?? null, $keys);
    }

    public function command($method, array $parameters = []): array
    {
        return $this->sizes;
    }
}
