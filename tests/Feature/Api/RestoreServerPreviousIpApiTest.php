<?php

use App\Actions\Server\ValidateServer;
use App\Models\InstanceSettings;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Illuminate\Testing\TestResponse;

uses(RefreshDatabase::class);

beforeEach(function () {
    Queue::fake();
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create([
        'id' => 0,
        'is_api_enabled' => true,
        'is_mcp_server_enabled' => true,
    ]));
    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);
    $this->token = $this->user->createToken('write', ['read', 'write'])->plainTextToken;
    $this->server = createServerWithReplacedIp($this->team, '203.0.113.10');
});

function createServerWithReplacedIp(Team $team, string $previousIp): Server
{
    $server = Server::factory()->create(['team_id' => $team->id, 'ip' => $previousIp]);
    $server->update(['ip' => Server::PLACEHOLDER_IP]);

    return $server->refresh();
}

function restorePreviousIpThroughMcp(string $token, Server $server): TestResponse
{
    return test()->withToken($token)->postJson('/mcp', [
        'jsonrpc' => '2.0',
        'id' => 1,
        'method' => 'tools/call',
        'params' => ['name' => 'manage_server', 'arguments' => ['action' => 'restore_previous_ip', 'uuid' => $server->uuid]],
    ]);
}

it('restores the previous IP and starts a validation', function () {
    $this->withToken($this->token)
        ->postJson("/api/v1/servers/{$this->server->uuid}/previous-ip/restore")
        ->assertOk()
        ->assertExactJson(['message' => 'Previous IP address restored. Validation started.']);

    expect((string) $this->server->fresh()->ip)->toBe('203.0.113.10');
    ValidateServer::assertPushed(1);
});

it('refuses to restore when the server cannot get its previous IP back', function (Closure $change, string $expectedIp) {
    $change($this->server);

    $this->withToken($this->token)
        ->postJson("/api/v1/servers/{$this->server->uuid}/previous-ip/restore")
        ->assertUnprocessable()
        ->assertExactJson(['message' => 'The previous IP address cannot be restored. Set the IP address manually.']);

    expect((string) $this->server->fresh()->ip)->toBe($expectedIp);
    ValidateServer::assertNotPushed();
})->with([
    'the current IP is real' => [fn (Server $server) => $server->update(['ip' => '198.51.100.20']), '198.51.100.20'],
    'another server uses the previous IP' => [fn (Server $server) => Server::factory()->create([
        'team_id' => Team::factory()->create()->id, 'ip' => '203.0.113.10', 'port' => $server->port,
    ]), Server::PLACEHOLDER_IP],
]);

it('keeps the placeholder when the validation limit of Cloud is reached', function () {
    config(['constants.coolify.self_hosted' => false]);
    InstanceSettings::query()->findOrFail(0)->forceFill(['server_validation_max_failures_per_ip' => 1])->save();
    Server::throttleValidation($this->team->id, '203.0.113.10');

    $response = $this->withToken($this->token)->postJson("/api/v1/servers/{$this->server->uuid}/previous-ip/restore");

    $response->assertTooManyRequests();
    expect((string) $this->server->fresh()->ip)->toBe(Server::PLACEHOLDER_IP);
    ValidateServer::assertNotPushed();
});

it('restores the previous IP through MCP', function () {
    $response = restorePreviousIpThroughMcp($this->token, $this->server);

    expect($response->json('result.isError') ?? false)->toBeFalse($response->getContent())
        ->and((string) $this->server->fresh()->ip)->toBe('203.0.113.10');
    ValidateServer::assertPushed(1);
});

it('does not restore a server of another team through MCP', function () {
    $otherServer = createServerWithReplacedIp(Team::factory()->create(), '203.0.113.11');

    $response = restorePreviousIpThroughMcp($this->token, $otherServer);

    expect($response->json('result.isError'))->toBeTrue()
        ->and((string) $otherServer->fresh()->ip)->toBe(Server::PLACEHOLDER_IP);
    ValidateServer::assertNotPushed();
});
