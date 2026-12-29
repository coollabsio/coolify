<?php

use App\Jobs\ApplicationDeploymentJob;
use App\Jobs\DatabaseBackupJob;
use App\Jobs\RemoveContainerJob;
use App\Jobs\ScheduledTaskJob;
use App\Jobs\VolumeBackupJob;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ScheduledTask;
use App\Models\ScheduledTaskExecution;
use App\Models\ScheduledVolumeBackup;
use App\Models\ScheduledVolumeBackupExecution;
use App\Services\HorizonNodeDrainer;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Redis;
use Laravel\Horizon\Contracts\MasterSupervisorRepository;
use Laravel\Horizon\MasterSupervisor;
use Symfony\Component\Process\Process;
use Tests\Support\LaravelGoDatabases;
use Tests\Support\LaravelGoQueue;
use Tests\Support\LaravelGoStubs\OutsideWorld;
use Tests\Support\LaravelGoWorker;

/*
 * `horizon:drain` in PHP moves the work of Horizon, whose masters are fakes without a process. The same command of the
 * coolify program moves the work of the Go worker. That worker is the real one where it has work, and the other nodes
 * are reports in Redis.
 */

beforeEach(function () {
    if (! getenv('LARAVEL_GO_COOLIFY')) {
        $this->markTestSkipped('Run scripts/test-laravel-go-live-jobs drain.');
    }
    $this->travelTo('2026-03-04 05:06:07');
    LaravelGoWorker::connect();
    $this->pauseKey = 'go-workers:paused:'.gethostname();
    $this->masters = function (?string $here, ?string $other): void {
        $masters = collect([MasterSupervisor::basename() => $here, 'other-node' => $other])->filter()
            ->map(fn (string $status, string $name) => (object) ['name' => "$name-abcd", 'pid' => 0, 'status' => $status])->values()->all();
        $this->mock(MasterSupervisorRepository::class)->shouldReceive('all')->andReturn($masters);
    };
    $this->goNode = function (string $host, string $state): void {
        $node = ['id' => "node-$host", 'host' => $host, 'version' => '4', 'state' => $state, 'scheduler' => false, 'started_at' => time(), 'seen_at' => time(), 'pools' => [], 'jobs' => []];
        Redis::connection()->zadd('go-workers:nodes', time() + 600, $node['id']);
        Redis::connection()->set("go-workers:node:{$node['id']}", json_encode($node));
    };
    $this->useDatabase = function (string $name, Closure $seed): void {
        $seeded = LaravelGoDatabases::seeded($name, fn () => $this->travelTo('2026-03-01 00:00:00', $seed));
        $this->travelTo('2026-03-04 05:06:07');
        $database = LaravelGoDatabases::clone($seeded);
        LaravelGoDatabases::use($database);
        $this->beforeApplicationDestroyed(function () use ($database) {
            DB::purge('pgsql');
            LaravelGoDatabases::drop($database);
        });
        config(['constants.coolify.self_hosted' => false]);
    };
});

/**
 * @return array{Closure, array<string, mixed>} The seed and a case of tests/Support/LaravelGoLiveJobs.
 */
function drainCase(string $file, string $case): array
{
    ['seed' => $seed, 'cases' => $cases] = require dirname(__DIR__)."/Support/LaravelGoLiveJobs/$file.php";

    return [$cases[$case]['seed'] ?? $seed, $cases[$case]];
}

function waitFor(string $what, Closure $ready): void
{
    for ($deadline = microtime(true) + 20; ! $ready(); usleep(100_000)) {
        if (microtime(true) > $deadline) {
            throw new RuntimeException("Timeout: $what");
        }
    }
}

/** The report of the Go worker of this host. */
function thisNode(): array
{
    return collect(Redis::connection()->zrange('go-workers:nodes', 0, -1))
        ->map(fn (string $id): ?array => json_decode((string) Redis::connection()->get("go-workers:node:$id"), true))
        ->firstWhere('host', gethostname());
}

/**
 * @return array{int, string}
 */
function drainNode(array $env, string $command): array
{
    $process = Process::fromShellCommandline('exec '.escapeshellarg(getenv('LARAVEL_GO_COOLIFY'))." $command", base_path(), $env + [
        'APP_KEY' => config('app.key'),
        'SELF_HOSTED' => 'false',
        'COOLIFY_ROOT' => base_path(),
        'COOLIFY_TEST_NOW' => now()->toRfc3339String(true),
        'COOLIFY_VERSION' => config('constants.coolify.version'),
        'DATABASE_URL' => LaravelGoDatabases::url(config('database.connections.pgsql.database')),
        'DB_DATABASE' => config('database.connections.pgsql.database'),
    ], timeout: 120);
    $process->run();

    return [$process->getExitCode(), $process->getOutput().$process->getErrorOutput()];
}

