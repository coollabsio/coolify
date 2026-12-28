<?php

use App\Jobs\CheckTransferFinishStepsJob;
use App\Jobs\RemoveContainerJob;
use App\Jobs\ServerConnectionCheckJob;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Redis;
use Tests\Support\LaravelGoDatabases;
use Tests\Support\LaravelGoQueue;
use Tests\Support\LaravelGoStubs\OutsideWorld;
use Tests\Support\LaravelGoWorker;

/*
 * An upgrade from PHP to Go loses no job: the Go worker takes over what waits in the queues of Horizon. LaravelGoLiveJobsTest
 * and LaravelGoLiveNotificationsTest do it for every class with LARAVEL_GO_FROM_HORIZON=1.
 */

beforeEach(function () {
    if (! getenv('LARAVEL_GO_COOLIFY')) {
        $this->markTestSkipped('Run scripts/test-laravel-go-live-jobs.');
    }
    LaravelGoWorker::connect();
    $database = LaravelGoDatabases::clone(LaravelGoDatabases::template());
    LaravelGoDatabases::use($database);
    $this->world = OutsideWorld::start();
    $this->world->usePhp();
    $this->beforeApplicationDestroyed(function () use ($database) {
        $this->world->stop();
        DB::purge('pgsql');
        LaravelGoDatabases::drop($database);
    });
    InstanceSettings::forceCreate(['id' => 0]);
    Team::factory()->create(['id' => 0]);
    $this->server = Server::factory()->create(['id' => 0, 'team_id' => 0, 'private_key_id' => PrivateKey::factory()->create(['team_id' => 0])->id]);
    LaravelGoQueue::clear();
    $this->env = $this->world->goEnvironment();
    $this->commands = fn (): array => array_column($this->world->transcript()['ssh'], 'stdin');
    $this->remove = fn (string $container) => RemoveContainerJob::dispatch(0, $container);
});

it('takes over the waiting jobs in their order and leaves nothing in Horizon', function () {
    ($this->remove)('first');
    ($this->remove)('second');

    LaravelGoWorker::import();

    expect(LaravelGoQueue::payloads())->toBe([]);
    LaravelGoWorker::drain($this->env);
    expect(implode("\n", ($this->commands)()))->toMatch('/first.*second/s')
        ->and(DB::table('failed_jobs')->count())->toBe(0);
});

it('keeps the time of a delayed job', function () {
    RemoveContainerJob::dispatch(0, 'later')->delay(now()->addSeconds(90));

    LaravelGoWorker::import();
    LaravelGoWorker::drain($this->env);

    expect(($this->commands)())->toBe([])
        ->and(LaravelGoQueue::skipDelays())->toHaveCount(1)->each->toBeBetween(80, 90);
    LaravelGoWorker::drain($this->env);
    expect(implode("\n", ($this->commands)()))->toContain('later');
});

it('runs a job again that a stopped PHP worker had started', function () {
    ($this->remove)('interrupted');
    app('queue')->connection('redis')->pop('default');
    expect(LaravelGoQueue::payloads())->toBe([]);

    LaravelGoWorker::import();
    LaravelGoWorker::drain($this->env);

    expect(implode("\n", ($this->commands)()))->toContain('interrupted')
        ->and(Redis::connection()->zcard('queues:default:reserved'))->toBe(0);
});

it('does not repeat a job without tries that a stopped PHP worker had started', function () {
    ServerConnectionCheckJob::dispatch($this->server);
    $queue = LaravelGoQueue::queueNames()[0];
    app('queue')->connection('redis')->pop($queue);

    LaravelGoWorker::import();
    LaravelGoWorker::drain($this->env);

    expect(($this->commands)())->toBe([])
        ->and(DB::table('failed_jobs')->value('exception'))->toContain('has been attempted too many times');
});

it('leaves the jobs to a Horizon that still runs', function () {
    ($this->remove)('web');
    Redis::connection()->rawCommand('zadd', config('horizon.prefix').'masters', time(), 'another-node');

    LaravelGoWorker::import();

    expect(LaravelGoQueue::payloads())->toHaveCount(1);
});

it('runs a job once when an import stopped halfway', function () {
    ($this->remove)('once');
    [[$queue, $payload]] = LaravelGoQueue::payloads();
    LaravelGoWorker::import();
    // The import stopped after it stored the job, and before it removed it.
    Redis::connection()->rpush("queues:$queue", $payload);

    LaravelGoWorker::import();
    LaravelGoWorker::drain($this->env);

    expect(count(preg_grep('/once/', ($this->commands)())))->toBe(1);
});

it('takes over the unique lock and releases it after the run', function () {
    CheckTransferFinishStepsJob::dispatch($this->server);
    LaravelGoWorker::import();
    CheckTransferFinishStepsJob::dispatch($this->server);
    expect(LaravelGoQueue::payloads())->toBe([], 'The job in Go must block the same job in PHP.');

    $log = LaravelGoWorker::drain($this->env);

    expect($log)->not->toContain('holds the unique lock')
        ->and(Redis::connection()->exists(config('cache.prefix').'laravel_unique_job:'.CheckTransferFinishStepsJob::class.':0'))->toBe(0);
});

it('keeps a job that it cannot read as a failed job', function (Closure $change) {
    ($this->remove)('web');
    [[$queue, $payload]] = LaravelGoQueue::payloads();
    $broken = $change($payload);
    Redis::connection()->del("queues:$queue");
    Redis::connection()->rpush("queues:$queue", $broken);
    ($this->remove)('next');

    LaravelGoWorker::import();
    LaravelGoWorker::drain($this->env);

    $failed = DB::table('failed_jobs')->sole();
    expect($failed->payload)->toBe($broken)
        ->and($failed->exception)->toContain('Go cannot run this job of PHP')
        ->and(implode("\n", ($this->commands)()))->toContain('next');
})->with([
    'no JSON' => [fn (string $payload): string => 'broken'],
    'no command' => [fn (string $payload): string => json_encode(['data' => []] + json_decode($payload, true))],
    'unknown class' => [fn (string $payload): string => json_encode(['data' => ['command' => 'O:15:"App\Jobs\Unknown":0:{}'] + json_decode($payload, true)['data']] + json_decode($payload, true))],
    'broken object' => [fn (string $payload): string => json_encode(['data' => ['command' => 'O:27:"App\Jobs\Remove'] + json_decode($payload, true)['data']] + json_decode($payload, true))],
]);

it('retries a failed job of PHP in Go', function () {
    ($this->remove)('retried');
    [[$queue, $payload]] = LaravelGoQueue::payloads();
    LaravelGoQueue::clear();
    $uuid = json_decode($payload, true)['uuid'];
    DB::table('failed_jobs')->insert(['uuid' => $uuid, 'connection' => 'redis', 'queue' => $queue, 'payload' => $payload, 'exception' => 'It failed.', 'failed_at' => now()]);

    LaravelGoWorker::operator(['queue:retry', $uuid], ['COOLIFY_GO_ONLY' => 'true']);
    LaravelGoWorker::drain($this->env);

    expect(DB::table('failed_jobs')->count())->toBe(0)
        ->and(implode("\n", ($this->commands)()))->toContain('retried');
});
