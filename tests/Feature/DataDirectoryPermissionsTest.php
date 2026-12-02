<?php

use App\Actions\Database\StartPostgresql;
use App\Events\ServerReachabilityChanged;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Event;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
    InstanceSettings::forceCreate(['id' => 0]);
    config(['app.maintenance.store' => 'array', 'constants.ssh.mux_enabled' => false]);
    Queue::fake();
    Event::fake([ServerReachabilityChanged::class]);
    Process::fake(fn ($process) => match (true) {
        str_contains(remoteProcessScript($process), 'docker compose version') => Process::result(output: 'v2.40.3'),
        str_contains(remoteProcessScript($process), 'docker version') => Process::result(output: '{"Client":{"Version":"29.6.2"},"Server":{"Version":"29.6.2"}}'),
        default => Process::result(),
    });

    $team = Team::factory()->create();
    $this->server = Server::factory()->create([
        'team_id' => $team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $team->id])->id,
    ]);
    $this->server->settings->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
    $this->destination = StandaloneDocker::query()->where('server_id', $this->server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $project->id]);
});

function dataDirectoryRemoteScript(): string
{
    $scripts = [];
    Process::assertRan(function ($process) use (&$scripts) {
        $scripts[] = remoteProcessScript($process);

        return true;
    });

    return implode("\n", $scripts);
}

dataset('data directory servers', [
    'root' => ['root', true],
    'non-root' => ['ubuntu', false],
]);

it('closes the data directory before a database start writes its files', function (string $sshUser, bool $closes) {
    $this->server->update(['user' => $sshUser]);
    $database = create_standalone_postgresql($this->environment->id, $this->destination);

    StartPostgresql::run($database->fresh(), activity()->log('Starting database'));

    $script = dataDirectoryRemoteScript();
    expect(str_contains($script, "mkdir -p /data/coolify && chmod 700 /data/coolify\nmkdir -p /data/coolify/databases/{$database->uuid}\n"))->toBe($closes)
        ->and(str_contains($script, 'chmod 700 /data/coolify'))->toBe($closes);
})->with('data directory servers');

it('closes the data directory before a service writes its files', function (string $sshUser, bool $closes) {
    $this->server->update(['user' => $sshUser]);
    $service = Service::factory()->create([
        'environment_id' => $this->environment->id,
        'server_id' => $this->server->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
        'docker_compose' => "services:\n  app:\n    image: nginx\n",
    ]);

    $service->saveComposeConfigs();

    $script = dataDirectoryRemoteScript();
    expect(str_contains($script, "mkdir -p /data/coolify && chmod 700 /data/coolify\nmkdir -p {$service->workdir()}"))->toBe($closes)
        ->and(str_contains($script, 'chmod 700 /data/coolify'))->toBe($closes);
})->with('data directory servers');

it('closes the data directory when a server is validated', function (string $sshUser, bool $closes) {
    $this->server->update(['user' => $sshUser]);

    expect($this->server->validateDockerEngineVersion())->toBeTrue()
        ->and(str_contains(dataDirectoryRemoteScript(), 'mkdir -p /data/coolify && chmod 700 /data/coolify'))->toBe($closes);
})->with('data directory servers');
