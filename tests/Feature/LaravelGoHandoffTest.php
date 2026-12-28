<?php

use App\Actions\Database\StartDatabaseProxy;
use App\Jobs\ApplicationDeploymentJob;
use App\Jobs\CheckTransferFinishStepsJob;
use App\Jobs\CloseServerDataDirectoryJob;
use App\Jobs\DockerCleanupJob;
use App\Jobs\RemoveContainerJob;
use App\Jobs\RestartProxyJob;
use App\Jobs\ServerConnectionCheckJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Notifications\Server\ForceDisabled;
use Illuminate\Bus\UniqueLock;
use Illuminate\Contracts\Cache\Repository as Cache;
use Illuminate\Queue\Middleware\WithoutOverlapping;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Redis;
use Laravel\Horizon\Contracts\JobRepository;
use Tests\Support\LaravelGoDatabases;
use Tests\Support\LaravelGoQueue;
use Tests\Support\LaravelGoWorker;

beforeEach(function () {
    if (! getenv('LARAVEL_GO_COOLIFY')) {
        $this->markTestSkipped('Run scripts/test-laravel-go-live-jobs.');
    }
    LaravelGoWorker::connect();
    $database = LaravelGoDatabases::clone(LaravelGoDatabases::template());
    LaravelGoDatabases::use($database);
    $this->beforeApplicationDestroyed(function () use ($database) {
        DB::purge('pgsql');
        LaravelGoDatabases::drop($database);
    });
    InstanceSettings::forceCreate(['id' => 0]);
    $team = Team::factory()->create(['id' => 0]);
    $this->server = Server::factory()->create(['id' => 0, 'team_id' => $team->id]);
    $project = Project::factory()->create(['team_id' => $team->id]);
    $this->database = StandalonePostgresql::create([
        'name' => 'shop', 'postgres_password' => 'secret',
        'environment_id' => $project->environments()->first()->id,
        'destination_id' => StandaloneDocker::query()->where('server_id', 0)->first()->id,
        'destination_type' => StandaloneDocker::class,
    ]);
    LaravelGoQueue::clear();
    $this->handOver = function (array $job, int $jobs = 1): void {
        for ($i = 0; $i < $jobs; $i++) {
            LaravelGoWorker::push($job);
        }
        for ($i = 0; $i < $jobs; $i++) {
            // The real worker of the queue. The dispatched jobs wait behind the handoffs.
            expect(Artisan::call('queue:work', ['--once' => true, '--queue' => 'high', '--tries' => 1]))->toBe(0);
        }
    };
});

it('queues the same job from Go as PHP does', function (string $class, Closure $php, array $args, array $options = []) {
    $php->call($this);
    $expected = LaravelGoQueue::jobs();
    expect($expected)->toHaveCount(1)->and($expected[0]['class'])->toBe($class);
    LaravelGoQueue::clear();
    // The unique lock of the PHP dispatch.
    Redis::connection()->del(...array_map(fn (string $key) => substr($key, strlen(config('database.redis.options.prefix'))), Redis::connection()->keys('*laravel_unique_job*')) ?: ['none']);

    ($this->handOver)(['class' => $class, 'args' => $args] + $options);

    expect(LaravelGoQueue::jobs())->toBe($expected)
        ->and(DB::table('failed_jobs')->count())->toBe(0);
})->with([
    'model with id 0' => [ServerConnectionCheckJob::class, fn () => ServerConnectionCheckJob::dispatch($this->server), ['server' => ['model' => 'Server', 'id' => 0]]],
    'queue chosen by the constructor' => [RestartProxyJob::class, fn () => RestartProxyJob::dispatch($this->server), ['server' => ['model' => 'Server', 'id' => 0]]],
    'scalars and defaults' => [DockerCleanupJob::class, fn () => DockerCleanupJob::dispatch($this->server, true, false, true), ['server' => ['model' => 'Server', 'id' => 0], 'manualCleanup' => true, 'deleteUnusedVolumes' => false, 'deleteUnusedNetworks' => true]],
    'action' => [StartDatabaseProxy::class, fn () => StartDatabaseProxy::dispatch($this->database), ['database' => ['model' => 'StandalonePostgresql', 'id' => 1]]],
    'queue and delay of the caller' => [ServerConnectionCheckJob::class, fn () => ServerConnectionCheckJob::dispatch($this->server)->onQueue('crons')->delay(90), ['server' => ['model' => 'Server', 'id' => 0]], ['queue' => 'crons', 'delay' => 90]],
    'unique job' => [CheckTransferFinishStepsJob::class, fn () => CheckTransferFinishStepsJob::dispatch($this->server), ['server' => ['model' => 'Server', 'id' => 0]]],
]);

