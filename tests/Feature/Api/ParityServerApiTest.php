<?php

use App\Actions\Server\DeleteServer;
use App\Models\AuditEvent;
use App\Models\CloudProviderToken;
use App\Models\DnsProviderZone;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\ManagedDnsRecord;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\Client\Request;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Sleep;

uses(RefreshDatabase::class);

beforeEach(function () {
    config([
        'cache.default' => 'array',
        'cache.stores.redis.driver' => 'array',
        'app.maintenance.store' => 'array',
        'constants.ssh.mux_enabled' => false,
    ]);
    Server::flushIdentityMap();
    Queue::fake();
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);

    $this->privateKey = PrivateKey::factory()->create(['team_id' => $this->team->id]);
    $this->server = Server::factory()->create([
        'team_id' => $this->team->id,
        'name' => 'par-d-server',
        'ip' => '10.255.255.10',
        'port' => 22,
        'user' => 'root',
        'private_key_id' => $this->privateKey->id,
    ]);
    $this->server->settings->forceFill([
        'is_sentinel_enabled' => true,
        'is_metrics_enabled' => false,
    ])->saveQuietly();

    $token = $this->user->createToken('par-d-token', ['write', 'deploy', 'delete']);
    $token->accessToken->forceFill(['team_id' => $this->team->id])->save();
    $this->token = $token->plainTextToken;
});

afterEach(function () {
    Server::flushIdentityMap();
});

function parDApiHeaders(): array
{
    return [
        'Authorization' => 'Bearer '.test()->token,
        'Content-Type' => 'application/json',
        'Accept' => 'application/json',
    ];
}

test('disabling a Cloudflare Tunnel needs the deploy permission', function (string $method, string $path, array $body) {
    Process::fake();
    $this->server->settings->update(['is_cloudflare_tunnel' => true]);
    $token = $this->user->createToken('write-only', ['write']);
    $token->accessToken->forceFill(['team_id' => $this->team->id])->save();

    $this->withToken($token->plainTextToken)
        ->json($method, "/api/v1/servers/{$this->server->uuid}{$path}", $body)
        ->assertForbidden();

    expect((bool) $this->server->settings()->value('is_cloudflare_tunnel'))->toBeTrue();
    Process::assertNothingRan();
})->with([
    'disable action' => ['POST', '/cloudflare-tunnel/disable', []],
    'update to false' => ['PATCH', '/cloudflare-tunnel', ['is_cloudflare_tunnel' => false]],
]);

describe('server settings validation parity', function () {
    test('PATCH server rejects a null or empty ip and keeps the stored ip', function (array $body) {
        $this->withHeaders(parDApiHeaders())
            ->patchJson("/api/v1/servers/{$this->server->uuid}", $body)
            ->assertUnprocessable()
            ->assertJsonValidationErrors('ip');

        expect($this->server->fresh()->ip)->toBe('10.255.255.10');
    })->with([
        'null ip' => [['ip' => null]],
        'empty ip' => [['ip' => '']],
    ]);

    test('PATCH server rejects a null ip on a transferred server', function () {
        $this->server->forceFill(['server_metadata' => ['transfer' => ['status' => 'transferred']]])->saveQuietly();

        $this->withHeaders(parDApiHeaders())
            ->patchJson("/api/v1/servers/{$this->server->uuid}", ['ip' => null])
            ->assertUnprocessable()
            ->assertJsonValidationErrors('ip');

        expect($this->server->fresh()->ip)->toBe('10.255.255.10');
    });

    test('PATCH server rejects a null or empty port and keeps the stored port', function (array $body) {
        $this->withHeaders(parDApiHeaders())
            ->patchJson("/api/v1/servers/{$this->server->uuid}", $body)
            ->assertUnprocessable()
            ->assertJsonValidationErrors('port');

        expect($this->server->fresh()->port)->toBe(22);
    })->with([
        'null port' => [['port' => null]],
        'empty port' => [['port' => '']],
    ]);

    test('PATCH server rejects a null or empty user and keeps the stored user', function (array $body) {
        $this->withHeaders(parDApiHeaders())
            ->patchJson("/api/v1/servers/{$this->server->uuid}", $body)
            ->assertUnprocessable()
            ->assertJsonValidationErrors('user');

        expect($this->server->fresh()->user)->toBe('root');
    })->with([
        'null user' => [['user' => null]],
        'empty user' => [['user' => '']],
    ]);

    test('PATCH server still accepts a valid address and port', function () {
        $this->withHeaders(parDApiHeaders())
            ->patchJson("/api/v1/servers/{$this->server->uuid}", ['ip' => '10.255.255.11', 'port' => 2222])
            ->assertCreated();

        $server = $this->server->fresh();
        expect($server->ip)->toBe('10.255.255.11')
            ->and($server->port)->toBe(2222);
    });
});

