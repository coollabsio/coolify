<?php

use App\Models\AuditEvent;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Once;

uses(RefreshDatabase::class);

beforeEach(function () {
    config()->set('app.maintenance.store', 'array');
    InstanceSettings::query()->where('id', 0)->delete();
    InstanceSettings::query()->delete();
    $settings = new InstanceSettings(['is_mcp_server_enabled' => true]);
    $settings->id = 0;
    $settings->save();

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);
});

function mcpPost(array $payload, ?string $token = null)
{
    $headers = [
        'Content-Type' => 'application/json',
        'Accept' => 'application/json, text/event-stream',
    ];
    if ($token) {
        $headers['Authorization'] = 'Bearer '.$token;
    }

    return test()->withHeaders($headers)->postJson('/mcp', $payload);
}

function mcpListTools(string $token)
{
    return mcpPost([
        'jsonrpc' => '2.0',
        'id' => 1,
        'method' => 'tools/list',
        'params' => (object) [],
    ], $token);
}

function mcpCallTool(string $token, string $name, array $arguments = [])
{
    return mcpPost([
        'jsonrpc' => '2.0',
        'id' => 1,
        'method' => 'tools/call',
        'params' => [
            'name' => $name,
            'arguments' => (object) $arguments,
        ],
    ], $token);
}

function mcpToolJson($response): array
{
    return json_decode($response->json('result.content.0.text'), true);
}

function expectMcpAuditLog(array $expected): void
{
    $auditChannel = Mockery::mock();

    Log::shouldReceive('channel')
        ->with('audit')
        ->once()
        ->andReturn($auditChannel);

    $auditChannel
        ->shouldReceive('info')
        ->once()
        ->with('mcp.tool.called', Mockery::on(fn (array $context) => collect($expected)->every(
            fn ($value, $key) => data_get($context, $key) === $value,
        )));
}

test('MCP endpoint returns 404 when the instance setting is disabled', function () {
    InstanceSettings::query()->where('id', 0)->update(['is_mcp_server_enabled' => false]);
    Once::flush();

    $response = mcpPost(['jsonrpc' => '2.0', 'id' => 1, 'method' => 'tools/list']);
    $response->assertStatus(404);
});

test('MCP endpoint returns 403 when the token team has MCP disabled', function () {
    $this->team->update(['is_mcp_server_enabled' => false]);
    $token = $this->user->createToken('mcp-read', ['read'])->plainTextToken;

    $response = mcpListTools($token);

    $response->assertForbidden();
    $response->assertJson(['message' => 'MCP server is disabled for this team.']);
});

test('MCP endpoint is enabled for teams by default', function () {
    $defaultTeam = Team::factory()->create();
    $this->user->teams()->attach($defaultTeam->id, ['role' => 'owner']);
    session(['currentTeam' => $defaultTeam]);
    $token = $this->user->createToken('mcp-read', ['read'])->plainTextToken;

    $response = mcpListTools($token);

    $response->assertOk();
});

test('MCP endpoint rejects unauthenticated requests', function () {
    $response = mcpPost(['jsonrpc' => '2.0', 'id' => 1, 'method' => 'tools/list']);
    $response->assertStatus(401);
});

test('MCP endpoint works when the REST API is disabled', function () {
    InstanceSettings::query()->where('id', 0)->update(['is_api_enabled' => false]);
    Once::flush();
    $token = $this->user->createToken('mcp-read', ['read'])->plainTextToken;

    mcpListTools($token)->assertOk();
});

test('MCP endpoint rejects a token from an IP outside the allow-list', function () {
    InstanceSettings::query()->where('id', 0)->update(['allowed_ips' => '192.0.2.10']);
    Once::flush();
    $token = $this->user->createToken('mcp-read', ['read'])->plainTextToken;

    mcpListTools($token)
        ->assertForbidden()
        ->assertJson(['message' => 'You are not allowed to access the API.']);
});

