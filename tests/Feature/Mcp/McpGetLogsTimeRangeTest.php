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
        'build_pack' => 'dockerfile',
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
});

/**
 * Fakes the server: one application container, and `docker logs` prints $logOutput.
 */
function fakeApplicationLogs(string $logOutput): void
{
    $container = json_encode([
        'ID' => 'app111',
        'Names' => 'app-'.test()->application->uuid,
        'Labels' => 'coolify.applicationId='.test()->application->id,
        'State' => 'running',
    ]);

    Process::fake(fn ($process) => match (true) {
        str_contains(remoteProcessScript($process), 'docker ps') => Process::result(output: $container),
        str_contains(remoteProcessScript($process), 'docker logs') => Process::result(output: $logOutput),
        default => Process::result(output: ''),
    });
}

/**
 * @param  array<string, mixed>  $arguments
 * @return array<string, mixed>
 */
function mcpGetLogsCall(array $arguments): array
{
    $token = test()->user->createToken('mcp-logs-range', ['read', 'read:sensitive'], teamId: test()->team->id)->plainTextToken;

    return test()->withToken($token)->withHeaders(['Accept' => 'application/json, text/event-stream'])->postJson('/mcp', [
        'jsonrpc' => '2.0',
        'id' => 1,
        'method' => 'tools/call',
        'params' => ['name' => 'get_logs', 'arguments' => (object) $arguments],
    ])->assertOk()->json('result');
}

function dockerLogsCommand(): string
{
    $command = null;
    Process::assertRan(function ($process) use (&$command) {
        foreach (explode("\n", remoteProcessScript($process)) as $line) {
            if (str_contains($line, 'docker logs')) {
                $command = trim($line);

                return true;
            }
        }

        return false;
    });

    return $command;
}

it('reads the newest lines of an earlier time range and says that older lines were left out', function () {
    fakeApplicationLogs(implode("\n", [
        '2026-12-17T19:10:00.000000001Z line one',
        '2026-12-17T19:11:00.000000002Z line two',
        '2026-12-17T19:12:00.000000003Z line three',
    ]));

    $result = mcpGetLogsCall([
        'resource' => 'application',
        'uuid' => $this->application->uuid,
        'lines' => 2,
        'since' => '2026-12-17T19:00:00Z',
        'until' => '2026-12-17T19:15:00Z',
    ]);
    $data = json_decode($result['content'][0]['text'], true)['data'];

    // Docker applies -n before --until, so the range is read without -n and cut with tail.
    expect(dockerLogsCommand())->toBe("timeout -k 5s 30s docker logs --timestamps --since '2026-12-17T19:00:00Z' --until '2026-12-17T19:15:00Z' 'app111' 2>&1 | tail -n 3")
        ->and($data)->toMatchArray([
            'ok' => true,
            'lines' => 2,
            'returned_lines' => 2,
            'truncated' => true,
            'first_timestamp' => '2026-12-17T19:11:00.000000002Z',
            'last_timestamp' => '2026-12-17T19:12:00.000000003Z',
            'logs' => "line two\nline three",
        ]);
});

it('keeps -n for a request without until and reports a complete range', function () {
    fakeApplicationLogs("2026-12-17T21:00:00Z first\n2026-12-17T21:00:01Z second");

    $result = mcpGetLogsCall([
        'resource' => 'application',
        'uuid' => $this->application->uuid,
        'lines' => 5,
        'since' => '2h',
        'show_timestamps' => true,
    ]);
    $data = json_decode($result['content'][0]['text'], true)['data'];

    expect(dockerLogsCommand())->toBe("timeout -k 5s 30s docker logs -n 6 --timestamps --since '2h' 'app111' 2>&1")
        ->and($data['truncated'])->toBeFalse()
        ->and($data['returned_lines'])->toBe(2)
        ->and($data['first_timestamp'])->toBe('2026-12-17T21:00:00Z')
        ->and($data['logs'])->toBe("2026-12-17T21:00:00Z first\n2026-12-17T21:00:01Z second");
});

it('rejects an invalid time range before it runs docker logs', function (string $argument, string $value) {
    fakeApplicationLogs('');

    $result = mcpGetLogsCall(['resource' => 'application', 'uuid' => $this->application->uuid, $argument => $value]);

    expect($result['isError'])->toBeTrue()
        ->and($result['content'][0]['text'])->toStartWith("{$argument} must be");
    Process::assertDidntRun(fn ($process) => str_contains(remoteProcessScript($process), 'docker logs'));
})->with([
    'shell text in since' => ['since', "2h'; id; echo '"],
    'word in until' => ['until', 'yesterday'],
]);
