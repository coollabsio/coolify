<?php

use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Once;

uses(RefreshDatabase::class);

beforeEach(function () {
    config(['cache.default' => 'array', 'app.maintenance.store' => 'array']);
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true, 'is_mcp_server_enabled' => true]);
    Once::flush();

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);
});

function mcpRateLimitListTools(string $token)
{
    return test()->withHeaders([
        'Accept' => 'application/json, text/event-stream',
        'Authorization' => 'Bearer '.$token,
    ])->postJson('/mcp', ['jsonrpc' => '2.0', 'id' => 1, 'method' => 'tools/list']);
}

test('mcp requests count toward the api rate limit of the token owner', function () {
    config(['api.rate_limit' => 2]);
    $token = $this->user->createToken('mcp', ['read'])->plainTextToken;

    mcpRateLimitListTools($token)->assertOk();
    mcpRateLimitListTools($token)->assertOk();
    mcpRateLimitListTools($token)->assertTooManyRequests();
});

test('mcp requests with an invalid token are blocked after the failed request limit', function () {
    config(['api.failed_request_rate_limit' => 2]);

    mcpRateLimitListTools('invalid-mcp-token')->assertUnauthorized();
    mcpRateLimitListTools('invalid-mcp-token')->assertUnauthorized();
    mcpRateLimitListTools('invalid-mcp-token')->assertTooManyRequests();
});

test('an mcp tool call that runs a rest api route counts once toward the api rate limit', function () {
    config(['api.rate_limit' => 2]);
    $token = $this->user->createToken('mcp', ['read'])->plainTextToken;

    foreach ([1, 2] as $id) {
        $response = test()->withHeaders([
            'Accept' => 'application/json, text/event-stream',
            'Authorization' => 'Bearer '.$token,
        ])->postJson('/mcp', [
            'jsonrpc' => '2.0',
            'id' => $id,
            'method' => 'tools/call',
            'params' => ['name' => 'manage_proxy', 'arguments' => ['action' => 'get', 'uuid' => 'missing-server']],
        ])->assertOk();

        expect($response->getContent())->not->toContain('Too Many Attempts');
    }
});
