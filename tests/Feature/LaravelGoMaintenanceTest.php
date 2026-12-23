<?php

use App\Services\ScheduledJobDeliveryService;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Process;

it('runs scheduled delivery cleanup once under the selected owner and rolls back an interrupted tick', function () {
    $db = DB::connection()->getConfig();
    expect($db['driver'])->toBe('pgsql')
        ->and($db['database'])->toBe('coolify_testing')
        ->and($db['host'])->toBe('127.0.0.1');

    $schema = 'laravel_go_'.bin2hex(random_bytes(8));
    DB::statement("CREATE SCHEMA $schema");
    $this->beforeApplicationDestroyed(fn () => DB::statement("DROP SCHEMA $schema CASCADE"));
    config(['database.connections.pgsql.search_path' => $schema]);
    DB::purge('pgsql');
    expect(DB::scalar('SELECT current_schema()'))->toBe($schema);
    $this->artisan('migrate', ['--force' => true])->assertSuccessful();

    // Only the disposable schema has this ownership record. No product migration.
    DB::statement('CREATE TABLE maintenance_pilot (task text PRIMARY KEY, owner text NOT NULL, last_run_at timestamptz)');
    $owner = DB::table('maintenance_pilot');
    $owner->insert(['task' => 'cleanup:scheduled-job-occurrences', 'owner' => 'php']);
    $tick = '2026-03-29T04:00:15Z';
    $this->travelTo(Carbon::parse($tick));
    $deliveries = DB::table('scheduled_job_deliveries');
    $rows = [];
    $add = function (string $status, int $age, ?int $updated = null) use (&$rows) {
        $key = 'fixture-'.count($rows);
        $rows[] = [
            'uuid' => $key, 'schedule_key' => $key, 'scheduled_for' => now()->subSeconds($age),
            'job_type' => 'scheduled-task', 'resource_id' => 0, 'status' => $status,
            'created_at' => now()->subSeconds($age), 'updated_at' => now()->subSeconds($updated ?? $age),
        ];
    };
    $day = 86400;
    $add('claimed', 2 * $day);
    $add('claimed', 2 * $day + 1);
    $add('claimed', 31 * $day, 1);
    $add('claimed', 31 * $day);
    foreach (['failed', 'skipped', 'pending', 'enqueued'] as $status) {
        $add($status, 30 * $day);
        $add($status, 30 * $day + 1);
    }
    for ($i = 0; $i < 101; $i++) {
        $add('skipped', 31 * $day);
    }

    $snapshot = fn () => DB::table('scheduled_job_deliveries')->orderBy('id')->get()->all();
    $deliveries->insert($rows);
    $before = $snapshot();
    app(ScheduledJobDeliveryService::class)->deleteOldOccurrences();
    $expected = $snapshot();
    expect($expected)->toHaveCount(9)
        ->and($expected[0]->status)->toBe('claimed')
        ->and($expected[1]->status)->toBe('failed')
        ->and($expected[2]->status)->toBe('claimed');
    $deliveries->truncate();
    $deliveries->insert($rows);
    expect($snapshot())->toEqual($before);

    $start = fn (string $time, ?string $target = null) => Process::timeout(15)->env([
        'TEST_DATABASE_URL' => sprintf('postgres://%s:%s@127.0.0.1:%s/coolify_testing?sslmode=disable',
            rawurlencode($db['username']), rawurlencode($db['password']), $db['port']),
        'LARAVEL_GO_TEST_SCHEMA' => $target ?? $schema,
    ])->start([getenv('LARAVEL_GO_MAINTENANCE'), $time]);
    $run = function (string $time) use ($start) {
        $result = $start($time)->wait();
        expect($result->successful())->toBeTrue($result->errorOutput());

        return json_decode($result->output(), true, flags: JSON_THROW_ON_ERROR);
    };

    expect($start($tick, 'public')->wait()->successful())->toBeFalse()
        ->and($run($tick)['ran'])->toBeFalse();
    $owner->update(['owner' => 'go']);
    expect($run('2026-03-29T04:01:00Z')['ran'])->toBeFalse()
        ->and($snapshot())->toEqual($before);

    // Block the deletion after the stale claim update. The second worker must
    // skip this tick and shutdown must undo the first worker's partial work.
    DB::beginTransaction();
    try {
        DB::table('scheduled_job_deliveries')->where('uuid', 'fixture-5')->lockForUpdate()->first();
        $worker = $start($tick);
        $deadline = hrtime(true) + 5_000_000_000;
        do {
            $blocked = DB::scalar('SELECT EXISTS (SELECT 1 FROM pg_locks WHERE NOT granted AND pg_backend_pid() = ANY(pg_blocking_pids(pid)))');
        } while (! $blocked && $worker->running() && hrtime(true) < $deadline);
        expect($blocked)->toBeTrue()
            ->and($run($tick)['ran'])->toBeFalse();
        $worker->signal(SIGTERM);
        expect($worker->wait()->successful())->toBeFalse();
    } finally {
        DB::rollBack();
    }
    expect($snapshot())->toEqual($before)
        ->and($owner->value('last_run_at'))->toBeNull();

    // Europe/Budapest enters daylight saving time on this day. Both times
    // represent the same UTC occurrence.
    expect($run('2026-03-29T06:00:15+02:00'))->toEqual(['ran' => true, 'failed' => 2, 'deleted' => 104])
        ->and($snapshot())->toEqual($expected)
        ->and($run('2026-03-29T04:00:40Z')['ran'])->toBeFalse()
        ->and($run('2026-03-28T04:00:00Z')['ran'])->toBeFalse();
    $owner->update(['owner' => 'draining']);
    expect($run('2026-03-30T04:00:00Z')['ran'])->toBeFalse();
    $owner->update(['owner' => 'php']);
    expect($run('2026-03-30T04:00:00Z')['ran'])->toBeFalse();
    app(ScheduledJobDeliveryService::class)->deleteOldOccurrences();
    expect($snapshot())->toEqual($expected);
})->skip(! getenv('LARAVEL_GO_MAINTENANCE'), 'Requires scripts/test-laravel-go.');
