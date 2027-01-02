<?php

use App\Actions\Server\StartSentinel;
use App\Actions\Server\StopSentinel;
use App\Livewire\Server\Charts;
use App\Livewire\Server\Sentinel;
use App\Livewire\Server\Show;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\Process;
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
        ->assertDispatched('info', 'Sentinel has been turned off. To keep metrics on this build server, turn on Sentinel on the Sentinel page.');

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
        ->assertDispatched('success', 'Metrics disabled. Sentinel stopped, as Sentinel is off on this build server.');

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
        ->assertDispatched('error', 'Sentinel is off on this build server.');

    StartSentinel::assertNotPushed();
});

it('refuses a Svelte Sentinel restart after the server changes to builds only', function () {
    $this->team->update(['show_boarding' => false]);
    $this->server->settings()->update(['server_role' => 'build', 'is_build_server' => true]);
    Server::flushIdentityMap();

    $this->actingAs($this->user)->postJson(route('server.sentinel.command', ['server_uuid' => $this->server->uuid]), ['command' => 'restart'])
        ->assertOk()
        ->assertJsonPath('restarting', false)
        ->assertJsonPath('toasts', [['error', null, 'Sentinel is off on this build server.']]);

    StartSentinel::assertNotPushed();
});

it('does not start sentinel from the sentinel page of a build server', function () {
    $this->server->settings->forceFill(['server_role' => 'build', 'is_build_server' => true])->saveQuietly();
    Server::flushIdentityMap();
    $server = Server::findOrFail($this->server->id);

    Livewire::actingAs($this->user)
        ->test(Sentinel::class, ['server' => $server])
        ->call('restartSentinel')
        ->assertDispatched('error', 'Sentinel is off on this build server.')
        ->assertNotDispatched('sentinel-restart-requested');

    StartSentinel::assertNotPushed();
});

function useBuildRole(Server $server, bool $sentinelOn): Server
{
    $server->settings->forceFill([
        'server_role' => 'build',
        'is_build_server' => true,
        'is_build_server_sentinel_enabled' => $sentinelOn,
    ])->saveQuietly();
    Server::flushIdentityMap();

    return Server::findOrFail($server->id);
}

function sentinelApiToken(object $test, array $abilities): string
{
    $token = $test->user->createToken('sentinel-token', $abilities);
    $token->accessToken->forceFill(['team_id' => $test->team->id])->save();

    return $token->plainTextToken;
}

it('keeps sentinel and metrics on when a server with sentinel turned on becomes builds only', function () {
    $this->server->settings->forceFill(['is_build_server_sentinel_enabled' => true])->saveQuietly();
    Server::flushIdentityMap();

    Livewire::actingAs($this->user)
        ->test(Show::class, ['server_uuid' => $this->server->uuid])
        ->set('serverRole', 'build')
        ->call('requestServerRoleChange')
        ->assertNotDispatched('info');

    $settings = $this->server->settings()->firstOrFail();
    expect($settings->server_role->value)->toBe('build')
        ->and($settings->is_metrics_enabled)->toBeTrue()
        ->and($settings->is_sentinel_enabled)->toBeTrue();
    StopSentinel::assertNotPushed();
});

it('turns sentinel on for a build server through the API and then allows metrics', function () {
    useBuildRole($this->server, sentinelOn: false);
    $token = sentinelApiToken($this, ['write', 'deploy']);

    $this->withToken($token)
        ->patchJson("/api/v1/servers/{$this->server->uuid}/sentinel", ['is_build_server_sentinel_enabled' => true])
        ->assertOk()
        ->assertJson(['is_build_server_sentinel_enabled' => true, 'is_sentinel_enabled' => true]);
    StartSentinel::assertPushed(1);

    $this->withToken($token)
        ->patchJson("/api/v1/servers/{$this->server->uuid}/sentinel", ['is_metrics_enabled' => true])
        ->assertOk()
        ->assertJson(['is_metrics_enabled' => true]);
    expect($this->server->settings()->value('is_metrics_enabled'))->toBeTruthy();
});

it('restarts sentinel when metrics change while sentinel starts on a build server', function () {
    // Sentinel is turned on, but StartSentinel has not saved is_sentinel_enabled yet.
    useBuildRole($this->server, sentinelOn: true);
    $this->server->settings()->update(['is_sentinel_enabled' => false, 'is_metrics_enabled' => false]);
    Server::flushIdentityMap();

    $this->withToken(sentinelApiToken($this, ['write', 'deploy']))
        ->patchJson("/api/v1/servers/{$this->server->uuid}/sentinel", ['is_metrics_enabled' => true])
        ->assertOk()
        ->assertJson(['is_metrics_enabled' => true]);
    StartSentinel::assertPushed(1);
});

it('rejects enabling metrics on a build server without sentinel turned on through the API', function () {
    useBuildRole($this->server, sentinelOn: false);
    $this->server->settings->forceFill(['is_metrics_enabled' => false])->saveQuietly();
    Server::flushIdentityMap();

    $this->withToken(sentinelApiToken($this, ['write', 'deploy']))
        ->patchJson("/api/v1/servers/{$this->server->uuid}/sentinel", ['is_metrics_enabled' => true])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('is_metrics_enabled');
    expect((bool) $this->server->settings()->value('is_metrics_enabled'))->toBeFalse();
    StartSentinel::assertNotPushed();
});

