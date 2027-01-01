<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use Illuminate\Support\Facades\DB;
use Symfony\Component\Process\Process;
use Tests\Support\LaravelGoDatabases;
use Tests\Support\LaravelGoQueue;
use Tests\Support\LaravelGoWorker;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

/*
 * Deploy requests that reach the Go API at the same moment. scripts/test-laravel-go-writes runs this file.
 */
beforeEach(function () {
    if (! getenv('LARAVEL_GO_COOLIFY')) {
        $this->markTestSkipped('Run scripts/test-laravel-go-writes.');
    }
    config(['app.debug' => false, 'constants.coolify.self_hosted' => true]);
    LaravelGoWorker::connect();
    $database = LaravelGoDatabases::clone(LaravelGoDatabases::template());
    LaravelGoDatabases::use($database);
    $this->beforeApplicationDestroyed(function () use ($database) {
        DB::purge('pgsql');
        LaravelGoDatabases::drop($database);
    });
    $this->store = Fixtures::seed();
    LaravelGoQueue::clear();

    /**
     * Send the requests together: a lock on their server holds them until each one waits in its transaction.
     *
     * @param  list<array<string, mixed>>  $bodies
     * @return list<array<string, mixed>>
     */
    $this->deployTogether = function (array $bodies) use ($database): array {
        $environment = [
            'APP_KEY' => config('app.key'),
            'DATABASE_URL' => LaravelGoDatabases::url($database),
            'COOLIFY_ROOT' => base_path(),
            'COOLIFY_VERSION' => config('constants.coolify.version'),
            'COOLIFY_CLOUD' => 'false',
            'COOLIFY_EXTENDED_API' => 'true',
            'COOLIFY_API_EFFECTS' => 'true',
            'COOLIFY_API_WRITES' => 'true',
            'REDIS_PREFIX' => config('database.redis.options.prefix'),
            'CACHE_PREFIX' => config('cache.prefix'),
            'HORIZON_PREFIX' => config('horizon.prefix'),
        ];
        DB::beginTransaction();
        DB::select('SELECT id FROM servers WHERE id = ? FOR UPDATE', [$this->store->server->id]);
        $processes = array_map(function (array $body) use ($environment): Process {
            $process = new Process([getenv('LARAVEL_GO_COOLIFY'), 'api', '--request'], base_path(), $environment, json_encode([
                'method' => 'POST', 'path' => '/api/v1/deploy', 'raw' => json_encode($body), 'now' => now()->toRfc3339String(true),
                'headers' => ['Accept' => 'application/json', 'Content-Type' => 'application/json', 'Authorization' => 'Bearer '.$this->store->tokens['root']],
            ], JSON_THROW_ON_ERROR), 60);
            $process->start();

            return $process;
        }, $bodies);
        $waiting = fn (): int => DB::selectOne('SELECT count(DISTINCT pid) AS total FROM pg_locks WHERE NOT granted')->total;
        $deadline = microtime(true) + 30;
        while ($waiting() < count($bodies) && microtime(true) < $deadline) {
            usleep(20_000);
        }
        expect($waiting())->toBe(count($bodies));
        DB::commit();

        return array_map(function (Process $process): array {
            $process->wait();
            expect($process->getErrorOutput())->toBe('');
            $response = json_decode($process->getOutput(), true, flags: JSON_THROW_ON_ERROR);
            expect($response['status'])->toBe(200);

            return json_decode($response['body'], true)['deployments'][0];
        }, $processes);
    };
    $this->startedJobs = fn (): int => count(array_filter(LaravelGoQueue::jobs(), fn (array $job): bool => str_ends_with($job['class'], 'ApplicationDeploymentJob')));
});

it('queues one deployment when the same commit is deployed by many requests at once', function () {
    $answers = ($this->deployTogether)(array_fill(0, 6, ['uuid' => $this->store->application->uuid]));

    $deployment = ApplicationDeploymentQueue::query()->sole();
    expect(array_unique(array_column($answers, 'deployment_uuid')))->toBe([$deployment->deployment_uuid])
        ->and(array_count_values(array_column($answers, 'message')))->toEqual([
            'Application store application deployment queued.' => 1,
            'Deployment already queued for this commit.' => 5,
        ])
        ->and($deployment->status)->toBe('in_progress');
    LaravelGoQueue::settle();
    expect(($this->startedJobs)())->toBe(1);
});

it('starts no more deployments than the server allows when many applications are deployed at once', function () {
    $this->store->server->settings->update(['concurrent_builds' => 2]);
    $applications = Application::factory()->count(6)->create($this->store->location);

    ($this->deployTogether)($applications->map(fn (Application $application): array => ['uuid' => $application->uuid, 'force' => true])->all());

    expect(ApplicationDeploymentQueue::query()->pluck('status')->countBy()->sortKeys()->all())->toBe(['in_progress' => 2, 'queued' => 4]);
    LaravelGoQueue::settle();
    expect(($this->startedJobs)())->toBe(2);
});

it('runs one deployment of an application at a time when forced deployments arrive at once', function () {
    $this->store->server->settings->update(['concurrent_builds' => 10]);

    ($this->deployTogether)(array_fill(0, 6, ['uuid' => $this->store->application->uuid, 'force' => true]));

    expect(ApplicationDeploymentQueue::query()->pluck('status')->countBy()->sortKeys()->all())->toBe(['in_progress' => 1, 'queued' => 5]);
});