describe('Cloudflare Tunnel API cleanup parity', function () {
    beforeEach(function () {
        Process::fake();
        Sleep::fake();
        Storage::fake('ssh-keys');
        Storage::fake('ssh-mux');

        $this->cloudflareToken = IntegrationToken::factory()->for($this->team)->create([
            'name' => 'par-d Cloudflare tunnel',
            'token' => 'par-d-cf-api-secret',
            'capabilities' => ['dns', 'tunnel'],
        ]);
        DnsProviderZone::factory()->for($this->cloudflareToken)->create([
            'provider_zone_id' => 'zone-1',
            'name' => 'example.com',
            'account_id' => 'acc-1',
        ]);
        $this->dnsRecord = ManagedDnsRecord::factory()->create([
            'team_id' => $this->team->id,
            'integration_token_id' => $this->cloudflareToken->id,
            'dns_provider_zone_id' => DnsProviderZone::query()->sole()->id,
            'provider_record_id' => 'rec-1',
            'type' => 'CNAME',
            'name' => 'ssh.example.com',
            'content' => 'tun-1.cfargotunnel.com',
            'owned' => true,
        ]);
        $this->dnsRecord->addReference($this->server);

        $this->server->forceFill([
            'ip' => 'ssh.example.com',
            'ip_previous' => '203.0.113.20',
        ])->saveQuietly();
        $this->server->settings->forceFill([
            'is_cloudflare_tunnel' => true,
            'cloudflare_tunnel_id' => 'tun-1',
            'cloudflare_tunnel_account_id' => 'acc-1',
            'cloudflare_tunnel_integration_token_id' => $this->cloudflareToken->id,
        ])->saveQuietly();

        $record = $this->dnsRecord;
        Http::fake(function (Request $request) use ($record) {
            $path = parse_url($request->url(), PHP_URL_PATH);

            return match (true) {
                $request->method() === 'DELETE' && str_ends_with($path, '/accounts/acc-1/cfd_tunnel/tun-1/connections') => Http::response(['success' => true, 'result' => null]),
                $request->method() === 'DELETE' && str_ends_with($path, '/accounts/acc-1/cfd_tunnel/tun-1') => Http::response(['success' => true, 'result' => ['id' => 'tun-1']]),
                $request->method() === 'GET' && str_ends_with($path, '/zones/zone-1/dns_records/rec-1') => Http::response(['success' => true, 'result' => [
                    'id' => 'rec-1',
                    'type' => 'CNAME',
                    'name' => 'ssh.example.com',
                    'content' => 'tun-1.cfargotunnel.com',
                    'comment' => $record->ownershipComment(),
                ]]),
                $request->method() === 'DELETE' && str_ends_with($path, '/zones/zone-1/dns_records/rec-1') => Http::response(['success' => true, 'result' => ['id' => 'rec-1']]),
                default => throw new RuntimeException("Unexpected Cloudflare request: {$request->method()} {$path}"),
            };
        });
    });

    test('POST disable and PATCH false remove the connector, DNS record, and tunnel, clear the tunnel ID, and restore the IP', function (string $method, string $uri, array $body) {
        $response = $method === 'POST'
            ? $this->withHeaders(parDApiHeaders())->postJson("/api/v1/servers/{$this->server->uuid}{$uri}")
            : $this->withHeaders(parDApiHeaders())->patchJson("/api/v1/servers/{$this->server->uuid}{$uri}", $body);

        $response->assertOk()
            ->assertJsonPath('is_cloudflare_tunnel', false)
            ->assertJsonPath('ip', '203.0.113.20');
        $response->assertJsonStructure($method === 'POST'
            ? ['message', 'is_cloudflare_tunnel', 'ip', 'ip_previous']
            : ['is_cloudflare_tunnel', 'ip', 'ip_previous']);

        Process::assertRan(fn ($process) => str_contains(remoteProcessScript($process), "sh -c 'nohup setsid sh -c \"sleep 2; docker rm -f coolify-cloudflared\" > /dev/null 2>&1 < /dev/null &'"));
        Http::assertSent(fn (Request $request) => $request->method() === 'DELETE' && str_ends_with($request->url(), '/accounts/acc-1/cfd_tunnel/tun-1'));
        Http::assertSent(fn (Request $request) => $request->method() === 'DELETE' && str_ends_with($request->url(), '/zones/zone-1/dns_records/rec-1'));

        $settings = $this->server->fresh()->settings;
        expect((bool) $settings->is_cloudflare_tunnel)->toBeFalse()
            ->and($settings->cloudflare_tunnel_id)->toBeNull()
            ->and($settings->cloudflare_tunnel_account_id)->toBeNull()
            ->and($settings->cloudflare_tunnel_integration_token_id)->toBeNull()
            ->and(ManagedDnsRecord::query()->count())->toBe(0);
    })->with([
        'POST disable endpoint' => ['POST', '/cloudflare-tunnel/disable', []],
        'PATCH is_cloudflare_tunnel false' => ['PATCH', '/cloudflare-tunnel', ['is_cloudflare_tunnel' => false]],
    ]);

    test('disabling twice changes nothing the second time', function (string $method, string $uri, array $body) {
        $url = "/api/v1/servers/{$this->server->uuid}{$uri}";
        $this->withHeaders(parDApiHeaders())->json($method, $url, $body)->assertOk();
        $commands = 0;
        Process::fake(function () use (&$commands) {
            $commands++;

            return Process::result();
        });

        $this->withHeaders(parDApiHeaders())->json($method, $url, $body)
            ->assertOk()
            ->assertJsonPath('ip', '203.0.113.20')
            ->assertJsonPath('warnings', []);

        expect($this->server->fresh()->ip)->toBe('203.0.113.20')->and($commands)->toBe(0);
    })->with([
        'POST disable endpoint' => ['POST', '/cloudflare-tunnel/disable', []],
        'PATCH is_cloudflare_tunnel false' => ['PATCH', '/cloudflare-tunnel', ['is_cloudflare_tunnel' => false]],
    ]);

    test('disabling returns the parts that stay at Cloudflare and writes one audit event', function (string $method, string $uri, array $body) {
        $this->cloudflareToken->delete();
        AuditEvent::query()->delete();

        $warnings = $this->withHeaders(parDApiHeaders())
            ->json($method, "/api/v1/servers/{$this->server->uuid}{$uri}", $body)
            ->assertOk()
            ->json('warnings');

        expect(implode("\n", $warnings))->toContain('The Cloudflare token of the tunnel no longer exists. Delete the tunnel')
            ->not->toContain('<')
            ->and(AuditEvent::query()->where('event', 'like', '%cloudflare_tunnel%')->pluck('event')->all())->toBe(['api.server.cloudflare_tunnel.disabled']);
    })->with([
        'POST disable endpoint' => ['POST', '/cloudflare-tunnel/disable', []],
        'PATCH is_cloudflare_tunnel false' => ['PATCH', '/cloudflare-tunnel', ['is_cloudflare_tunnel' => false]],
    ]);

    test('enabling is refused for a transferred server', function (string $method, string $uri, array $body) {
        $this->server->settings->forceFill(['is_cloudflare_tunnel' => false])->saveQuietly();
        $this->server->forceFill(['server_metadata' => ['transfer' => ['status' => 'transferred']]])->saveQuietly();

        $this->withHeaders(parDApiHeaders())
            ->json($method, "/api/v1/servers/{$this->server->uuid}{$uri}", $body)
            ->assertUnprocessable();

        expect((bool) $this->server->settings()->value('is_cloudflare_tunnel'))->toBeFalse();
    })->with([
        'POST enable endpoint' => ['POST', '/cloudflare-tunnel/enable', []],
        'PATCH is_cloudflare_tunnel true' => ['PATCH', '/cloudflare-tunnel', ['is_cloudflare_tunnel' => true]],
    ]);

    test('POST disable and PATCH false refuse a transferred server and keep the tunnel', function (string $method, string $uri, array $body) {
        $this->server->forceFill(['server_metadata' => ['transfer' => ['status' => 'transferred']]])->saveQuietly();

        $response = $method === 'POST'
            ? $this->withHeaders(parDApiHeaders())->postJson("/api/v1/servers/{$this->server->uuid}{$uri}")
            : $this->withHeaders(parDApiHeaders())->patchJson("/api/v1/servers/{$this->server->uuid}{$uri}", $body);

        $response->assertStatus(422)
            ->assertJson(['message' => 'This server is managed by another Coolify instance.']);

        $settings = $this->server->fresh()->settings;
        expect((bool) $settings->is_cloudflare_tunnel)->toBeTrue()
            ->and($settings->cloudflare_tunnel_id)->toBe('tun-1')
            ->and($this->server->fresh()->ip)->toBe('ssh.example.com');

        Http::assertNothingSent();
        Process::assertNothingRan();
    })->with([
        'POST disable endpoint' => ['POST', '/cloudflare-tunnel/disable', []],
        'PATCH is_cloudflare_tunnel false' => ['PATCH', '/cloudflare-tunnel', ['is_cloudflare_tunnel' => false]],
    ]);
});

