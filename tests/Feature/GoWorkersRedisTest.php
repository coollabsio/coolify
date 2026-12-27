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
    $this->raw->hSet("{$key}:payloads", 'two', json_encode(['id' => 'uuid', 'class' => 'App\\Jobs\\ScheduledTaskJob', 'created_at' => 5]));
    $this->raw->zAdd("{$key}:delayed", $now, 'due', $now + 1, 'later', $now + 2, 'much-later');
    $this->raw->zAdd("{$key}:reserved", $now - 1, 'expired', $now + 1000, 'running');
    $this->raw->rPush("queues:{go-queues:{$this->prefix}inbox}", 'one');

    $job = fn (string $queue, string $id): array => ['id' => $id, 'class' => 'Unknown', 'queue' => $queue, 'queued_at' => null];
    $empty = fn (string $name): array => ['name' => $name, 'waiting' => 0, 'delayed' => 0, 'running' => 0];
    expect(app(GoWorkers::class)->status())->toBe(['nodes' => [], 'queues' => [
        ['name' => 'inbox', 'waiting' => 1, 'delayed' => 0, 'running' => 0], $empty('high'), $empty('deployments'),
        ['name' => 'crons', 'waiting' => 4, 'delayed' => 2, 'running' => 1],
        $empty('webhooks'), $empty('sentinel'), $empty('default'), $empty('maintenance'),
    ], 'queued_jobs' => [
        $job('inbox', 'one'), $job('crons', 'expired'), $job('crons', 'one'),
        [...$job('crons', 'uuid'), 'class' => 'App\\Jobs\\ScheduledTaskJob', 'queued_at' => 5],
        $job('crons', 'due'),
    ], 'delayed_jobs' => [
        // A part of a second counts as a whole one, so a job never seems to be late.
        [...$job('crons', 'later'), 'available_at' => now()->timestamp + 1], [...$job('crons', 'much-later'), 'available_at' => now()->timestamp + 1],
    ], 'schedule' => []]);
});

test('it lists the delayed job that starts first at the top, also from another queue', function () {
    foreach (['high' => 3, 'crons' => 1, 'maintenance' => 2] as $queue => $seconds) {
        $this->raw->zAdd("queues:{go-queues:{$this->prefix}ready:{$queue}}:delayed", now()->addSeconds($seconds)->getTimestampMs(), $queue);
    }

    expect(array_column(app(GoWorkers::class)->status()['delayed_jobs'], 'id'))->toBe(['crons', 'maintenance', 'high']);
});

test('it lists the first 50 jobs of each queue', function () {
    foreach (['crons', 'default'] as $queue) {
        $this->raw->rPush("queues:{go-queues:{$this->prefix}ready:{$queue}}", ...array_map(strval(...), range(1, 51)));
    }

    $jobs = collect(app(GoWorkers::class)->status()['queued_jobs']);

    expect($jobs->countBy('queue')->all())->toBe(['crons' => 50, 'default' => 50])
        ->and($jobs->first()['id'])->toBe('1')->and($jobs->last()['id'])->toBe('50');
});
