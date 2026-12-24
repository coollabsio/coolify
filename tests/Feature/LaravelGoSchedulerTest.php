<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\ScheduledTask;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Queue\GoScheduler;
use Illuminate\Console\Scheduling\Event;
use Illuminate\Contracts\Console\Kernel;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Redis;
use Illuminate\Support\Once;
use Tests\Support\LaravelGoDatabases;
use Tests\Support\LaravelGoQueue;
use Tests\Support\LaravelGoState;
use Tests\Support\LaravelGoStubs\OutsideWorld;
use Tests\Support\LaravelGoWorker;

/*
 * Runs the events of one minute that App\Queue\GoScheduler gives to Go, in PHP and in Go. Both must queue the same jobs
 * with the same delays, take the same locks, and leave the same rows and files.
 */

beforeEach(function () {
    if (! getenv('LARAVEL_GO_WORKER')) {
        $this->markTestSkipped('Run scripts/test-laravel-go-live-jobs scheduler.');
    }
    $this->travelTo('2026-03-01 00:00:00');
    LaravelGoWorker::connect();
    $this->template = LaravelGoDatabases::clone(LaravelGoDatabases::template());
    LaravelGoDatabases::use($this->template);
    InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.example.com']);
    Team::factory()->create(['id' => 0]);
    $key = PrivateKey::factory()->create(['team_id' => 0]);
    $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => 0])->id]);
    Server::factory()->create(['id' => 0, 'uuid' => 'server-0', 'team_id' => 0, 'ip' => '192.0.2.10', 'private_key_id' => $key->id]);
    DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false, 'server_timezone' => 'UTC', 'docker_cleanup_frequency' => '* * * * *']);
    Application::factory()->create(['id' => 1, 'uuid' => 'application-1', 'status' => 'running:healthy', 'environment_id' => $environment->id, 'destination_id' => StandaloneDocker::where('server_id', 0)->value('id')]);
    ScheduledTask::forceCreate(['id' => 1, 'uuid' => 'task-1', 'name' => 'Task', 'command' => 'true', 'frequency' => '* * * * *', 'team_id' => 0, 'application_id' => 1]);
    foreach ([101 => [now()->subDays(100), 'failed'], 102 => [now()->subDays(1), 'failed'], 103 => [now()->subDays(100), 'claimed']] as $id => [$created, $status]) {
        DB::table('scheduled_job_deliveries')->insert(['id' => $id, 'uuid' => "occurrence-$id", 'schedule_key' => "scheduled-task:$id", 'scheduled_for' => $created, 'job_type' => 'scheduled-task', 'resource_id' => 1, 'payload' => '[]', 'status' => $status, 'started_at' => now(), 'created_at' => $created, 'updated_at' => $created]);
    }
    $this->world = OutsideWorld::start();
    $this->world->usePhp();
    $this->databases = [$this->template];
    $this->beforeApplicationDestroyed(function () {
        $this->world->stop();
        DB::purge('pgsql');
        array_map(LaravelGoDatabases::drop(...), $this->databases);
    });
    $this->directory = fn (string $path): string => $this->world->goEnvironment()['COOLIFY_STORAGE_PATH']."/$path";
});

/** Each schedule:run is a new process, so it reads the settings again. The events of this minute that belong to Go, or the other ones. */
function dueEvents(bool $go = true): Collection
{
    Once::flush();

    return app(Kernel::class)->resolveConsoleSchedule()->dueEvents(app())->filter(fn (Event $event): bool => GoScheduler::owns($event) === $go);
}

function runInPhpSchedule(): void
{
    Once::flush();
    $schedule = app(Kernel::class)->resolveConsoleSchedule();
    foreach ($schedule->dueEvents(app()) as $event) {
        if (! GoScheduler::owns($event) || ! $event->filtersPass(app()) || $event->onOneServer && ! $schedule->serverShouldRun($event, now())) {
            continue;
        }
        if ($event->command === null) {
            $event->run(app());
        } elseif (! $event->shouldSkipDueToOverlapping()) {
            // In this process, because a new one has no fixed time and no test database.
            preg_match('/--type=(\S+)/', $event->command, $type);
            Artisan::call('scheduled:dispatch', $type ? ['--type' => $type[1]] : []);
            $event->mutex->forget($event);
        }
    }
}