it('moves the work of the Go worker of this node to the other node', function (string $file, string $case, array $ssh, string $class, Closure $execution, ?Closure $lock, string $status) {
    [$seed, $case] = drainCase($file, $case);
    ($this->useDatabase)("$file: drain $class", $seed);
    ($case['before'] ?? fn () => null)();
    DB::table('scheduled_volume_backups')->update(['stop_during_backup' => true]);
    // The command of a job that the drain must not stop.
    $other = ['match' => 'unrelated', 'delay_ms' => 60000];
    $world = OutsideWorld::start(ssh: [$other, ...$ssh, ...$case['ssh']], http: $case['http'] ?? []);
    $world->usePhp();
    $binary = $world->directory.'/coolify';
    copy(getenv('LARAVEL_GO_COOLIFY'), $binary);
    chmod($binary, 0700);
    ($this->goNode)('other-node', 'running');

    $env = ['WORKER_GRACE' => '1'] + $world->goEnvironment();
    $worker = LaravelGoWorker::start($binary, $env);
    $this->beforeApplicationDestroyed(function () use ($worker, $world) {
        $worker->stop(20);
        $world->stop();
    });
    $goJobs = ['COOLIFY_GO_JOBS' => 'RemoveContainerJob,'.class_basename($class)] + $env;
    LaravelGoWorker::push(['class' => RemoveContainerJob::class, 'args' => ['serverId' => DB::table('servers')->min('id'), 'containerName' => 'unrelated']], $goJobs);
    LaravelGoWorker::push(['class' => $class, 'args' => $case['args']], $goJobs);
    $commands = fn () => json_encode($world->transcript()['ssh'], JSON_UNESCAPED_SLASHES);
    waitFor('both jobs run their commands', fn () => str_contains($commands(), $ssh[0]['match']) && str_contains($commands(), 'unrelated'));
    $old = $execution()->sole();
    LaravelGoQueue::clear();

    [$code, $output] = drainNode($env, 'horizon:drain --timeout=20');

    $log = $worker->getErrorOutput();
    expect($code)->toBe(0, "$output\n$log")
        ->and($log)->not->toContain('RemoveContainerJob failed')
        ->and($old->refresh()->status)->toBe($status)
        ->and($old->message ?? $old->logs)->toContain(HorizonNodeDrainer::MOVED_MESSAGE)
        ->and(Redis::connection()->exists($this->pauseKey))->toBe(1);
    expect(thisNode()['state'])->toBe('paused');
    waitFor('the old job ends', fn () => collect(thisNode()['jobs'])->pluck('class')->doesntContain($class));
    LaravelGoQueue::settle();
    $jobs = LaravelGoQueue::jobs();
    expect(array_count_values(array_column($jobs, 'class'))[$class] ?? 0)->toBe(1)
        ->and(json_encode($jobs))->not->toContain('TaskFailed')->not->toContain('BackupFailed')->not->toContain('DeploymentFailed');
    if ($lock) {
        expect(Cache::lock($lock(), 1)->get())->toBeTrue();
    }
    if ($class === VolumeBackupJob::class) {
        expect($commands())->toContain('docker start');
    }

    drainNode($env, 'horizon:continue');

    expect(Redis::connection()->exists($this->pauseKey))->toBe(0);
    waitFor('the Go worker continues', fn () => thisNode()['state'] === 'running');
})->with([
    'scheduled task' => ['backups_tasks', 'runs a task in the only container', [['match' => 'docker exec', 'delay_ms' => 60000]], ScheduledTaskJob::class,
        fn () => ScheduledTaskExecution::query(), fn () => (new ScheduledTaskJob(ScheduledTask::find(1)))->middleware()[0]->getLockKey(new ScheduledTaskJob(ScheduledTask::find(1))), 'failed'],
    'database backup' => ['backups_database', 'backs up postgresql', [['match' => 'pg_dump', 'delay_ms' => 60000]], DatabaseBackupJob::class,
        fn () => ScheduledDatabaseBackupExecution::query(), fn () => (new DatabaseBackupJob(ScheduledDatabaseBackup::find(1)))->middleware()[0]->getLockKey(new DatabaseBackupJob(ScheduledDatabaseBackup::find(1))), 'failed'],
    'storage backup that stopped its containers' => ['backups_volume', 'backs up a volume', [['match' => 'docker stop', 'delay_ms' => 60000], ['match' => 'docker ps -q', 'stdout' => "aabbccddeeff\n"]], VolumeBackupJob::class,
        fn () => ScheduledVolumeBackupExecution::query(), fn () => (new VolumeBackupJob(ScheduledVolumeBackup::find(1)))->middleware()[0]->getLockKey(new VolumeBackupJob(ScheduledVolumeBackup::find(1))), 'failed'],
    'deployment' => ['deploy', 'fails when the build fails', [['match' => 'bash /artifacts/build.sh', 'delay_ms' => 12000]], ApplicationDeploymentJob::class,
        fn () => ApplicationDeploymentQueue::query()->where('id', 1), null, 'cancelled-by-user'],
]);

it('refuses to drain when no other Horizon can take the work', function (?string $horizon) {
    config(['constants.coolify.self_hosted' => false]);
    ($this->masters)(here: 'running', other: $horizon);

    expect(Artisan::call('horizon:drain'))->toBe(1)
        ->and(Artisan::output())->toContain('No Horizon master of another node is running');
})->with(['no other node' => [null], 'the other Horizon is paused' => ['paused']]);

it('refuses to drain without PHP when no other worker runs', function (?string $other) {
    ($this->goNode)(gethostname(), 'running');
    if ($other) {
        ($this->goNode)('other-node', $other);
    }
    $world = OutsideWorld::start(ssh: []);
    $this->beforeApplicationDestroyed(fn () => $world->stop());

    [$code, $output] = drainNode($world->goEnvironment(), 'horizon:drain');

    expect($code)->toBe(1)
        ->and($output)->toContain('No worker of another node is running')
        ->and(Redis::connection()->exists($this->pauseKey))->toBe(0);
})->with([null, 'paused', 'stopping']);

it('drains a node with Horizon', function () {
    ($this->useDatabase)('backups_tasks: drain', drainCase('backups_tasks', 'runs a task in the only container')[0]);
    ($this->masters)(here: 'paused', other: 'running');

    expect(Artisan::call('horizon:drain'))->toBe(0)
        ->and(trim(Artisan::output()))->toBe("Horizon on this node is paused.\nNo running work on this node.\nThis node stays paused until you run `php artisan horizon:continue` or restart Horizon.");
});