test('MCP endpoint accepts a token from an IP inside the allow-list', function () {
    InstanceSettings::query()->where('id', 0)->update(['is_api_enabled' => false, 'allowed_ips' => '192.0.2.10, 127.0.0.0/8']);
    Once::flush();
    $token = $this->user->createToken('mcp-read', ['read'])->plainTextToken;

    mcpListTools($token)->assertOk();
});

test('MCP endpoint checks the allow-list against the client IP behind Cloudflare', function () {
    InstanceSettings::query()->where('id', 0)->update(['allowed_ips' => '160.79.104.0/21']);
    Once::flush();
    $token = $this->user->createToken('mcp-read', ['read'])->plainTextToken;

    test()->withServerVariables(['REMOTE_ADDR' => '127.0.0.1'])
        ->withHeaders(['X-Forwarded-For' => '172.71.194.182', 'CF-Connecting-IP' => '160.79.104.10']);

    mcpListTools($token)->assertOk();
});

test('MCP endpoint ignores a CF-Connecting-IP header that does not come from Cloudflare', function () {
    InstanceSettings::query()->where('id', 0)->update(['allowed_ips' => '160.79.104.0/21']);
    Once::flush();
    $token = $this->user->createToken('mcp-read', ['read'])->plainTextToken;

    test()->withServerVariables(['REMOTE_ADDR' => '127.0.0.1'])
        ->withHeaders(['X-Forwarded-For' => '198.51.100.7', 'CF-Connecting-IP' => '160.79.104.10']);

    mcpListTools($token)
        ->assertForbidden()
        ->assertJson(['message' => 'You are not allowed to access the API.']);
});

test('MCP endpoint lists tools for an authenticated token', function () {
    $token = $this->user->createToken('mcp-read', ['read'])->plainTextToken;

    $response = mcpListTools($token);
    $response->assertOk();

    $toolNames = collect($response->json('result.tools'))->pluck('name')->all();
    expect(json_encode($response->json('result.tools')))->not->toContain('host_path');
    expect($toolNames)->toContain(
        'get_infrastructure_overview',
        'list_servers',
        'get_server',
        'list_projects',
        'list_applications',
        'get_application',
        'list_databases',
        'get_database',
        'list_services',
        'get_service',
        'get_project',
        'list_deployments',
        'list_env_keys',
    );
    expect($toolNames)->not->toContain(
        'get_resource_status',
        'create_storage',
        'update_storage',
    );
    expect($toolNames)->toContain('coolify_help')
        ->and($toolNames)->not->toContain('control', 'deploy', 'get_logs', 'manage_project');
});

test('MCP tools/list shows write tools only to tokens with the ability', function () {
    $names = fn (array $abilities): array => collect(mcpListTools($this->user->createToken('t', $abilities)->plainTextToken)->assertOk()->json('result.tools'))->pluck('name')->all();

    app('auth')->forgetGuards();
    $read = $names(['read']);
    app('auth')->forgetGuards();
    $deploy = $names(['read', 'deploy']);
    app('auth')->forgetGuards();
    $root = $names(['root']);

    expect($read)->not->toContain('control', 'manage_project', 'create_application', 'get_logs', 'get_env_values')
        ->and($deploy)->toContain('control', 'deploy', 'rollback_application')
        ->and($deploy)->not->toContain('manage_project', 'get_logs')
        ->and($root)->toContain('control', 'manage_project', 'get_logs', 'get_env_values')
        ->and(count($read))->toBeLessThan(count($root));
});

test('MCP grouped tools only list the actions the token can use', function () {
    $token = $this->user->createToken('read', ['read'])->plainTextToken;

    $proxy = collect(mcpListTools($token)->json('result.tools'))->firstWhere('name', 'manage_proxy');

    expect($proxy['inputSchema']['properties']['action']['enum'])->toBe(['get']);
});

