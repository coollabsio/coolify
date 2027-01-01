<?php

use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Str;

uses(RefreshDatabase::class);

beforeEach(function () {
    Storage::fake('ssh-keys');
    InstanceSettings::forceCreate(['id' => 0]);
    config(['constants.ssh.mux_enabled' => false]);

    $this->team = Team::factory()->create();

    $this->admin = User::factory()->create();
    $this->admin->teams()->attach($this->team, ['role' => 'admin']);

    $privateKey = PrivateKey::factory()->create(['team_id' => $this->team->id]);

    $this->server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => $privateKey->id,
    ]);
    $this->server->settings()->update([
        'is_reachable' => true,
        'is_usable' => true,
        'ssh_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl',
    ]);

    StandaloneDocker::withoutEvents(function () {
        $this->destination = StandaloneDocker::firstOrCreate(
            ['server_id' => $this->server->id, 'network' => 'coolify'],
            ['uuid' => (string) Str::uuid(), 'name' => 'test-docker']
        );
    });

    $this->project = Project::create([
        'uuid' => (string) Str::uuid(),
        'name' => 'Test Project',
        'team_id' => $this->team->id,
    ]);
    $this->environment = $this->project->environments()->first();
});

function fileBrowserContentDatabase($environment, $destination): StandalonePostgresql
{
    return StandalonePostgresql::create([
        'uuid' => (string) Str::uuid(),
        'name' => 'DB',
        'postgres_user' => 'postgres',
        'postgres_password' => 'password',
        'postgres_db' => 'testdb',
        'image' => 'postgres:15',
        'status' => 'running',
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);
}

/**
 * Sends the JSON write request that the file manager sends and returns the scripts of the remote processes.
 */
function fileBrowserContentWrite($test, string $content): array
{
    $scripts = [];
    fakeRemoteProcesses(['*' => function ($process) use (&$scripts) {
        $scripts[] = remoteProcessScript($process);

        return Process::result();
    }]);

    $database = fileBrowserContentDatabase($test->environment, $test->destination);

    $response = $test->actingAs($test->admin)->postJson(
        route('project.database.files.write', [
            'project_uuid' => $test->project->uuid,
            'environment_uuid' => $test->environment->uuid,
            'database_uuid' => $database->uuid,
        ]),
        [
            'container' => $database->uuid,
            'path' => '/data',
            'useHelper' => false,
            'name' => 'app.conf',
            'content' => $content,
        ],
    );

    $response->assertOk();

    return $scripts;
}

/**
 * The content of the write command in the remote scripts.
 */
function fileBrowserContentWritten(array $scripts): string
{
    $write = collect($scripts)->first(fn (string $script): bool => preg_match('~echo ([A-Za-z0-9+/=]*) \| base64 -d >~', $script) === 1);
    expect($write)->not->toBeNull('No write command was sent to the server.');
    preg_match('~echo ([A-Za-z0-9+/=]*) \| base64 -d >~', $write, $matches);

    return base64_decode($matches[1], true);
}

it('writes the content exactly as the editor sent it', function () {
    $content = "  leading spaces\n\tindented line\nbody  \n\n\n";
    $this->actingAs($this->admin);
    session(['currentTeam' => $this->team]);

    $scripts = fileBrowserContentWrite($this, $content);

    expect(fileBrowserContentWritten($scripts))->toBe($content);
});

it('writes the exact content on a server with a non-root SSH user', function () {
    $this->server->update(['user' => 'ubuntu']);
    $content = " \tleading\ncontent\n\n";
    $this->actingAs($this->admin);
    session(['currentTeam' => $this->team]);

    $scripts = fileBrowserContentWrite($this, $content);

    expect(fileBrowserContentWritten($scripts))->toBe($content);
});

it('writes an empty file', function () {
    $this->actingAs($this->admin);
    session(['currentTeam' => $this->team]);

    $scripts = fileBrowserContentWrite($this, '');

    expect(fileBrowserContentWritten($scripts))->toBe('');
});
