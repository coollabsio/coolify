<?php

use App\Events\CloudflareTunnelChanged;
use App\Events\ServerPackagesUpdateFinished;
use App\Events\ServiceStartFinished;
use App\Jobs\FinalizeResourceMigrationJob;
use App\Jobs\HostPathCloneJob;
use App\Jobs\VolumeCloneJob;
use App\Queue\GoHandoff;
use App\Queue\GoVolumeTransfer;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Redis;
use Tests\Support\LaravelGoDatabases;
use Tests\Support\LaravelGoProof;
use Tests\Support\LaravelGoQueue;
use Tests\Support\LaravelGoShard;
use Tests\Support\LaravelGoState;
use Tests\Support\LaravelGoStubs\OutsideWorld;
use Tests\Support\LaravelGoWorker;

/*
 * Runs each case of tests/Support/LaravelGoLiveJobs in two copies of one seeded database: with Laravel's queue worker,
 * and with the Go worker. Both must leave the same rows, queued jobs, SSH commands, and HTTP requests.
 * backend/internal/live/README.md describes the case files.
 */

dataset('live jobs', function () {
    $selected = array_filter(explode(',', (string) getenv('LARAVEL_GO_CASES')));
    foreach (LaravelGoShard::of(glob(dirname(__DIR__).'/Support/LaravelGoLiveJobs/*.php')) as $file) {
        $area = basename($file, '.php');
        if ($selected === [] || in_array($area, $selected, true)) {
            foreach (array_keys((require $file)['cases']) as $case) {
                yield "$area: $case" => [$file, $case];
            }
        }
    }
});

it('runs the job in Go with the same results as in PHP', function (string $file, string $name) {
    // A fixed time, so a stored time must come from now() in both runtimes.
    $this->travelTo('2026-03-04 05:06:07');
    LaravelGoWorker::connect();
    ['seed' => $seed, 'cases' => $cases, 'idle' => $idle] = (require $file) + ['idle' => []];
    $case = $cases[$name] + ['args' => [], 'before' => null, 'ssh' => [], 'http' => [], 'env' => [], 'cache' => [], 'check' => null, 'delay' => null, 'normalize' => null, 'runtimes' => ['php', 'go']];
    $short = class_basename($case['job']);
    expect(GoHandoff::ALLOWED)->toContain($case['job']);

    $seeded = LaravelGoDatabases::seeded(isset($case['seed']) ? "$file: $name" : $file, function () use ($case, $seed) {
        // Older rows, so that a write of updated_at is visible.
        $this->travelTo('2026-03-01 00:00:00', $case['seed'] ?? $seed);
        $this->travelTo('2026-03-04 05:06:07');
    });
    $world = OutsideWorld::start(ssh: $case['ssh'], http: $case['http']);
    $world->usePhp();
    $databases = [];
    $this->beforeApplicationDestroyed(function () use (&$databases, $world) {
        $world->stop();
        DB::purge('pgsql');
        array_map(LaravelGoDatabases::drop(...), $databases);
    });

    $results = $logs = [];
    foreach ($case['runtimes'] as $runtime) {
        $databases[] = $database = LaravelGoDatabases::clone($seeded);
        LaravelGoDatabases::use($database);
        LaravelGoWorker::connect();
        $world->reset();
        if ($case['before']) {
            $case['before']();
        }
        LaravelGoQueue::clear();
        $before = LaravelGoState::snapshot();

        $job = ['class' => $case['job'], 'args' => $case['args']];
        [$outcome, $delay, $retry, $log] = $runtime === 'php'
            ? [...runInPhp($job, $case['delay']), (string) DB::table('failed_jobs')->value('exception')]
            : runInGo($job, $case['delay'], $case['env'] + $world->goEnvironment() + ['COOLIFY_GO_JOBS' => $short]);
        LaravelGoQueue::settle();

        $result = [
            'outcome' => $outcome,
            'retry after' => $delay,
            'rows' => LaravelGoState::diff($before, LaravelGoState::snapshot()),
            'queued' => LaravelGoQueue::jobs($retry),
            'outside' => $world->transcript(),
            'cache' => cacheEntries($case['cache']),
        ];
        if ($runtime === $case['runtimes'][0]) {
            $unused = LaravelGoProof::unusedReplies($file, $name, count($cases), $world);
            if ($outcome === 'done') {
                $changes = [...Arr::except($result, ['outcome', 'cache']), 'cache' => array_filter(array_column($result['cache'], 0))];
                LaravelGoProof::somethingHappened($changes, ! in_array($name, $idle, true), 'The job');
            }
        }
        $logs[$runtime] = basename($file, '.php').": $name\n".$log.DB::table('failed_jobs')->pluck('exception')->map(fn (string $exception): string => substr($exception, 0, 600))->implode("\n");
        $results[$runtime] = LaravelGoState::normalize($case['normalize'] ? $case['normalize']($result) : $result);
        if ($dump = getenv('LARAVEL_GO_DUMP')) {
            file_put_contents($dump.'/'.preg_replace('/\W+/', '-', $name).".$runtime.json", json_encode($results[$runtime], JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE));
        }
    }

    if (getenv('LARAVEL_GO_FROM_HORIZON') && $case['runtimes'] === ['go'] && $results['go']['outcome'] === 'dropped') {
        test()->markTestSkipped('PHP cannot queue this job.');
    }
    LaravelGoProof::everyReplyWasUsed($unused);
    if ($case['runtimes'] === ['go']) {
        expect($results['go']['outcome'])->toBe($case['outcome'], "The log of the Go worker for {$logs['go']}");
        $case['check']($results['go']);

        return;
    }
    expect($results['php']['outcome'])->toBe($case['outcome'], "The outcome in PHP is not the one that the case expects.\n".substr($logs['php'] ?? '', 0, 1500))
        ->and($results['go'])->toEqual($results['php'], "The log of the Go worker for {$logs['go']}");
    if ($case['check']) {
        $case['check']($results['php']);
    }
})->with('live jobs')->skip(! getenv('LARAVEL_GO_COOLIFY'), 'Run scripts/test-laravel-go-live-jobs.');

