<?php

use App\Actions\Service\DeleteService;
use App\Livewire\Project\Service\Index;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Str;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    $this->withoutVite();
    config()->set('app.maintenance.store', 'array');
    config()->set('constants.ssh.max_retries', 1);
    InstanceSettings::forceCreate(['id' => 0]);
    Server::flushIdentityMap();

    $team = Team::factory()->create();
    $user = User::factory()->create();
    $team->members()->attach($user, ['role' => 'owner']);
    $this->actingAs($user);
    session(['currentTeam' => $team]);

    $this->server = Server::factory()->create(['team_id' => $team->id]);
    $destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);
    $this->service = Service::factory()->create([
        'environment_id' => $environment->id,
        'server_id' => $this->server->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
    $this->application = ServiceApplication::create([
        'uuid' => (string) Str::uuid(),
        'name' => 'web',
        'service_id' => $this->service->id,
        'image' => 'example/web:latest',
    ]);
    $this->database = ServiceDatabase::create([
        'uuid' => (string) Str::uuid(),
        'name' => 'postgres',
        'service_id' => $this->service->id,
        'image' => 'postgres:17',
    ]);
});

function markServerReachable(Server $server): void
{
    $privateKey = PrivateKey::factory()->create(['team_id' => $server->team_id]);
    $server->update(['private_key_id' => $privateKey->id]);
    $server->settings()->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
    Server::flushIdentityMap();
}

dataset('service parts', [
    'application' => ['application', 'deleteApplication', ServiceApplication::class, 'Application'],
    'database' => ['database', 'deleteDatabase', ServiceDatabase::class, 'Database'],
]);

it('deletes a service part from Coolify when the server stops responding while still marked reachable', function (string $part, string $method, string $model, string $label) {
    markServerReachable($this->server);
    Process::fake(['*' => Process::result(errorOutput: 'ssh: connect to host 1.2.3.4 port 22: Connection refused', exitCode: 255)]);
    Log::spy();

    Livewire::test(Index::class, ['serviceApplication' => $this->{$part}->fresh(), 'embedded' => true])
        ->call($method, 'password')
        ->assertHasNoErrors()
        ->assertDispatched('warning', "{$label} deleted from Coolify. The server does not respond, so its container is removed when the service starts again.")
        ->assertNotDispatched('error');

    expect($model::find($this->{$part}->id))->toBeNull();
    Process::assertRan(fn ($process) => str_contains(remoteProcessScript($process), 'docker rm -f $container_ids'));
    Log::shouldHaveReceived('warning')->withArgs(fn (string $message) => str_contains($message, 'service part'))->atLeast()->once();
})->with('service parts');

it('deletes a service part from Coolify without SSH when the server is known to be offline', function (string $part, string $method, string $model, string $label) {
    Process::fake();

    Livewire::test(Index::class, ['serviceApplication' => $this->{$part}->fresh(), 'embedded' => true])
        ->call($method, 'password')
        ->assertDispatched('warning', "{$label} deleted from Coolify. The server does not respond, so its container is removed when the service starts again.");

    expect($model::find($this->{$part}->id))->toBeNull();
    Process::assertNothingRan();
})->with('service parts');

it('removes the container of a service part and reports success when the server responds', function (string $part, string $method, string $model, string $label) {
    markServerReachable($this->server);
    Process::fake(['*' => Process::result(output: '')]);

    Livewire::test(Index::class, ['serviceApplication' => $this->{$part}->fresh(), 'embedded' => true])
        ->call($method, 'password')
        ->assertDispatched('success', "{$label} deleted.")
        ->assertNotDispatched('warning');

    expect($model::find($this->{$part}->id))->toBeNull();
    Process::assertRan(fn ($process) => str_contains(remoteProcessScript($process), "coolify.service.subUuid={$this->{$part}->uuid}"));
})->with('service parts');

it('removes the public port proxy when a public service database is deleted', function () {
    markServerReachable($this->server);
    $this->database->update(['is_public' => true, 'public_port' => 15432]);
    fakeRemoteProcesses([]);

    Livewire::test(Index::class, ['serviceApplication' => $this->database->fresh(), 'embedded' => true])
        ->call('deleteDatabase', 'password')
        ->assertDispatched('success', 'Database deleted.');

    expect(ServiceDatabase::find($this->database->id))->toBeNull();
    Process::assertRan(fn ($process) => str_contains(remoteProcessScript($process), "docker rm -f '\\''{$this->database->uuid}-proxy"));
});