/** @return array<string, mixed> */
function scheduleResult(array $before): array
{
    LaravelGoQueue::settle();
    $delays = LaravelGoQueue::skipDelays();
    sort($delays);
    $locks = array_map(fn (string $key): string => substr($key, strpos($key, 'schedule-')), Redis::connection('default')->keys('*schedule-*'));
    sort($locks);
    $jobs = array_map(json_encode(...), LaravelGoState::normalize(LaravelGoQueue::jobs()));
    sort($jobs);

    $rows = LaravelGoState::normalize(LaravelGoState::diff($before, LaravelGoState::snapshot()));
    foreach ($rows as &$table) {
        // The dispatchers of the concurrent mode insert their rows in any order.
        $table['added'] = array_map(fn (array $row): string => json_encode(array_diff_key($row, ['id' => true, 'uuid' => true])), $table['added'] ?? []);
        sort($table['added']);
    }

    return ['delays' => $delays, 'locks' => $locks, 'jobs' => $jobs, 'rows' => $rows];
}

dataset('minutes', [
    'midnight, when almost everything is due' => ['2026-03-04 00:00:20', []],
    'a minute without hourly jobs' => ['2026-03-04 05:07:00', []],
    'an even minute' => ['2026-03-04 05:08:59', []],
    'a quarter of an hour' => ['2026-03-04 05:15:00', []],
    'the daily cleanup of occurrences' => ['2026-03-04 04:00:00', []],
    'the first renewal of certificates' => ['2026-03-04 01:00:00', []],
    'the second renewal of certificates' => ['2026-03-04 13:00:00', []],
    'update checks in the time zone of the instance' => ['2026-03-04 05:00:00', ['update_check_frequency' => '30 10 * * *', 'auto_update_frequency' => '30 * * * *', 'instance_timezone' => 'Asia/Kolkata']],
    'half an hour before in this time zone' => ['2026-03-04 04:30:00', ['update_check_frequency' => '30 10 * * *', 'instance_timezone' => 'Asia/Kolkata']],
    'an hour that the clock change skips' => ['2026-03-29 01:30:00', ['update_check_frequency' => '30 2 * * *', 'auto_update_frequency' => '30 3 * * *', 'instance_timezone' => 'Europe/Berlin']],
    'an hour that the clock change repeats' => ['2026-10-25 01:30:00', ['update_check_frequency' => '30 2 * * *', 'instance_timezone' => 'Europe/Berlin']],
    'an unknown time zone' => ['2026-03-04 06:00:00', ['update_check_frequency' => '0 6 * * *', 'instance_timezone' => 'Mars/Olympus']],
    'an instance without automatic updates' => ['2026-03-04 00:00:00', ['is_auto_update_enabled' => false]],
    'a short interval of the update check' => ['2026-03-04 00:10:00', ['update_check_frequency' => '*/10 * * * *', 'auto_update_frequency' => '10 0 * * *']],
    'the concurrent mode' => ['2026-03-04 05:07:00', [], ['constants.coolify.scheduled_jobs_dispatch_mode' => 'concurrent'], ['SCHEDULED_JOBS_DISPATCH_MODE' => ' Concurrent ']],
    'Coolify Cloud' => ['2026-03-04 05:07:00', [], ['constants.coolify.self_hosted' => false]],
    'the sequential mode on Coolify Cloud' => ['2026-03-04 05:07:00', [], ['constants.coolify.self_hosted' => false, 'constants.coolify.scheduled_jobs_dispatch_mode' => 'sequential'], ['SCHEDULED_JOBS_DISPATCH_MODE' => 'sequential']],
    'another instance ID' => ['2026-03-04 00:00:00', [], ['app.id' => 'instance-2'], ['APP_ID' => 'instance-2']],
]);

it('starts the same work in Go as in PHP', function (string $time, array $settings, array $config = [], array $env = []) {
    config($config);
    InstanceSettings::query()->update($settings);
    $this->travelTo($time);

    foreach (['php', 'go'] as $runtime) {
        $this->databases[] = $database = LaravelGoDatabases::clone($this->template);
        LaravelGoDatabases::use($database);
        LaravelGoWorker::connect();
        $before = LaravelGoState::snapshot();
        $runtime === 'php' ? runInPhpSchedule() : $log = LaravelGoWorker::tick($env + $this->world->goEnvironment());
        $results[$runtime] = scheduleResult($before);
    }

    expect($results['php']['jobs'])->not->toBe([])
        ->and($results['go'])->toEqual($results['php'], "The log of Go:\n$log")
        ->and($results['php']['locks'])->toHaveCount(dueEvents()->filter(fn (Event $event): bool => $event->onOneServer)->count());
})->with('minutes');

