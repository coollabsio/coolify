<?php

namespace Tests\Support;

use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Redis;
use RuntimeException;
use Symfony\Component\Process\Process;

/**
 * Runs the Go worker binary with the settings of this PHP process.
 */
final class LaravelGoWorker
{
    /**
     * Use the disposable Redis for the PHP queue and cache, as in production. The test configuration has fakes.
     */
    public static function connect(): void
    {
        if (! getenv('LARAVEL_GO_PG_CONTAINER') || config('database.redis.default.port') !== getenv('REDIS_PORT')) {
            throw new RuntimeException('Run this through scripts/test-laravel-go-live-jobs.');
        }
        config(['queue.default' => 'redis', 'cache.default' => 'redis', 'app.maintenance.store' => 'array']);
        Cache::forgetDriver('redis');
        Redis::connection()->flushall();
    }

    /**
     * @param  array<string, mixed>  $job
     * @param  array<string, string>  $env
     */
    public static function push(array $job, array $env = []): void
    {
        self::run(['--push'], $env, json_encode(['args' => (object) ($job['args'] ?? [])] + $job, JSON_THROW_ON_ERROR));
    }

    /**
     * Run one attempt of the next job. Returns the log of the worker.
     *
     * @param  array<string, string>  $env
     */
    public static function once(array $env = []): string
    {
        return self::run(['--once'], $env + ['COOLIFY_GO_WORKER' => 'true']);
    }

    /**
     * Run all jobs that are ready, also the ones that a job queues. Returns the log of the worker.
     *
     * @param  array<string, string>  $env
     */
    public static function drain(array $env = []): string
    {
        return self::run(['--drain'], $env + ['COOLIFY_GO_WORKER' => 'true']);
    }

    /**
     * Start the events of the Go scheduler that are due now. Returns the log.
     *
     * @param  array<string, string>  $env
     */
    public static function tick(array $env = []): string
    {
        return self::run(['--tick'], $env + ['COOLIFY_GO_WORKER' => 'true']);
    }

    /**
     * Start the worker of a node, which runs until the test stops it.
     *
     * @param  array<string, string>  $env
     */
    public static function start(string $binary, array $env = []): Process
    {
        $process = self::process($binary, [], $env + ['COOLIFY_GO_WORKER' => 'true'], null, null);
        $process->start();

        return $process;
    }

    /**
     * Symfony's process, because TestCase refuses unfaked SSH commands of Laravel's process.
     *
     * @param  list<string>  $arguments
     * @param  array<string, string>  $env
     */
    private static function process(string $binary, array $arguments, array $env, ?string $input, ?float $timeout): Process
    {
        return new Process([$binary, ...$arguments], base_path(), $env + [
            'APP_ENV' => 'testing',
            'APP_KEY' => config('app.key'),
            'COOLIFY_TEST_NOW' => now()->toRfc3339String(true),
            'DATABASE_URL' => LaravelGoDatabases::url(config('database.connections.pgsql.database')),
            'COOLIFY_ROOT' => base_path(),
            'COOLIFY_VERSION' => config('constants.coolify.version'),
            'COOLIFY_CLOUD' => isCloud() ? 'true' : 'false',
            'REDIS_PREFIX' => config('database.redis.options.prefix'),
            'CACHE_PREFIX' => config('cache.prefix'),
            'HORIZON_PREFIX' => config('horizon.prefix'),
        ], $input, $timeout);
    }

    /**
     * @param  list<string>  $arguments
     * @param  array<string, string>  $env
     */
    private static function run(array $arguments, array $env, ?string $input = null): string
    {
        $process = self::process(getenv('LARAVEL_GO_WORKER'), $arguments, $env, $input, 60);
        $process->mustRun();

        return $process->getErrorOutput();
    }
}
