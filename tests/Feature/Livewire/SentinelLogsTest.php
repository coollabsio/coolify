<?php

use App\Livewire\Project\Shared\GetLogs;
use App\Livewire\Server\Sentinel\Logs;
use App\Models\InstanceSettings;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::create(['id' => 0]);
    $team = Team::factory()->create();
    $user = User::factory()->create();
    $team->members()->attach($user->id, ['role' => 'owner']);
    session(['currentTeam' => $team]);
    $this->actingAs($user);
    $this->server = Server::factory()->create(['team_id' => $team->id]);
});

it('shows Sentinel status and logs when the legacy flag and metrics are disabled', function (bool $recentHeartbeat) {
    $this->server->sentinelHeartbeat(isReset: ! $recentHeartbeat);
    $this->server->settings()->update(['is_sentinel_enabled' => false, 'is_metrics_enabled' => false]);

    Livewire::test(Logs::class, ['server_uuid' => $this->server->uuid])
        ->assertSee($recentHeartbeat ? 'In sync' : 'Out of sync')
        ->assertDontSee('Enable Sentinel')
        ->assertDontSee('Sentinel is disabled')
        ->assertSeeLivewire(GetLogs::class);
})->with([false, true]);

it('shows Sentinel status independently of optional metrics', function (bool $metricsEnabled, bool $recentHeartbeat) {
    $this->server->sentinelHeartbeat(isReset: ! $recentHeartbeat);
    $this->server->settings()->update([
        'is_sentinel_enabled' => false,
        'is_metrics_enabled' => $metricsEnabled,
    ]);

    Livewire::test(Logs::class, ['server_uuid' => $this->server->uuid])
        ->assertSee($recentHeartbeat ? 'In sync' : 'Out of sync')
        ->assertSeeLivewire(GetLogs::class);
})->with([false, true])->with([false, true]);

it('does not offer Sentinel controls or logs on unsupported servers', function (array $settings) {
    $this->server->settings()->update($settings);

    Livewire::test(Logs::class, ['server_uuid' => $this->server->uuid])
        ->assertDontSee('Enable Sentinel')
        ->assertDontSeeLivewire(GetLogs::class);
})->with([
    'build server' => [['server_role' => 'build', 'is_build_server' => true]],
    'swarm manager' => [['is_swarm_manager' => true]],
    'swarm worker' => [['is_swarm_worker' => true]],
]);
