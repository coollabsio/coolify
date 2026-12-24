<?php

use App\Services\GoWorkers;
use Illuminate\Support\Facades\Redis;

/*
 * Reads a real Redis, with the keys that backend/internal/live/nodes.go and go.laravel.com/queue/redisqueue write.
 * Only for the disposable Redis of scripts/laravel-go-containers.sh: the test deletes all its keys.
 */
beforeEach(function () {
    if (! getenv('LARAVEL_GO_PG_CONTAINER')) {
        $this->markTestSkipped('Needs the disposable Redis of scripts/laravel-go-containers.sh.');
    }
    $prefix = (string) getenv('REDIS_PREFIX');
    config(['database.redis.options.prefix' => $prefix]);
    Redis::purge('default');
    $this->travelTo('2026-12-24 10:00:00');
    $this->raw = new \Redis;
    $this->raw->connect(getenv('REDIS_HOST'), (int) getenv('REDIS_PORT'));
    $this->raw->flushDb();
    $this->prefix = $prefix;
});

afterEach(function () {
    if (isset($this->raw)) {
        $this->raw->flushDb();
    }
});

test('it reads the nodes that still have a report', function () {
    $node = ['id' => 'b', 'host' => 'coolify-a', 'started_at' => 5];
    $this->raw->zAdd("{$this->prefix}go-workers:nodes", 1, 'gone', 2, 'b', 3, 'a');
    $this->raw->set("{$this->prefix}go-workers:node:b", json_encode($node));
    $this->raw->set("{$this->prefix}go-workers:node:a", json_encode(['id' => 'a'] + $node));

    expect(app(GoWorkers::class)->status()['nodes'])->toBe([['id' => 'a'] + $node, $node]);
});

test('it counts a due job and an expired lease as waiting', function () {
    $now = now()->getTimestampMs();
    $key = "queues:{go-queues:{$this->prefix}ready:crons}";
    $this->raw->rPush($key, 'one', 'two');
    $this->raw->zAdd("{$key}:delayed", $now, 'due', $now + 1, 'later', $now + 2, 'much-later');
    $this->raw->zAdd("{$key}:reserved", $now - 1, 'expired', $now + 1000, 'running');
    $this->raw->rPush("queues:{go-queues:{$this->prefix}inbox}", 'one');

    $empty = fn (string $name): array => ['name' => $name, 'waiting' => 0, 'delayed' => 0, 'running' => 0];
    expect(app(GoWorkers::class)->status())->toBe(['nodes' => [], 'queues' => [
        ['name' => 'inbox', 'waiting' => 1, 'delayed' => 0, 'running' => 0], $empty('high'), $empty('deployments'),
        ['name' => 'crons', 'waiting' => 4, 'delayed' => 2, 'running' => 1],
        $empty('webhooks'), $empty('sentinel'), $empty('default'), $empty('maintenance'),
    ]]);
});
