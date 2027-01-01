<?php

use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Sleep;
use Illuminate\Support\Str;

uses(RefreshDatabase::class);

beforeEach(function () {
    config([
        'cache.default' => 'array',
        'constants.ssh.mux_enabled' => false,
        'constants.ssh.max_retries' => 1,
    ]);
    Queue::fake();
    Sleep::fake();
    Storage::fake('ssh-keys');
    Storage::fake('ssh-mux');
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);

    $this->server = Server::factory()->create([
        'team_id' => $this->team->id,
        'name' => 'web-1',
        'ip' => '203.0.113.10',
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $this->server->forceFill(['ip_previous' => '198.51.100.5'])->save();
    $this->server->settings->update(['is_cloudflare_tunnel' => true]);

    $plainTextToken = Str::random(40);
    $this->token = $this->user->tokens()->create([
        'name' => 'cloudflare-tunnel-disable-test',
        'token' => hash('sha256', $plainTextToken),
        'abilities' => ['write', 'deploy'],
        'team_id' => $this->team->id,
    ])->getKey().'|'.$plainTextToken;
});

function cloudflareTunnelDisableHeaders(): array
{
    return [
        'Authorization' => 'Bearer '.test()->token,
        'Content-Type' => 'application/json',
        'Accept' => 'application/json',
    ];
}

function cloudflareTunnelDisableWarning(): string
{
    return 'The server web-1 did not respond. The cloudflared container (coolify-cloudflared) may still run there. Remove it with: docker rm -f coolify-cloudflared';
}

test('disabling a tunnel that Coolify did not create warns when the server does not respond', function () {
    Http::fake();
    Process::fake(['*' => Process::result(errorOutput: 'ssh: connect to host 203.0.113.10 port 22: Connection refused', exitCode: 255)]);

    $this->withHeaders(cloudflareTunnelDisableHeaders())
        ->postJson("/api/v1/servers/{$this->server->uuid}/cloudflare-tunnel/disable")
        ->assertOk()
        ->assertJsonPath('is_cloudflare_tunnel', false)
        ->assertJsonPath('warnings', [cloudflareTunnelDisableWarning()]);

    expect((bool) $this->server->settings->fresh()->is_cloudflare_tunnel)->toBeFalse();
    Http::assertNothingSent();
});

test('disabling a tunnel that Coolify did not create has no warning when the server responds', function () {
    Http::fake();
    Process::fake(['*' => Process::result(output: '')]);

    $this->withHeaders(cloudflareTunnelDisableHeaders())
        ->postJson("/api/v1/servers/{$this->server->uuid}/cloudflare-tunnel/disable")
        ->assertOk()
        ->assertJsonPath('is_cloudflare_tunnel', false)
        ->assertJsonPath('warnings', []);

    expect((bool) $this->server->settings->fresh()->is_cloudflare_tunnel)->toBeFalse();
    Http::assertNothingSent();
});

test('disabling a managed tunnel warns when the server does not respond', function () {
    $token = IntegrationToken::factory()->for($this->team)->create([
        'name' => 'Cloudflare tunnel', 'token' => 'cf-api-secret', 'capabilities' => ['dns', 'tunnel'],
    ]);
    $this->server->settings->update([
        'cloudflare_tunnel_id' => 'tun-1',
        'cloudflare_tunnel_account_id' => 'acc-1',
        'cloudflare_tunnel_integration_token_id' => $token->id,
    ]);
    Http::fake(['*' => Http::response(['success' => true, 'result' => null])]);
    Process::fake(['*' => Process::result(errorOutput: 'ssh: connect to host 203.0.113.10 port 22: Connection refused', exitCode: 255)]);

    $this->withHeaders(cloudflareTunnelDisableHeaders())
        ->postJson("/api/v1/servers/{$this->server->uuid}/cloudflare-tunnel/disable")
        ->assertOk()
        ->assertJsonPath('is_cloudflare_tunnel', false)
        ->assertJsonPath('warnings', [cloudflareTunnelDisableWarning()]);

    $this->postJson("/api/v1/servers/{$this->server->uuid}/cloudflare-tunnel/disable")
        ->assertOk()
        ->assertJsonPath('warnings', [cloudflareTunnelDisableWarning()]);

    expect((bool) $this->server->settings->fresh()->is_cloudflare_tunnel)->toBeFalse()
        ->and($this->server->settings->fresh()->cloudflare_tunnel_id)->toBeNull();
});

test('disabling a managed tunnel has no warning when the server responds', function () {
    $token = IntegrationToken::factory()->for($this->team)->create([
        'name' => 'Cloudflare tunnel', 'token' => 'cf-api-secret', 'capabilities' => ['dns', 'tunnel'],
    ]);
    $this->server->settings->update([
        'cloudflare_tunnel_id' => 'tun-1',
        'cloudflare_tunnel_account_id' => 'acc-1',
        'cloudflare_tunnel_integration_token_id' => $token->id,
    ]);
    Http::fake(['*' => Http::response(['success' => true, 'result' => null])]);
    Process::fake(['*' => Process::result(output: '')]);

    $this->withHeaders(cloudflareTunnelDisableHeaders())
        ->postJson("/api/v1/servers/{$this->server->uuid}/cloudflare-tunnel/disable")
        ->assertOk()
        ->assertJsonPath('is_cloudflare_tunnel', false)
        ->assertJsonPath('warnings', []);

    expect($this->server->settings->fresh()->cloudflare_tunnel_id)->toBeNull();
});

test('both disable endpoints retry failed connector removal until SSH succeeds', function () {
    $url = "/api/v1/servers/{$this->server->uuid}/cloudflare-tunnel";
    $this->withHeaders(cloudflareTunnelDisableHeaders());
    $failure = Process::result(errorOutput: 'Permission denied (publickey).', exitCode: 255);
    Process::fake(['*' => $failure]);

    $this->postJson("$url/disable")->assertOk()
        ->assertJsonPath('is_cloudflare_tunnel', false)
        ->assertJsonPath('warnings', [cloudflareTunnelDisableWarning()]);
    $this->patchJson($url, ['is_cloudflare_tunnel' => false])->assertOk()
        ->assertJsonPath('warnings', [cloudflareTunnelDisableWarning()]);

    Process::fake(['*' => Process::result(output: '')]);
    $this->postJson("$url/disable")->assertOk()->assertJsonPath('warnings', []);

    Process::fake(['*' => $failure]);
    $this->postJson("$url/disable")->assertOk()->assertJsonPath('warnings', []);
    Process::assertRanTimes(fn ($process) => str_contains(remoteProcessScript($process), 'docker rm -f coolify-cloudflared'), 3);
    expect($this->server->fresh()->ip)->toBe('198.51.100.5');
});
