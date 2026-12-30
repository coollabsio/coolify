<?php

use Illuminate\Support\Facades\Redis;

/**
 * In-memory Horizon connection. scan() answers like Laravel with PhpRedis 6.1 and later:
 * null starts a scan, 0 is a finished scan and returns false.
 */
function fakeHorizonRedis(array $scanPages, array $jobs): object
{
    config(['horizon.prefix' => 'horizon:']);

    $redis = new class($scanPages, $jobs)
    {
        public function __construct(private array $scanPages, public array $jobs) {}

        public function keys(string $pattern): array
        {
            return array_map(fn (string $id): string => "horizon:{$id}", array_keys($this->jobs));
        }

        public function scan(mixed $cursor, array $options = []): array|false
        {
            if ($cursor === 0) {
                return false;
            }

            $page = (int) $cursor;
            $next = $page + 1 < count($this->scanPages) ? $page + 1 : 0;
            $keys = array_map(fn (string $id): string => "horizon:{$id}", $this->scanPages[$page]);

            return $next === 0 && $keys === [] ? false : [$next, $keys];
        }

        public function command(string $method, array $parameters): mixed
        {
            $id = $parameters[0];

            switch ($method) {
                case 'type':
                    return isset($this->jobs[$id]) ? 5 : 0;
                case 'hgetall':
                    return $this->jobs[$id] ?? [];
                case 'hset':
                    $this->jobs[$id][$parameters[1]] = $parameters[2];

                    return 0;
                case 'del':
                    unset($this->jobs[$id]);

                    return 1;
            }

            throw new BadMethodCallException($method);
        }
    };

    Redis::shouldReceive('connection')->with('horizon')->andReturn($redis);
    Redis::shouldReceive('connection')->with('default')->andReturn(new class
    {
        public function keys(string $pattern): array
        {
            return [];
        }
    });

    return $redis;
}

function horizonJob(string $status, int $hoursAgo = 0, string $class = 'App\Jobs\ExampleJob'): array
{
    return [
        'status' => $status,
        'reserved_at' => (string) (time() - $hoursAgo * 3600),
        'payload' => json_encode(['displayName' => $class]),
    ];
}

it('marks the interrupted jobs of every scan page as failed on a restart', function (array $scanPages) {
    $redis = fakeHorizonRedis($scanPages, [
        'job-a' => horizonJob('reserved'),
        'job-b' => horizonJob('processing'),
        'job-c' => horizonJob('pending'),
    ]);

    $this->artisan('cleanup:redis', ['--restart' => true])
        ->expectsOutputToContain('Redis cleanup: deleted 2 items')
        ->assertSuccessful();

    expect(array_map(fn (array $job): string => $job['status'], $redis->jobs))
        ->toBe(['job-a' => 'failed', 'job-b' => 'failed', 'job-c' => 'pending']);
})->with([
    'one page' => [[['job-a', 'job-b', 'job-c']]],
    'several pages' => [[['job-a'], ['job-b', 'job-c']]],
    'empty page in the middle' => [[['job-a'], [], ['job-b', 'job-c']]],
    'empty last page' => [[['job-a', 'job-b', 'job-c'], []]],
]);

it('marks only the jobs that run for more than 12 hours as failed in the daily cleanup', function () {
    $redis = fakeHorizonRedis([['stuck', 'recent', 'deployment', 'backup']], [
        'stuck' => horizonJob('reserved', 13),
        'recent' => horizonJob('reserved', 11),
        'deployment' => horizonJob('reserved', 13, 'App\Jobs\ApplicationDeploymentJob'),
        'backup' => horizonJob('reserved', 13, 'App\Jobs\DatabaseBackupJob'),
    ]);

    $this->artisan('cleanup:redis', ['--clear-locks' => true])->assertSuccessful();

    expect(array_map(fn (array $job): string => $job['status'], $redis->jobs))
        ->toBe(['stuck' => 'failed', 'recent' => 'reserved', 'deployment' => 'reserved', 'backup' => 'reserved']);
});

it('changes no job in a dry run', function () {
    $redis = fakeHorizonRedis([['job-a']], ['job-a' => horizonJob('reserved')]);

    $this->artisan('cleanup:redis', ['--restart' => true, '--dry-run' => true])
        ->expectsOutputToContain('Redis cleanup: would delete 1 items')
        ->assertSuccessful();

    expect($redis->jobs['job-a']['status'])->toBe('reserved');
});

it('succeeds when Redis has no keys', function () {
    fakeHorizonRedis([[]], []);

    $this->artisan('cleanup:redis', ['--restart' => true])
        ->expectsOutputToContain('Redis cleanup: deleted 0 items')
        ->assertSuccessful();
});