it('sends the same notification from Go as PHP does', function () {
    $this->server->team->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/a']);
    // Notifications are queued with a random id.
    $jobs = fn () => preg_replace('/[0-9a-f]{8}-[0-9a-f-]{27}/', '<id>', json_encode(LaravelGoQueue::jobs()));
    $this->server->team->notify(new ForceDisabled($this->server));
    $expected = $jobs();
    expect($expected)->toContain('ForceDisabled', 'Team:0', 'Server:0');
    LaravelGoQueue::clear();

    ($this->handOver)(['class' => ForceDisabled::class, 'args' => ['notifiable' => ['model' => 'Team', 'id' => 0], 'server' => ['model' => 'Server', 'id' => 0]]]);

    expect($jobs())->toBe($expected);
});

it('keeps one unique job when Go and PHP dispatch it', function () {
    CheckTransferFinishStepsJob::dispatch($this->server);
    $first = LaravelGoQueue::jobs();

    LaravelGoWorker::push(['class' => CheckTransferFinishStepsJob::class, 'args' => ['server' => ['model' => 'Server', 'id' => 0]]]);
    LaravelGoQueue::settle();

    expect(LaravelGoQueue::jobs())->toBe($first);
});

it('treats a missing model like a queued PHP job', function (string $class, int $failures) {
    $server = Server::factory()->create(['team_id' => 0]);
    $class::dispatch($server);
    $id = $server->id;
    DB::table('servers')->where('id', $id)->delete();
    $queue = LaravelGoQueue::queueNames()[0];
    Artisan::call('queue:work', ['--once' => true, '--queue' => $queue, '--tries' => 1]);
    expect(DB::table('failed_jobs')->count())->toBe($failures);
    DB::table('failed_jobs')->delete();
    LaravelGoQueue::clear();

    ($this->handOver)(['class' => $class, 'args' => ['server' => ['model' => 'Server', 'id' => $id]]]);

    expect(DB::table('failed_jobs')->count())->toBe($failures)
        ->and(LaravelGoQueue::jobs())->toBe([]);
})->with([
    'the job fails' => [ServerConnectionCheckJob::class, 1],
    'the job is deleted' => [CloseServerDataDirectoryJob::class, 0],
]);

it('refuses a handoff that Go must not send', function (array $job) {
    ($this->handOver)($job);

    expect(LaravelGoQueue::jobs())->toBe([])
        ->and(DB::table('failed_jobs')->count())->toBe(1);
})->with([
    'class outside the list' => [['class' => 'App\Actions\Fortify\ResetUserPassword']],
    'unknown argument' => [['class' => RestartProxyJob::class, 'args' => ['server' => ['model' => 'Server', 'id' => 0], 'force' => true]]],
    'missing argument' => [['class' => RestartProxyJob::class]],
]);