it('starts nothing twice when both schedulers run', function (string $first) {
    $this->travelTo('2026-03-04 00:00:00');
    $go = fn (): string => LaravelGoWorker::tick($this->world->goEnvironment());
    $first === 'php' ? runInPhpSchedule() : $go();
    $once = LaravelGoState::snapshot();
    $queued = scheduleResult($once);

    $first === 'php' ? $go() : runInPhpSchedule();

    expect(scheduleResult($once)['jobs'])->toBe($queued['jobs'])
        ->and(LaravelGoState::diff($once, LaravelGoState::snapshot()))->toBe([]);
})->with(['php', 'go']);

it('waits for a dispatcher that still runs', function () {
    $this->travelTo('2026-03-04 05:07:00');
    $event = dueEvents()->first(fn (Event $event): bool => str_contains((string) $event->command, 'scheduled:dispatch'));
    expect($event->mutex->create($event))->toBeTrue();

    LaravelGoWorker::tick($this->world->goEnvironment());

    expect(DB::table('scheduled_job_deliveries')->where('job_type', 'docker-cleanup')->exists())->toBeFalse();
    $event->mutex->forget($event);
    $this->travelTo('2026-03-04 05:08:00');
    LaravelGoWorker::tick($this->world->goEnvironment());
    expect(DB::table('scheduled_job_deliveries')->where('job_type', 'docker-cleanup')->count())->toBe(1);
});

it('starts nothing in maintenance mode', function () {
    Cache::put('illuminate:foundation:down', ['retry' => 60]);

    LaravelGoWorker::tick($this->world->goEnvironment());

    expect(LaravelGoQueue::payloads())->toBe([])->and(Redis::connection('default')->keys('*schedule-*'))->toBe([]);
});

it('deletes the old local files of PHP', function () {
    $this->travelTo('2026-03-04 05:00:00');
    $file = function (string $path, string $time): string {
        $file = ($this->directory)("app/$path");
        if (! is_dir(dirname($file))) {
            mkdir(dirname($file), 0700, true);
        }
        file_put_contents($file, 'x');
        touch($file, strtotime("$time UTC"));

        return $file;
    };
    $old = [$file('livewire-tmp/old', '2026-03-04 03:59:59'), $file('livewire-tmp/a/old', '2026-03-01 00:00:00'), $file('ssh/keys/ssh_key@unknown', '2026-03-03 04:59:59')];
    $kept = [$file('livewire-tmp/new', '2026-03-04 04:00:00'), $file('outside', '2026-01-01 00:00:00'), $file('ssh/keys/ssh_key@young', '2026-03-03 05:00:00'), $file('ssh/keys/ssh_key@'.PrivateKey::value('uuid'), '2026-01-01 00:00:00')];
    symlink(($this->directory)('app/outside'), ($this->directory)('app/livewire-tmp/link'));

    LaravelGoWorker::tick($this->world->goEnvironment());

    expect(array_filter($old, file_exists(...)))->toBe([])->and(array_filter($kept, file_exists(...)))->toBe($kept);
});

it('deletes the files of old SSH connections only while multiplexing is on', function () {
    $this->travelTo('2026-03-04 05:00:00');
    $environment = $this->world->goEnvironment() + ['SSH_MUX_ORPHAN_REAP_ENABLED' => 'true'];
    // The cleanup must not see the processes of this machine.
    $ps = $this->world->directory.'/ps';
    file_put_contents($ps, "#!/bin/sh\n");
    chmod($ps, 0700);
    touch($file = ($this->directory)('app/ssh/mux/mux_unknown_1'));

    LaravelGoWorker::tick(['MUX_ENABLED' => 'false'] + $environment);
    expect(file_exists($file))->toBeTrue();

    $this->travelTo('2026-03-04 06:00:00');
    LaravelGoWorker::tick(['MUX_ENABLED' => 'true'] + $environment);
    clearstatcache();
    expect(file_exists($file))->toBeFalse();
});

it('gives only the events of Go away while Go runs them', function () {
    config(['constants.ssh.mux_enabled' => true]);
    $this->travelTo('2026-03-04 00:00:00');
    $passing = fn (bool $go): int => dueEvents($go)->filter(fn (Event $event): bool => $event->filtersPass(app()))->count();
    [$go, $php] = [dueEvents()->count(), $passing(false)];
    expect($go)->toBeGreaterThan(10)->and($php)->toBeGreaterThan(5)->and($passing(true))->toBe($go);

    // Go runs, but the setting is off.
    LaravelGoWorker::tick($this->world->goEnvironment());
    expect($passing(true))->toBe($go);

    config(['constants.coolify.go_scheduler' => true]);
    expect($passing(true))->toBe(0)->and($passing(false))->toBe($php);

    // Go stopped.
    Cache::forget(GoScheduler::HEARTBEAT);
    expect($passing(true))->toBe($go);
});
