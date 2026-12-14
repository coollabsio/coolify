<?php

use App\Models\Application;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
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

    $this->server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $this->server->settings->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
    $destination = StandaloneDocker::query()->where('server_id', $this->server->id)->firstOrFail();
    $this->environment = Project::factory()->create(['team_id' => $this->team->id])->environments()->first();
    $this->destinationAttributes = ['destination_id' => $destination->id, 'destination_type' => $destination->getMorphClass()];
});

/**
 * @param  array<string, mixed>  $arguments
 * @return array<string, mixed>
 */
function mcpContainerStateGetLogs(array $arguments): array
{
    auth()->forgetGuards();
    $token = test()->user->createToken('mcp-get-logs', ['read', 'read:sensitive'], teamId: test()->team->id)->plainTextToken;

    $response = test()->withToken($token)->withHeaders(['Accept' => 'application/json, text/event-stream'])->postJson('/mcp', [
        'jsonrpc' => '2.0',
        'id' => 1,
        'method' => 'tools/call',
        'params' => ['name' => 'get_logs', 'arguments' => (object) $arguments],
    ])->assertOk();

    return json_decode($response->json('result.content.0.text'), true)['data'];
}

/**
 * Fakes a host where `docker ps -a` lists $psContainers, `docker inspect` finds a container only when
 * $inspectFinds is true, and `docker logs` prints the container argument it got.
 *
 * @param  list<array<string, string>>  $psContainers
 */
function fakeContainerHost(array $psContainers, bool $inspectFinds): void
{
    Process::fake(function ($process) use ($psContainers, $inspectFinds) {
        $script = remoteProcessScript($process);

        return match (true) {
            str_contains($script, 'docker ps') => Process::result(output: collect($psContainers)->map(fn ($container) => json_encode($container))->implode("\n")),
            str_contains($script, 'docker inspect') => $inspectFinds
                ? Process::result(output: json_encode(['State' => ['Status' => 'exited']]))
                : Process::result(errorOutput: 'Error: No such object', exitCode: 1),
            (bool) preg_match('/docker logs .*?([\w-]+)\'?\s*(2>&1)?$/m', $script, $matches) => Process::result(output: "crash output of {$matches[1]}"),
            default => Process::result(output: ''),
        };
    });
}

it('returns the logs of a crash-looping application container', function () {
    $application = Application::factory()->create(['environment_id' => $this->environment->id, 'status' => 'restarting:unknown', ...$this->destinationAttributes]);
    fakeContainerHost([['ID' => 'crashing01', 'Names' => 'app', 'Labels' => '', 'State' => 'restarting']], inspectFinds: true);

    $data = mcpContainerStateGetLogs(['resource' => 'application', 'uuid' => $application->uuid]);

    expect($data['ok'])->toBeTrue()
        ->and($data['logs'])->toContain('crash output of crashing01');
});

it('prefers the running application container over an exited one', function () {
    $application = Application::factory()->create(['environment_id' => $this->environment->id, 'status' => 'running:healthy', ...$this->destinationAttributes]);
    fakeContainerHost([
        ['ID' => 'old01', 'Names' => 'app-old', 'Labels' => '', 'State' => 'exited'],
        ['ID' => 'live01', 'Names' => 'app-live', 'Labels' => '', 'State' => 'running'],
    ], inspectFinds: true);

    $data = mcpContainerStateGetLogs(['resource' => 'application', 'uuid' => $application->uuid]);

    expect($data['logs'])->toContain('crash output of live01');
});

it('returns no_container when the application has no container on the server', function () {
    $application = Application::factory()->create(['environment_id' => $this->environment->id, 'status' => 'exited', ...$this->destinationAttributes]);
    fakeContainerHost([], inspectFinds: false);

    $data = mcpContainerStateGetLogs(['resource' => 'application', 'uuid' => $application->uuid]);

    expect($data['ok'])->toBeFalse()
        ->and($data['reason'])->toBe('no_container')
        ->and(collect($data['next_tools'])->pluck('tool'))->toContain('list_deployments');
});

it('returns the logs of an exited database container', function () {
    $database = StandalonePostgresql::query()->create([
        'name' => 'exited-database',
        'environment_id' => $this->environment->id,
        'postgres_password' => 'secret-password',
        'status' => 'exited',
        ...$this->destinationAttributes,
    ]);
    fakeContainerHost([], inspectFinds: true);

    $data = mcpContainerStateGetLogs(['resource' => 'database', 'uuid' => $database->uuid]);

    expect($data['ok'])->toBeTrue()
        ->and($data['logs'])->toContain("crash output of {$database->uuid}");
});

it('returns no_container when the database container does not exist', function () {
    $database = StandalonePostgresql::query()->create([
        'name' => 'removed-database',
        'environment_id' => $this->environment->id,
        'postgres_password' => 'secret-password',
        'status' => 'exited',
        ...$this->destinationAttributes,
    ]);
    fakeContainerHost([], inspectFinds: false);

    $data = mcpContainerStateGetLogs(['resource' => 'database', 'uuid' => $database->uuid]);

    expect($data['ok'])->toBeFalse()
        ->and($data['reason'])->toBe('no_container');
});

it('returns the logs of a restarting service container', function (bool $asChild) {
    $service = Service::factory()->create(['environment_id' => $this->environment->id, 'server_id' => $this->server->id, ...$this->destinationAttributes]);
    $child = ServiceApplication::query()->create(['name' => 'web', 'service_id' => $service->id, 'status' => 'restarting:unknown', 'image' => 'nginx:latest']);
    fakeContainerHost([], inspectFinds: true);

    $data = mcpContainerStateGetLogs($asChild
        ? ['resource' => 'service_application', 'uuid' => $child->uuid, 'parent_uuid' => $service->uuid]
        : ['resource' => 'service', 'uuid' => $service->uuid]);

    expect($data['ok'])->toBeTrue()
        ->and($data['logs'])->toContain("crash output of web-{$service->uuid}");
})->with(['service' => false, 'service child' => true]);