it('removes the public port proxy when a public service database is converted to an application', function () {
    markServerReachable($this->server);
    $this->database->update(['is_public' => true, 'public_port' => 15432]);
    fakeRemoteProcesses([]);

    Livewire::test(Index::class, ['serviceApplication' => $this->database->fresh(), 'embedded' => true])
        ->call('convertToApplication')
        ->assertHasNoErrors();

    expect(ServiceDatabase::find($this->database->id))->toBeNull()
        ->and($this->service->applications()->where('name', 'postgres')->exists())->toBeTrue();
    Process::assertRan(fn ($process) => str_contains(remoteProcessScript($process), "docker rm -f '\\''{$this->database->uuid}-proxy"));
    Process::assertRan(fn ($process) => str_contains(remoteProcessScript($process), "rm -rf '\\''/data/coolify/databases/{$this->database->uuid}/proxy'\\''"));
});

it('removes the old proxy files when a private service database is converted to an application', function () {
    markServerReachable($this->server);
    $this->database->update(['is_public' => false, 'public_port' => 15432]);
    fakeRemoteProcesses([]);

    Livewire::test(Index::class, ['serviceApplication' => $this->database->fresh(), 'embedded' => true])
        ->call('convertToApplication')
        ->assertHasNoErrors();

    expect(ServiceDatabase::find($this->database->id))->toBeNull();
    Process::assertRan(fn ($process) => str_contains(remoteProcessScript($process), "rm -rf '\\''/data/coolify/databases/{$this->database->uuid}/proxy'\\''"));
});

it('removes the public port proxies of the databases when the whole service is deleted', function () {
    markServerReachable($this->server);
    $this->database->update(['is_public' => true, 'public_port' => 15432]);
    fakeRemoteProcesses([]);

    app(DeleteService::class)->cleanupRemote($this->service->fresh(), deleteVolumes: false, deleteConnectedNetworks: false, deleteConfigurations: false);

    Process::assertRan(fn ($process) => str_contains(remoteProcessScript($process), "docker rm -f '\\''{$this->database->uuid}-proxy"));
});

it('removes the proxy folder when a single service database is removed', function () {
    markServerReachable($this->server);
    $this->database->forceFill(['uuid' => 'service-db-uuid'])->save();

    $commands = collect();
    Process::fake(function ($process) use ($commands) {
        $commands->push(remoteProcessScript($process));

        return Process::result(output: '');
    });

    expect(app(DeleteService::class)->removeSubresourceContainer($this->database->fresh()))->toBeTrue();

    $databaseCommands = $commands
        ->flatMap(fn (string $script) => explode("\n", $script))
        ->filter(fn (string $line) => str_contains($line, '/data/coolify/databases/'))
        ->values()
        ->all();

    expect($databaseCommands)->toBe([
        <<<'SH'
sh -c 'rm -rf '\''/data/coolify/databases/service-db-uuid/proxy'\'' && { rmdir '\''/data/coolify/databases/service-db-uuid'\'' 2>/dev/null || true; }'
SH,
    ]);
});

it('keeps the successful result when the database proxy folder cannot be removed', function () {
    markServerReachable($this->server);
    $folderCleanupRan = false;
    Process::fake(function ($process) use (&$folderCleanupRan) {
        if (str_contains(remoteProcessScript($process), '/data/coolify/databases/')) {
            $folderCleanupRan = true;

            return Process::result(errorOutput: 'rm: cannot remove directory: Permission denied', exitCode: 1);
        }

        return Process::result(output: '');
    });

    expect(app(DeleteService::class)->removeSubresourceContainer($this->database->fresh()))->toBeTrue()
        ->and($folderCleanupRan)->toBeTrue();
    Process::assertRan(fn ($process) => str_contains(remoteProcessScript($process), "docker rm -f '\\''{$this->database->uuid}-proxy"));
});

it('does not remove a database proxy folder when a service application is removed', function () {
    markServerReachable($this->server);

    $commands = collect();
    Process::fake(function ($process) use ($commands) {
        $commands->push(remoteProcessScript($process));

        return Process::result(output: '');
    });

    expect(app(DeleteService::class)->removeSubresourceContainer($this->application->fresh()))->toBeTrue()
        ->and($commands->implode("\n"))->not->toContain('/data/coolify/databases/');
    Process::assertRan(fn ($process) => str_contains(remoteProcessScript($process), "coolify.service.subUuid={$this->application->uuid}"));
});
