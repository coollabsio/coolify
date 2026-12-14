<?php

use App\Models\Application;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    config([
        'cache.default' => 'array',
        'session.driver' => 'array',
        'queue.default' => 'sync',
        'app.maintenance.store' => 'array',
        'constants.ssh.mux_enabled' => false,
    ]);
    $settings = new InstanceSettings(['is_mcp_server_enabled' => true]);
    $settings->id = 0;
    $settings->save();

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);

    $server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $server->settings->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
    $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
    $environment = Project::factory()->create(['team_id' => $this->team->id])->environments()->first();

    $this->application = Application::factory()->create([
        'environment_id' => $environment->id,
        'status' => 'running:healthy',
        'build_pack' => 'dockercompose',
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);

    // docker ps lists the services in this order; "api" is not the first one.
    $containers = collect([['id' => 'web111', 'service' => 'web'], ['id' => 'api222', 'service' => 'api']])
        ->map(fn ($c) => json_encode([
            'ID' => $c['id'],
            'Names' => "{$c['service']}-{$this->application->uuid}",
            'Labels' => "coolify.applicationId={$this->application->id},com.docker.compose.service={$c['service']}",
            'State' => 'running',
        ]))->implode("\n");

    Process::fake(fn ($process) => match (true) {
        str_contains(remoteProcessScript($process), 'docker ps') => Process::result(output: $containers),
        str_contains(remoteProcessScript($process), 'docker inspect') => Process::result(output: json_encode(['State' => ['Status' => 'running']])),
        str_contains(remoteProcessScript($process), 'docker logs') && str_contains(remoteProcessScript($process), 'api222') => Process::result(output: 'api log line'),
        str_contains(remoteProcessScript($process), 'docker logs') && str_contains(remoteProcessScript($process), 'web111') => Process::result(output: 'web log line'),
        default => Process::result(output: ''),
    });
});

/**
 * @param  array<string, mixed>  $arguments
 * @return array<string, mixed>
 */
function mcpComposeGetLogs(array $arguments): array
{
    $token = test()->user->createToken('mcp-compose-logs', ['read', 'read:sensitive'], teamId: test()->team->id)->plainTextToken;

    $response = test()->withToken($token)->withHeaders(['Accept' => 'application/json, text/event-stream'])->postJson('/mcp', [
        'jsonrpc' => '2.0',
        'id' => 1,
        'method' => 'tools/call',
        'params' => ['name' => 'get_logs', 'arguments' => (object) $arguments],
    ])->assertOk()->json();

    return json_decode($response['result']['content'][0]['text'], true)['data'];
}

it('returns the logs of the requested compose service', function () {
    $data = mcpComposeGetLogs(['resource' => 'application', 'uuid' => $this->application->uuid, 'service_name' => 'api']);

    expect($data['ok'])->toBeTrue()
        ->and($data['service_name'])->toBe('api')
        ->and($data['logs'])->toBe('api log line');
});

it('lists the compose services when a multi-service application has no service_name', function () {
    $data = mcpComposeGetLogs(['resource' => 'application', 'uuid' => $this->application->uuid]);

    expect($data['ok'])->toBeFalse()
        ->and($data['reason'])->toBe('multiple_containers')
        ->and($data['choices'])->toBe([
            ['resource' => 'application', 'uuid' => $this->application->uuid, 'service_name' => 'api'],
            ['resource' => 'application', 'uuid' => $this->application->uuid, 'service_name' => 'web'],
        ]);
});

it('lists the compose services when the service_name does not exist', function () {
    $data = mcpComposeGetLogs(['resource' => 'application', 'uuid' => $this->application->uuid, 'service_name' => 'worker']);

    expect($data['ok'])->toBeFalse()
        ->and($data['reason'])->toBe('service_not_found')
        ->and(array_column($data['choices'], 'service_name'))->toBe(['api', 'web']);
});