/**
 * The value of each cache key, and its remaining time in steps of 30 seconds, because it counts down in the real time.
 *
 * @param  list<string>  $keys
 * @return array<string, array{mixed, int}>
 */
function cacheEntries(array $keys): array
{
    $entries = [];
    foreach ($keys as $key) {
        $entries[$key] = [Cache::get($key), (int) ceil(Redis::connection('cache')->ttl(config('cache.prefix').$key) / 30)];
    }

    return $entries;
}

/**
 * One attempt with Laravel's worker. The outcome is done, failed, retried, or dropped by the unique lock.
 *
 * @return array{string, int|null, string|null}
 */
function runInPhp(array $job, ?int $delay): array
{
    LaravelGoWorker::push($job);
    LaravelGoQueue::settle();
    if (hasImmediateListener($job['class'])) {
        return ['done', null, null];
    }
    $waiting = LaravelGoQueue::payloads();
    if ($waiting === []) {
        return ['dropped', null, null];
    }
    // A constructor can queue other jobs, for example the pull request comment of a deployment.
    [$queue, $payload] = collect($waiting)->first(fn (array $entry) => json_decode($entry[1], true)['displayName'] === $job['class']) ?? $waiting[0];
    if ($payload !== $waiting[0][1] && Redis::connection()->lrem("queues:$queue", 1, $payload)) {
        Redis::connection()->lpush("queues:$queue", $payload);
    }
    if ($delay !== null) {
        expect(LaravelGoQueue::skipDelays())->toBe([$delay]);
    }
    $uuid = json_decode($payload, true)['uuid'];
    Artisan::call('queue:work', ['--once' => true, '--queue' => $queue, '--tries' => 1]);
    if ($job['class'] === GoVolumeTransfer::class) {
        runChainInPhp();
    }
    if (DB::table('failed_jobs')->exists()) {
        return ['failed', null, null];
    }
    foreach (Redis::connection()->zrange("queues:$queue:delayed", 0, -1, true) as $payload => $due) {
        if (json_decode($payload, true)['uuid'] === $uuid) {
            return ['retried', (int) $due - now()->getTimestamp(), $uuid];
        }
    }
    $again = collect(LaravelGoQueue::payloads())->contains(fn (array $entry) => json_decode($entry[1], true)['uuid'] === $uuid);

    return $again ? ['retried', 0, $uuid] : ['done', null, null];
}

/**
 * PHP runs the listener of these events in the process that sends the event, so they are never on a queue of PHP.
 */
function hasImmediateListener(string $class): bool
{
    return in_array($class, [ServiceStartFinished::class, CloudflareTunnelChanged::class, ServerPackagesUpdateFinished::class], true);
}

/**
 * The other steps of the chain that PHP queues for a GoVolumeTransfer. Jobs that a step queues stay on the queue.
 */
function runChainInPhp(): void
{
    $steps = ['Closure', class_basename(VolumeCloneJob::class), class_basename(HostPathCloneJob::class), class_basename(FinalizeResourceMigrationJob::class)];
    while ($next = collect(LaravelGoQueue::payloads())->first(fn (array $entry): bool => $entry[0] === 'high' && str_starts_with(class_basename(json_decode($entry[1], true)['displayName']), 'Closure') || in_array(class_basename(json_decode($entry[1], true)['displayName']), $steps, true))) {
        Redis::connection()->lrem('queues:high', 1, $next[1]);
        Redis::connection()->lpush('queues:high', $next[1]);
        Artisan::call('queue:work', ['--once' => true, '--queue' => 'high', '--tries' => 1]);
    }
}

/**
 * One attempt with the Go worker. The last value is its log.
 *
 * @param  array<string, string>  $env
 * @return array{string, int|null, null, string}
 */
function runInGo(array $job, ?int $delay, array $env): array
{
    if (! getenv('LARAVEL_GO_FROM_HORIZON') || hasImmediateListener($job['class'])) {
        LaravelGoWorker::push($job, $env);
    } else {
        try {
            if (! LaravelGoWorker::pushThroughHorizon($job)) {
                return ['dropped', null, null, ''];
            }
        } catch (InvalidArgumentException) {
            test()->markTestSkipped('The constructor of PHP refuses this job, so it never waits in Horizon.');
        }
    }
    // The worker runs each job in its queue. A job that it queues itself goes to PHP, where the test can read it.
    $worker = ['COOLIFY_GO_JOBS' => ''] + $env;
    $log = LaravelGoWorker::once($worker);
    if ($delay !== null) {
        expect(LaravelGoQueue::skipDelays())->toHaveCount(1)->each->toBeBetween($delay - 5, $delay);
        $log .= LaravelGoWorker::once($worker);
    }

    return match (true) {
        DB::table('failed_jobs')->exists() => ['failed', null, null, $log],
        preg_match('/runs again in (\d+) seconds/', $log, $match) === 1 => ['retried', (int) $match[1], null, $log],
        str_contains($log, 'holds the unique lock') => ['dropped', null, null, $log],
        default => ['done', null, null, $log],
    };
}