it('fails a deployment that PHP cannot start', function () {
    $application = Application::factory()->create([
        'environment_id' => $this->database->environment_id, 'destination_id' => $this->database->destination_id, 'destination_type' => StandaloneDocker::class,
    ]);
    $deployment = ApplicationDeploymentQueue::create([
        'application_id' => $application->id, 'server_id' => 0, 'destination_id' => $this->database->destination_id,
        'deployment_uuid' => 'broken', 'commit' => 'main;id', 'status' => 'in_progress',
    ]);

    ($this->handOver)(['class' => ApplicationDeploymentJob::class, 'args' => ['application_deployment_queue_id' => $deployment->id]]);

    // A deployment that stays in progress without a job blocks the later ones.
    expect($deployment->refresh()->status)->toBe('failed')
        ->and($deployment->logs)->toContain('Deployment could not be started')
        ->and(DB::table('failed_jobs')->count())->toBe(0);
});

it('shows a handoff in Horizon without its arguments', function () {
    LaravelGoWorker::push(['class' => ServerConnectionCheckJob::class, 'args' => ['server' => ['model' => 'Server', 'id' => 0]]]);
    $jobs = app(JobRepository::class);
    $pending = $jobs->getPending();

    expect($pending)->toHaveCount(1)
        ->and($pending[0]->status)->toBe('pending')
        ->and($pending[0]->queue)->toBe('high')
        ->and($pending[0]->payload)->not->toContain('"model"')
        ->and(json_decode($pending[0]->payload, true))->toHaveKeys(['id', 'uuid', 'attempts', 'maxTries', 'timeout', 'backoff', 'delay', 'tags', 'type', 'silenced', 'pushedAt']);

    Artisan::call('queue:work', ['--once' => true, '--queue' => 'high', '--tries' => 1]);
    expect($jobs->getCompleted())->toHaveCount(1);
});

it('uses the lock keys and the lock connection of Laravel in Go', function () {
    // The formats in backend/internal/live/worker.go. Its tests prove that Go uses them.
    expect((new UniqueLock(app(Cache::class)))->acquire(new CheckTransferFinishStepsJob($this->server)))->toBeTrue()
        ->and((new WithoutOverlapping('restart-proxy-1'))->getLockKey(new RestartProxyJob($this->server)))->toBe('laravel-queue-overlap:App\Jobs\RestartProxyJob:restart-proxy-1')
        ->and(Redis::connection('default')->exists(config('cache.prefix').'laravel_unique_job:App\Jobs\CheckTransferFinishStepsJob:0'))->toBe(1);
});

it('retries a job in PHP that failed in the Go worker', function () {
    // The container name has the wrong type, so the Go handler fails before it connects.
    LaravelGoWorker::push(['class' => RemoveContainerJob::class, 'args' => ['serverId' => 'none', 'containerName' => 'web']], ['COOLIFY_GO_JOBS' => 'RemoveContainerJob']);
    expect(LaravelGoQueue::payloads())->toBe([]);
    for ($attempt = 1; $attempt <= 3; $attempt++) {
        LaravelGoWorker::once();
        // Skip the backoff.
        $delayed = 'queues:{go-queues:'.config('database.redis.options.prefix').'ready:default}:delayed';
        $redis = new \Redis;
        $redis->connect(config('database.redis.default.host'), (int) config('database.redis.default.port'));
        foreach ($redis->zRange($delayed, 0, -1) as $id) {
            $redis->zAdd($delayed, 1, $id);
        }
    }
    $failed = DB::table('failed_jobs')->sole();
    expect($failed->payload)->toContain('RemoveContainerJob')->not->toContain('containerName')
        ->and(json_decode($failed->payload, true)['data']['queue'])->toBe('default');

    DB::table('failed_jobs')->update(['payload' => json_encode(['data' => [
        'class' => RemoveContainerJob::class, 'args' => Crypt::encryptString(json_encode(['serverId' => 0, 'containerName' => 'web'])), 'queue' => 'default',
    ]] + json_decode($failed->payload, true))]);
    Artisan::call('queue:retry', ['id' => [$failed->uuid]]);
    Artisan::call('queue:work', ['--once' => true, '--queue' => 'high', '--tries' => 1]);

    expect(LaravelGoQueue::jobs())->toBe([['class' => RemoveContainerJob::class, 'args' => ['serverId' => 0, 'containerName' => 'web'], 'queue' => 'default', 'delay' => null]]);
});