test('MCP hidden tools cannot be called', function () {
    $project = Project::create(['name' => 'Mine', 'team_id' => $this->team->id]);
    $token = $this->user->createToken('read', ['read'])->plainTextToken;

    $response = mcpCallTool($token, 'manage_project', ['action' => 'delete', 'uuid' => $project->uuid, 'confirm' => true]);

    expect($response->json('error.message'))->toBe('Tool [manage_project] not found.')
        ->and($project->fresh())->not->toBeNull();
});

test('MCP tools declare read-only and destructive annotations', function () {
    $token = $this->user->createToken('mcp-root', ['root'])->plainTextToken;

    $tools = collect(mcpListTools($token)->assertOk()->json('result.tools'))->keyBy('name');
    $writePrefixes = ['manage_', 'create_', 'rollback_', 'docker_cleanup', 'cloud_provider', 'control', 'deploy', 'cancel_deployment'];

    foreach ($tools as $name => $tool) {
        $isWriteTool = collect($writePrefixes)->contains(fn (string $prefix): bool => str_starts_with($name, $prefix));

        expect($tool['annotations'])->toHaveKey('readOnlyHint', ! $isWriteTool);
        if ($isWriteTool) {
            expect($tool['annotations'])->toHaveKey('destructiveHint', true);
        }
    }
    expect($tools->has('list_projects'))->toBeTrue()
        ->and($tools->has('manage_project'))->toBeTrue();
});

test('MCP endpoint accepts the legacy initialize handshake', function () {
    $token = $this->user->createToken('mcp-read', ['read'])->plainTextToken;

    $response = mcpPost([
        'jsonrpc' => '2.0',
        'id' => 1,
        'method' => 'initialize',
        'params' => [
            'protocolVersion' => '2025-06-18',
            'capabilities' => (object) [],
            'clientInfo' => ['name' => 'test-client', 'version' => '1.0.0'],
        ],
    ], $token);

    $response->assertOk();
    expect($response->json('result.protocolVersion'))->toBe('2025-06-18');
});

test('MCP initialize negotiates when the client requests an unsupported protocol version', function () {
    $token = $this->user->createToken('mcp-read', ['read'])->plainTextToken;

    $response = mcpPost([
        'jsonrpc' => '2.0',
        'id' => 1,
        'method' => 'initialize',
        'params' => [
            'protocolVersion' => '2026-07-28',
            'capabilities' => (object) [],
            'clientInfo' => ['name' => 'test', 'version' => '1'],
        ],
    ], $token);

    $response->assertOk();
    expect($response->json('error'))->toBeNull();
    expect($response->json('result.protocolVersion'))->toBe('2025-11-25');
});

test('MCP endpoint serves 2026-07-28 protocol requests with MCP headers', function () {
    Project::create(['name' => 'Mine', 'team_id' => $this->team->id]);
    $token = $this->user->createToken('mcp-read', ['read'])->plainTextToken;

    $response = test()->withHeaders([
        'Authorization' => 'Bearer '.$token,
        'Accept' => 'application/json, text/event-stream',
        'MCP-Protocol-Version' => '2026-07-28',
        'Mcp-Method' => 'tools/call',
        'Mcp-Name' => 'list_projects',
    ])->postJson('/mcp', [
        'jsonrpc' => '2.0',
        'id' => 1,
        'method' => 'tools/call',
        'params' => [
            'name' => 'list_projects',
            'arguments' => (object) [],
            '_meta' => [
                'io.modelcontextprotocol/protocolVersion' => '2026-07-28',
                'io.modelcontextprotocol/clientCapabilities' => (object) [],
            ],
        ],
    ]);

    $response->assertOk();
    expect(mcpToolJson($response)['_pagination']['total'])->toBe(1);
});