it('refuses to turn sentinel on for a build server without the deploy ability', function () {
    useBuildRole($this->server, sentinelOn: false);

    $this->withToken(sentinelApiToken($this, ['write']))
        ->patchJson("/api/v1/servers/{$this->server->uuid}/sentinel", ['is_build_server_sentinel_enabled' => true])
        ->assertForbidden();
    expect($this->server->settings()->value('is_build_server_sentinel_enabled'))->toBeFalsy();
});

it('stops sentinel and turns metrics off when sentinel is turned off on a build server', function () {
    $server = useBuildRole($this->server, sentinelOn: true);

    Livewire::actingAs($this->user)
        ->test(Sentinel::class, ['server' => $server])
        ->call('toggleBuildServerSentinel')
        ->assertDispatched('success', 'Sentinel turned off. Stopping Sentinel.');

    $settings = $this->server->settings()->firstOrFail();
    expect($settings->is_build_server_sentinel_enabled)->toBeFalse()
        ->and($settings->is_metrics_enabled)->toBeFalse()
        ->and($settings->is_sentinel_enabled)->toBeFalse();
    StopSentinel::assertPushed(1);
});

it('does not turn metrics and debug logging back on when sentinel is turned off and on again on a build server', function () {
    $this->server->settings->forceFill(['is_sentinel_debug_enabled' => true])->saveQuietly();
    $server = useBuildRole($this->server, sentinelOn: true);

    Livewire::actingAs($this->user)
        ->test(Sentinel::class, ['server' => $server])
        ->call('toggleBuildServerSentinel')
        ->call('toggleBuildServerSentinel')
        ->call('submit');

    $settings = $this->server->settings()->firstOrFail();
    expect($settings->is_build_server_sentinel_enabled)->toBeTrue()
        ->and($settings->is_metrics_enabled)->toBeFalse()
        ->and($settings->is_sentinel_debug_enabled)->toBeFalse();
});

it('stops sentinel when a build server that was unusable while sentinel was turned off is usable again', function () {
    $server = useBuildRole($this->server, sentinelOn: true);
    $server->settings->forceFill(['is_usable' => false, 'is_reachable' => false])->saveQuietly();
    Server::flushIdentityMap();
    $server = Server::findOrFail($server->id);

    Livewire::actingAs($this->user)
        ->test(Sentinel::class, ['server' => $server])
        ->call('toggleBuildServerSentinel');
    expect($this->server->settings()->value('is_sentinel_enabled'))->toBeFalsy();
    StopSentinel::assertNotPushed();

    // ServerConnectionCheckJob saves this when SSH and Docker work again.
    $this->server->settings()->firstOrFail()->update(['is_reachable' => true, 'is_usable' => true]);

    StopSentinel::assertPushed(1);
});

it('does not stop sentinel when a build server with sentinel turned on is usable again', function () {
    $server = useBuildRole($this->server, sentinelOn: true);
    $server->settings->forceFill(['is_usable' => false])->saveQuietly();

    $server->settings()->firstOrFail()->update(['is_usable' => true]);

    StopSentinel::assertNotPushed();
});

it('starts the sentinel container on a build server only when sentinel is turned on', function (bool $sentinelOn) {
    config(['constants.ssh.mux_enabled' => false]);
    $batches = [];
    Process::fake(function (PendingProcess $process) use (&$batches) {
        $batches[] = (string) $process->input;

        return Process::result(output: '');
    });
    $this->server->forceFill(['private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id])->saveQuietly();
    $this->server->settings->forceFill(['sentinel_custom_url' => 'https://coolify.example.com'])->saveQuietly();
    $server = useBuildRole($this->server, sentinelOn: $sentinelOn);

    StartSentinel::run($server, latestVersion: '1.0.1');

    $startsContainer = collect($batches)->contains(fn (string $batch): bool => str_contains($batch, 'docker run -d --env-file /data/coolify/sentinel.env --name coolify-sentinel'));
    expect($startsContainer)->toBe($sentinelOn);
})->with([
    'sentinel on' => [true],
    'sentinel off' => [false],
]);

it('lets an owner enable and disable Sentinel on the Svelte build server page', function () {
    $this->team->update(['show_boarding' => false]);
    $server = useBuildRole($this->server, false);
    $this->actingAs($this->user);
    $url = route('server.sentinel.command', ['server_uuid' => $server->uuid]);

    $this->postJson($url, ['command' => 'toggle-build-server'])->assertOk()->assertJsonPath('restarting', true);
    expect($server->fresh()->isSentinelEnabled())->toBeTrue();

    $this->postJson($url, ['command' => 'toggle-build-server'])->assertOk()->assertJsonPath('restarting', false);
    expect($server->fresh()->isSentinelEnabled())->toBeFalse()
        ->and($server->fresh()->settings->is_metrics_enabled)->toBeFalse();
});

it('keeps build server Sentinel off when a member requests it in Svelte', function () {
    $this->team->update(['show_boarding' => false]);
    $this->team->members()->updateExistingPivot($this->user->id, ['role' => 'member']);
    $server = useBuildRole($this->server, false);
    $this->actingAs($this->user)->postJson(route('server.sentinel.command', ['server_uuid' => $server->uuid]), [
        'command' => 'toggle-build-server',
    ])->assertForbidden();

    expect($server->fresh()->isSentinelEnabled())->toBeFalse();
    StartSentinel::assertNotPushed();
});
