<?php

use App\Console\Commands\CleanupRedis;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Redis;

uses(RefreshDatabase::class);

beforeEach(function () {
    config(['horizon.prefix' => 'horizon:']);
});

it('handles Redis scan returning false gracefully', function () {
    // Mock Redis connection
    $redisMock = Mockery::mock();

    // Mock scan() returning false (error case)
    $redisMock->shouldReceive('scan')
        ->once()
        ->with(0, ['match' => '*', 'count' => 100])
        ->andReturn(false);

    // Mock keys() for initial scan and overlapping queues cleanup
    $redisMock->shouldReceive('keys')
        ->with('*')
        ->andReturn([]);

    Redis::shouldReceive('connection')
        ->with('horizon')
        ->andReturn($redisMock);

    // Run the command in dry-run mode with restart flag to trigger cleanupStuckJobs
    // Use skip-overlapping to avoid additional keys() calls
    $this->artisan(CleanupRedis::class, ['--dry-run' => true, '--restart' => true, '--skip-overlapping' => true])
        ->expectsOutputToContain('Redis cleanup: would delete')
        ->expectsOutputToContain('Redis scan failed, stopping key retrieval')
        ->assertSuccessful();
});

it('successfully scans Redis keys when scan returns valid results', function () {
    // Mock Redis connection
    $redisMock = Mockery::mock();

    // Mock successful scan() that returns keys
    // First iteration returns cursor 1 and some keys
    $redisMock->shouldReceive('scan')
        ->once()
        ->with(0, ['match' => '*', 'count' => 100])
        ->andReturn([1, ['horizon:job:1', 'horizon:job:2']]);

    // Second iteration returns cursor 0 (end of scan) and more keys
    $redisMock->shouldReceive('scan')
        ->once()
        ->with(1, ['match' => '*', 'count' => 100])
        ->andReturn([0, ['horizon:job:3']]);

    // Mock keys() for initial scan
    $redisMock->shouldReceive('keys')
        ->with('*')
        ->andReturn([]);

    // Mock command() for type checking on each key
    $redisMock->shouldReceive('command')
        ->with('type', Mockery::any())
        ->andReturn(5); // Hash type

    // Mock command() for hgetall to get job data
    $redisMock->shouldReceive('command')
        ->with('hgetall', Mockery::any())
        ->andReturn([
            'status' => 'processing',
            'reserved_at' => time() - 60, // Started 1 minute ago
            'payload' => json_encode(['displayName' => 'TestJob']),
        ]);

    Redis::shouldReceive('connection')
        ->with('horizon')
        ->andReturn($redisMock);

    // Run the command with restart flag to trigger cleanupStuckJobs
    $this->artisan(CleanupRedis::class, ['--dry-run' => true, '--restart' => true, '--skip-overlapping' => true])
        ->expectsOutputToContain('Redis cleanup: would delete')
        ->assertSuccessful();
});

it('handles empty scan results gracefully', function () {
    // Mock Redis connection
    $redisMock = Mockery::mock();

    // Mock scan() returning empty results
    $redisMock->shouldReceive('scan')
        ->once()
        ->with(0, ['match' => '*', 'count' => 100])
        ->andReturn([0, []]); // Cursor 0 and no keys

    // Mock keys() for initial scan
    $redisMock->shouldReceive('keys')
        ->with('*')
        ->andReturn([]);

    Redis::shouldReceive('connection')
        ->with('horizon')
        ->andReturn($redisMock);

    // Run the command with restart flag
    $this->artisan(CleanupRedis::class, ['--dry-run' => true, '--restart' => true, '--skip-overlapping' => true])
        ->expectsOutputToContain('Redis cleanup: would delete')
        ->assertSuccessful();
});

