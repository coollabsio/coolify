<?php

use App\Models\Server;
use App\Models\Team;
use Illuminate\Database\QueryException;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Foundation\Testing\RefreshDatabaseState;
use Illuminate\Support\Facades\DB;

uses(RefreshDatabase::class);

it('lets only one of two concurrent restores take the same SSH endpoint', function () {
    if (DB::connection()->getDriverName() !== 'pgsql') {
        $this->markTestSkipped('Two concurrent transactions need PostgreSQL.');
    }
    $default = DB::getDefaultConnection();
    config(['database.connections.concurrent' => config("database.connections.{$default}")]);
    [$firstId, $secondId] = collect([1, 2])->map(fn () => Server::factory()->create([
        'team_id' => Team::factory()->create()->id,
        'ip' => Server::PLACEHOLDER_IP,
        'ip_previous' => '203.0.113.10',
        'port' => 22,
    ])->id)->all();
    // The other connection sees only committed rows. The next test migrates again, which removes them.
    RefreshDatabaseState::$migrated = false;
    DB::commit();

    try {
        DB::setDefaultConnection('concurrent');
        DB::beginTransaction();
        expect(Server::query()->findOrFail($firstId)->restorePreviousIp())->toBeTrue();

        // The first restore is not committed yet, so the second one must wait.
        DB::setDefaultConnection($default);
        DB::statement("set lock_timeout = '300ms'");
        expect(fn () => Server::query()->findOrFail($secondId)->restorePreviousIp())
            ->toThrow(QueryException::class, 'lock timeout');

        DB::connection('concurrent')->commit();

        expect(Server::query()->findOrFail($secondId)->restorePreviousIp())->toBeFalse()
            ->and(Server::query()->where('ip', '203.0.113.10')->pluck('id')->all())->toBe([$firstId]);
    } finally {
        DB::setDefaultConnection($default);
        DB::purge('concurrent');
    }
});