describe('server deletion provider parity', function () {
    test('DELETE server with delete_from_provider supports Hostinger', function () {
        CloudProviderToken::factory()->create(['team_id' => $this->team->id, 'provider' => 'hostinger']);
        $this->server->forceFill(['hostinger_virtual_machine_id' => 17923])->saveQuietly();

        $this->withHeaders(parDApiHeaders())
            ->deleteJson("/api/v1/servers/{$this->server->uuid}?delete_from_provider=true")
            ->assertOk()
            ->assertJson(['message' => 'Server deleted.']);

        DeleteServer::assertPushed(fn ($action, array $params) => $params[0] === $this->server->id
            && $params[9] === true
            && $params[10] === 17923);
    });

    test('DELETE server with delete_from_provider keeps a Hostinger server when the team has no Hostinger token', function () {
        $this->server->forceFill(['hostinger_virtual_machine_id' => 17923])->saveQuietly();

        $this->withHeaders(parDApiHeaders())
            ->deleteJson("/api/v1/servers/{$this->server->uuid}?delete_from_provider=true")
            ->assertStatus(422)
            ->assertJson(['message' => 'No hostinger token found for this team. Add one before deleting the server from the cloud provider.']);

        expect(Server::find($this->server->id))->not->toBeNull();
        DeleteServer::assertNotPushed();
    });
});