test('list_projects returns summary + pagination scoped to the token team', function () {
    $project = Project::create(['name' => 'Mine', 'team_id' => $this->team->id]);

    $otherTeam = Team::factory()->create();
    Project::create(['name' => 'Theirs', 'team_id' => $otherTeam->id]);

    $token = $this->user->createToken('mcp-read', ['read'])->plainTextToken;

    $response = mcpCallTool($token, 'list_projects');
    $response->assertOk();

    $body = mcpToolJson($response);

    expect($body)->toHaveKey('data');
    expect($body)->toHaveKey('_pagination');
    expect($body['_pagination']['total'])->toBe(1);
    expect($body['_pagination']['per_page'])->toBe(50);
    expect($body['_pagination'])->not->toHaveKey('next');

    $uuids = collect($body['data'])->pluck('uuid')->all();
    $names = collect($body['data'])->pluck('name')->all();
    expect($uuids)->toContain($project->uuid);
    expect($names)->not->toContain('Theirs');
    expect($body['data'][0])->toHaveKeys(['uuid', 'name', 'description']);
});

test('list_projects paginates with per_page cap at 100', function () {
    for ($i = 0; $i < 3; $i++) {
        Project::create(['name' => "P{$i}", 'team_id' => $this->team->id]);
    }
    $token = $this->user->createToken('mcp-read', ['read'])->plainTextToken;

    $response = mcpCallTool($token, 'list_projects', ['per_page' => 2, 'page' => 1]);
    $body = mcpToolJson($response);

    expect($body['_pagination']['total'])->toBe(3);
    expect($body['_pagination']['total_pages'])->toBe(2);
    expect($body['_pagination']['next']['args'])->toMatchArray(['page' => 2, 'per_page' => 2]);
    expect($body['data'])->toHaveCount(2);

    // Verify max cap
    $capped = mcpCallTool($token, 'list_projects', ['per_page' => 500]);
    $cappedBody = mcpToolJson($capped);
    expect($cappedBody['_pagination']['per_page'])->toBe(100);
});

test('get_infrastructure_overview returns counts', function () {
    Project::create(['name' => 'One', 'team_id' => $this->team->id]);
    Project::create(['name' => 'Two', 'team_id' => $this->team->id]);

    $token = $this->user->createToken('mcp-read', ['read'])->plainTextToken;

    $response = mcpCallTool($token, 'get_infrastructure_overview');
    $response->assertOk();

    $body = mcpToolJson($response);
    expect($body)->toHaveKey('data');
    expect($body['data'])->toHaveKeys(['coolify_version', 'servers', 'projects', 'counts', 'health_hints']);
    expect($body['data']['counts']['projects'])->toBe(2);
    expect($body['data']['projects'])->toHaveCount(2);
    expect($body['data']['projects'][0])->toHaveKey('counts');
    expect($body['data']['projects'][0]['counts'])->toHaveKeys(['applications', 'services', 'databases']);
    expect($body['data']['health_hints'])->toHaveKeys([
        'unreachable_servers',
        'applications_not_running',
        'services_not_running',
        'databases_not_running',
        'next',
    ]);
});

test('get_server scrubs sensitive nested data and exposes connection_timeout', function () {
    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $server->proxy->set('last_saved_proxy_configuration', <<<'YAML'
services:
  traefik:
    environment:
      CF_DNS_API_TOKEN: plaintext-cloudflare-token
YAML);
    $server->saveQuietly();
    // creating hook auto-generates a sentinel_token; bump connection_timeout
    // via saveQuietly to avoid triggering restartSentinel.
    $server->settings->forceFill(['connection_timeout' => 42])->saveQuietly();

    $token = $this->user->createToken('mcp-read', ['read'])->plainTextToken;

    $response = mcpCallTool($token, 'get_server', ['uuid' => $server->uuid]);
    $response->assertOk();

    $body = mcpToolJson($response);
    $raw = json_encode($body);

    expect($raw)->not->toContain('sentinel_token');
    expect($raw)->not->toContain('last_saved_proxy_configuration');
    expect($raw)->not->toContain('CF_DNS_API_TOKEN');
    expect($raw)->not->toContain('plaintext-cloudflare-token');
    expect($raw)->not->toContain('"team_id"');
    expect($raw)->not->toContain('"private_key_id"');
    expect($body['data']['connection_timeout'])->toBe(42);
    expect($body['data']['uuid'])->toBe($server->uuid);
});