it('uses lowercase option keys for scan', function () {
    // Mock Redis connection
    $redisMock = Mockery::mock();

    // Verify that scan is called with lowercase keys: 'match' and 'count'
    $redisMock->shouldReceive('scan')
        ->once()
        ->with(0, ['match' => '*', 'count' => 100])
        ->andReturn([0, []]);

    // Mock keys() for initial scan
    $redisMock->shouldReceive('keys')
        ->with('*')
        ->andReturn([]);

    Redis::shouldReceive('connection')
        ->with('horizon')
        ->andReturn($redisMock);

    // Run the command with restart flag
    $this->artisan(CleanupRedis::class, ['--dry-run' => true, '--restart' => true, '--skip-overlapping' => true])
        ->assertSuccessful();
});

it('deletes the overlap locks of stopped jobs when Redis has a key prefix', function (array $options, array $left) {
    config(['database.redis.options.prefix' => 'coolify_database_']);
    // phpredis returns the full names from KEYS, and adds the prefix to the key of each other command.
    $expiries = [
        'coolify_database_coolify_cache_laravel-queue-overlap:stale' => -1,
        'coolify_database_coolify_cache_laravel-queue-overlap:running' => 600,
        'coolify_database_other' => -1,
    ];
    $default = Mockery::mock();
    $default->shouldReceive('keys')->andReturnUsing(fn () => array_keys($expiries));
    $default->shouldReceive('ttl')->andReturnUsing(fn (string $key) => $expiries["coolify_database_$key"] ?? -2);
    $default->shouldReceive('del')->andReturnUsing(function (string $key) use (&$expiries) {
        unset($expiries["coolify_database_$key"]);
    });
    $horizon = Mockery::mock();
    $horizon->shouldReceive('keys')->andReturn([]);
    $horizon->shouldReceive('scan')->andReturn([0, []]);
    Redis::shouldReceive('connection')->with('horizon')->andReturn($horizon);
    Redis::shouldReceive('connection')->with('default')->andReturn($default);

    $default->shouldReceive('zrange')->andReturn([]);

    $this->artisan(CleanupRedis::class, ['--clear-locks' => true, ...$options])->assertSuccessful();

    expect(array_keys($expiries))->toBe($left);
})->with([
    'while workers run, only locks without an expiry' => [[], ['coolify_database_coolify_cache_laravel-queue-overlap:running', 'coolify_database_other']],
    'at a restart, when no worker runs, all of them' => [['--restart' => true], ['coolify_database_other']],
]);

it('gives a server transfer and a database backup that a restart stopped back to the queue', function () {
    $this->freezeSecond();
    $transfer = json_encode(['displayName' => 'App\\Jobs\\MigrateServerToInstanceJob']);
    $deployment = json_encode(['displayName' => 'App\\Jobs\\ApplicationDeploymentJob']);
    $backup = json_encode(['displayName' => 'App\\Jobs\\DatabaseBackupJob']);
    $tomorrow = now()->addDay()->getTimestamp();
    $reserved = [$transfer => $tomorrow, $backup => $tomorrow, $deployment => $tomorrow];
    $queue = Mockery::mock();
    $queue->shouldReceive('zrange')->with('queues:high:reserved', 0, -1)->andReturn([$transfer, $backup, $deployment]);
    $queue->shouldReceive('zadd')->andReturnUsing(function (string $key, int $score, string $member) use (&$reserved) {
        $reserved[$member] = $score;
    });
    $horizon = Mockery::mock();
    $horizon->shouldReceive('keys')->andReturn([]);
    $horizon->shouldReceive('scan')->andReturn([0, []]);
    Redis::shouldReceive('connection')->with('horizon')->andReturn($horizon);
    Redis::shouldReceive('connection')->with('default')->andReturn($queue);

    $this->artisan(CleanupRedis::class, ['--dry-run' => true, '--restart' => true])->assertSuccessful();
    expect($reserved)->toBe([$transfer => $tomorrow, $backup => $tomorrow, $deployment => $tomorrow]);

    $this->artisan(CleanupRedis::class, ['--restart' => true])->assertSuccessful();
    expect($reserved)->toBe([$transfer => now()->addSeconds(300)->getTimestamp(), $backup => now()->getTimestamp(), $deployment => $tomorrow]);
});