describe('Sentinel metrics API parity', function () {
    test('PATCH sentinel rejects enabling metrics on a Swarm server', function () {
        $this->server->settings->forceFill([
            'is_swarm_manager' => true,
            'is_sentinel_enabled' => false,
            'is_metrics_enabled' => false,
        ])->saveQuietly();

        $this->withHeaders(parDApiHeaders())
            ->patchJson("/api/v1/servers/{$this->server->uuid}/sentinel", ['is_metrics_enabled' => true])
            ->assertUnprocessable()
            ->assertJsonValidationErrors('is_metrics_enabled');

        expect((bool) $this->server->fresh()->settings->is_metrics_enabled)->toBeFalse();
    });

    test('PATCH sentinel rejects enabling metrics on a build server when Sentinel is off', function () {
        $this->server->settings->forceFill([
            'server_role' => 'build',
            'is_build_server' => true,
            'is_build_server_sentinel_enabled' => false,
            'is_sentinel_enabled' => false,
            'is_metrics_enabled' => false,
        ])->saveQuietly();

        $this->withHeaders(parDApiHeaders())
            ->patchJson("/api/v1/servers/{$this->server->uuid}/sentinel", ['is_metrics_enabled' => true])
            ->assertUnprocessable()
            ->assertJsonValidationErrors('is_metrics_enabled');

        expect((bool) $this->server->fresh()->settings->is_metrics_enabled)->toBeFalse();
    });

    test('PATCH sentinel still enables metrics on a regular server', function () {
        $this->withHeaders(parDApiHeaders())
            ->patchJson("/api/v1/servers/{$this->server->uuid}/sentinel", ['is_metrics_enabled' => true])
            ->assertOk()
            ->assertJsonPath('is_metrics_enabled', true);

        expect((bool) $this->server->fresh()->settings->is_metrics_enabled)->toBeTrue();
    });
});