test('tool calls fail when the token lacks the read ability', function () {
    $token = $this->user->createToken('mcp-no-abilities', [])->plainTextToken;

    $response = mcpCallTool($token, 'list_projects');
    $response->assertOk();

    expect($response->json('result.isError'))->toBeTrue();
    expect($response->json('result.content.0.text'))->toContain('Missing required permissions');
});

test('MCP tools audit successful execution with the actual tool name', function () {
    Project::create(['name' => 'Mine', 'team_id' => $this->team->id]);
    $token = $this->user->createToken('mcp-read', ['read'])->plainTextToken;

    expectMcpAuditLog([
        'tool' => 'list_projects',
        'team_id' => $this->team->id,
        'outcome' => 'success',
    ]);

    mcpCallTool($token, 'list_projects')->assertOk();
});

test('MCP tools audit denied execution after ability checks', function () {
    $token = $this->user->createToken('mcp-no-abilities', [])->plainTextToken;

    expectMcpAuditLog([
        'tool' => 'list_projects',
        'team_id' => $this->team->id,
        'outcome' => 'denied',
    ]);

    $response = mcpCallTool($token, 'list_projects');
    $response->assertOk();
    expect($response->json('result.isError'))->toBeTrue();
});

test('MCP tools audit execution errors after tool handling', function () {
    $token = $this->user->createToken('mcp-read', ['read'])->plainTextToken;

    expectMcpAuditLog([
        'tool' => 'get_server',
        'team_id' => $this->team->id,
        'outcome' => 'error',
        'resource_uuid' => 'missing-server',
    ]);

    $response = mcpCallTool($token, 'get_server', ['uuid' => 'missing-server']);
    $response->assertOk();
    expect($response->json('result.isError'))->toBeTrue();
});

test('MCP tools audit limits the size of client input', function () {
    $token = $this->user->createToken('mcp-read', ['read'])->plainTextToken;
    $huge = str_repeat('z', 100_000);

    // "list" has no {uuid} in its path, so the REST bridge does not validate the argument.
    mcpCallTool($token, 'get_vulnerabilities', ['action' => 'list', 'uuid' => $huge, 'resource' => array_fill(0, 1000, $huge)])->assertOk();
    mcpCallTool($token, 'get_server', ['uuid' => $huge])->assertOk();

    $events = AuditEvent::query()->where('event', 'mcp.tool.called')->get();
    expect($events)->toHaveCount(2);
    foreach ($events as $event) {
        expect(strlen(json_encode($event->metadata)))->toBeLessThan(20_000)
            ->and(strlen((string) $event->resource_uuid))->toBeLessThanOrEqual(255);
    }
});

test('MCP tools audit redacts credentials before it shortens client input', function () {
    $token = $this->user->createToken('mcp-read', ['read'])->plainTextToken;

    mcpCallTool($token, 'get_vulnerabilities', [
        'action' => 'list',
        'uuid' => 'https://admin:top-secret-password'.str_repeat('a', 400).'@example.com/',
        'resource' => ['nested' => ['password' => 'top-secret-password']],
    ])->assertOk();

    $metadata = json_encode(AuditEvent::query()->where('event', 'mcp.tool.called')->sole()->metadata);
    expect($metadata)->not->toContain('top-secret-password');
});

test('MCP rejects token when user no longer belongs to token team', function () {
    Project::create(['name' => 'Hidden', 'team_id' => $this->team->id]);
    $token = $this->user->createToken('mcp-read', ['read'])->plainTextToken;

    $this->team->members()->detach($this->user->id);

    $response = mcpCallTool($token, 'list_projects');

    $response->assertUnauthorized();
});
