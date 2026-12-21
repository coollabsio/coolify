<?php

use App\Actions\Server\StartSentinel;
use App\Actions\Server\StopSentinel;
use App\Livewire\Server\Charts;
use App\Livewire\Server\Sentinel;
use App\Livewire\Server\Show;
use App\Models\InstanceSettings;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    Queue::fake();
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->server->settings()->update([
        'is_reachable' => true,
        'is_usable' => true,
        'server_role' => 'deployment',
        'is_build_server' => false,
        'is_metrics_enabled' => true,
        'is_sentinel_enabled' => true,
    ]);
    $this->server->refresh()->load('settings');
});

afterEach(function () {
    Server::flushIdentityMap();
});

function expectSentinelTurnedOff(Server $server): void
{
    $settings = $server->settings()->firstOrFail();
    expect($settings->server_role->value)->toBe('build')
        ->and($settings->is_metrics_enabled)->toBeFalse()
        ->and($settings->is_sentinel_enabled)->toBeFalse()
        ->and($settings->is_sentinel_debug_enabled)->toBeFalse();
    StopSentinel::assertPushed(1);
}

it('turns off sentinel and metrics when the UI sets a server to builds only', function () {
    Livewire::actingAs($this->user)
        ->test(Show::class, ['server_uuid' => $this->server->uuid])
        ->set('serverRole', 'build')
        ->call('requestServerRoleChange')
        ->assertDispatched('info', 'Sentinel has been disabled as build servers cannot run Sentinel.');

    expectSentinelTurnedOff($this->server);
});

it('turns off sentinel and metrics when the API sets a server to builds only', function () {
    $token = $this->user->createToken('write-token', ['write']);
    $token->accessToken->forceFill(['team_id' => $this->team->id])->save();

    $this->withToken($token->plainTextToken)
        ->patchJson("/api/v1/servers/{$this->server->uuid}", ['server_role' => 'build'])
        ->assertCreated();

    expectSentinelTurnedOff($this->server);
});

it('stops sentinel when metrics are disabled on a build server that still has sentinel on', function () {
    // State left by older versions: the role was changed to build, but Sentinel stayed on.
    $this->server->settings()->update(['server_role' => 'build', 'is_build_server' => true]);
    Server::flushIdentityMap();

    Livewire::actingAs($this->user)
        ->test(Charts::class, ['server_uuid' => $this->server->uuid])
        ->call('toggleMetrics')
        ->assertDispatched('success', 'Metrics disabled. Sentinel stopped, as build servers cannot run Sentinel.');

    expectSentinelTurnedOff($this->server);
});

it('rejects sync after the server changes to builds only', function () {
    $page = Livewire::actingAs($this->user)
        ->test(Sentinel::class, ['server' => $this->server]);

    $this->server->settings()->update([
        'server_role' => 'build',
        'is_build_server' => true,
        'is_sentinel_enabled' => false,
        'is_metrics_enabled' => false,
    ]);
    Server::flushIdentityMap();

    $page->call('restartSentinel')
        ->assertNotDispatched('sentinel-restart-requested')
        ->assertDispatched('error', 'Sentinel does not run on build-only servers.');

    StartSentinel::assertNotPushed();
});

it('refuses a Svelte Sentinel restart after the server changes to builds only', function () {
    $this->team->update(['show_boarding' => false]);
    $this->server->settings()->update(['server_role' => 'build', 'is_build_server' => true]);
    Server::flushIdentityMap();

    $this->actingAs($this->user)->postJson(route('server.sentinel.command', ['server_uuid' => $this->server->uuid]), ['command' => 'restart'])
        ->assertOk()
        ->assertJsonPath('restarting', false)
        ->assertJsonPath('toasts', [['error', null, 'Sentinel does not run on build-only servers.']]);

    StartSentinel::assertNotPushed();
});
