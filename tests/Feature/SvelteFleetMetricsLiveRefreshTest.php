<?php

use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

/*
 * The live refresh of the Svelte Metrics page (GET /metrics/data?poll=1). Every refresh reads the full range from
 * each server over SSH, so the servers are read at most once a minute. A second tab polls inside that minute and
 * must still get an answer. The servers here are unreachable, so a read runs without SSH; the list of servers in
 * the answer shows whether the servers were read again.
 */
beforeEach(function () {
    Queue::fake();
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create(['id' => 0]));
    $this->team = Team::factory()->create();
    $user = User::factory()->create();
    $user->teams()->attach($this->team, ['role' => 'owner']);
    $this->otherTeam = Team::factory()->create();
    $user->teams()->attach($this->otherTeam, ['role' => 'owner']);
    $this->actingAs($user);
    session(['currentTeam' => $this->team]);
    $this->privateKey = PrivateKey::factory()->create(['team_id' => $this->team->id]);
    $this->travelTo('2026-12-22 10:00:00');
    // A first load, as of the page: it starts the session that the polls of every tab then send.
    metricsServerNames('');
});

function addUnreachableMetricsServer(string $name): Server
{
    $server = Server::factory()->create(['team_id' => test()->team->id, 'private_key_id' => test()->privateKey->id, 'name' => $name]);
    $server->settings->update(['is_metrics_enabled' => true]);
    $server->settings->forceFill(['is_reachable' => false, 'is_usable' => false])->saveQuietly();

    return $server;
}

/** The names of the servers in the answer of the data endpoint. */
function metricsServerNames(string $query): array
{
    // The session cookie of the browser: every tab of it sends the same one.
    return test()->withCredentials()->withCookie(session()->getName(), session()->getId())
        ->getJson('/metrics/data?'.$query)->assertOk()->json('serverOptions.*.label');
}

test('a second live refresh inside the minute gets the answer of the first and does not read the servers again', function () {
    addUnreachableMetricsServer('web-1');
    expect(metricsServerNames('poll=1'))->toBe(['web-1']);

    addUnreachableMetricsServer('web-2');
    $this->travel(30)->seconds();

    expect(metricsServerNames('poll=1'))->toBe(['web-1']);
});

test('a live refresh reads the servers again after a minute', function () {
    addUnreachableMetricsServer('web-1');
    metricsServerNames('poll=1');
    addUnreachableMetricsServer('web-2');

    $this->travel(60)->seconds();

    expect(metricsServerNames('poll=1'))->toEqualCanonicalizing(['web-1', 'web-2']);
});

test('a live refresh with other filters and a load without live refresh read the servers', function (string $query) {
    addUnreachableMetricsServer('web-1');
    metricsServerNames('poll=1');
    addUnreachableMetricsServer('web-2');

    expect(metricsServerNames($query))->toEqualCanonicalizing(['web-1', 'web-2']);
})->with(['poll=1&range=7d', 'poll=1&cmetric=memory', 'range=24h']);

test('a live refresh does not get the stored answer of another team', function () {
    addUnreachableMetricsServer('web-1');
    expect(metricsServerNames('poll=1'))->toBe(['web-1']);

    session(['currentTeam' => $this->otherTeam]);
    session()->save();

    expect(metricsServerNames('poll=1'))->toBe([]);
});

test('a live refresh reads the servers again a minute after the start of a slow read', function () {
    $this->freezeTime();
    addUnreachableMetricsServer('web-1');
    $start = now()->toImmutable();
    $slow = true;
    Server::retrieved(function () use (&$slow) {
        if ($slow) {
            $slow = false;
            $this->travel(5)->seconds();
        }
    });
    metricsServerNames('poll=1');
    expect($slow)->toBeFalse();
    addUnreachableMetricsServer('web-2');

    $this->travelTo($start->addSeconds(60));

    expect(metricsServerNames('poll=1'))->toEqualCanonicalizing(['web-1', 'web-2']);
});
