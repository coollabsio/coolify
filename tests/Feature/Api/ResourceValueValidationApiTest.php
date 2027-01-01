<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalPersistentVolume;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Str;

uses(RefreshDatabase::class);

beforeEach(function () {
    Queue::fake();
    config(['app.maintenance.store' => 'array', 'cache.default' => 'array']);
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0], ['is_api_enabled' => true]));

    $this->team = Team::factory()->create();
    $user = User::factory()->create();
    $this->team->members()->attach($user->id, ['role' => 'owner']);

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = StandaloneDocker::query()->where('server_id', $this->server->id)->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);

    $this->database = StandalonePostgresql::query()->create([
        'name' => 'value-validation-database',
        'image' => 'postgres:17-alpine',
        'postgres_password' => 'database-password',
        'environment_id' => $this->environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);

    $this->application = Application::query()->create([
        'name' => 'value-validation-app',
        'git_repository' => 'https://github.com/test/test',
        'git_branch' => 'main',
        'build_pack' => 'dockerfile',
        'ports_exposes' => '3000',
        'environment_id' => $this->environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ]);

    $plainTextToken = Str::random(40);
    $token = $user->tokens()->create([
        'name' => 'value-validation-test',
        'token' => hash('sha256', $plainTextToken),
        'abilities' => ['read', 'write'],
        'team_id' => $this->team->id,
    ]);
    $this->headers = ['Authorization' => 'Bearer '.$token->getKey().'|'.$plainTextToken];
});

test('database update rejects a CPU limit that is not a number', function (string $cpus) {
    $this->withHeaders($this->headers)
        ->patchJson("/api/v1/databases/{$this->database->uuid}", ['limits_cpus' => $cpus])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('limits_cpus');

    expect($this->database->fresh()->limits_cpus)->toBe('0');
})->with(['abc', '1.5.2', '-1', '2 cpus']);

test('database update saves a numeric CPU limit', function (string $cpus) {
    $this->withHeaders($this->headers)
        ->patchJson("/api/v1/databases/{$this->database->uuid}", ['limits_cpus' => $cpus])
        ->assertOk();

    expect($this->database->fresh()->limits_cpus)->toBe($cpus);
})->with(['0', '0.5', '2']);

test('docker image application create rejects an exposed port outside 1-65535', function (string $ports) {
    $this->withHeaders($this->headers)
        ->postJson('/api/v1/applications/dockerimage', [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'server_uuid' => $this->server->uuid,
            'docker_registry_image_name' => 'nginx',
            'ports_exposes' => $ports,
        ])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('ports_exposes');

    expect(Application::query()->count())->toBe(1);
})->with(['99999', '0', '80,65536']);

test('application update rejects an exposed port outside 1-65535', function () {
    $this->withHeaders($this->headers)
        ->patchJson("/api/v1/applications/{$this->application->uuid}", ['ports_exposes' => '3000,70000'])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('ports_exposes');

    expect($this->application->fresh()->ports_exposes)->toBe('3000');
});

test('persistent storage create rejects a relative mount path or a ".." segment', function (string $mountPath) {
    $this->withHeaders($this->headers)
        ->postJson("/api/v1/applications/{$this->application->uuid}/storages", [
            'type' => 'persistent',
            'name' => 'data',
            'mount_path' => $mountPath,
        ])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('mount_path');

    expect($this->application->persistentStorages()->count())->toBe(0);
})->with(['relative/path', '/data/../etc', '..', '/data/..']);

test('persistent storage create saves an absolute mount path', function () {
    $this->withHeaders($this->headers)
        ->postJson("/api/v1/applications/{$this->application->uuid}/storages", [
            'type' => 'persistent',
            'name' => 'data',
            'mount_path' => '/var/lib/app..data',
        ])
        ->assertCreated();

    expect($this->application->persistentStorages()->sole()->mount_path)->toBe('/var/lib/app..data');
});

test('persistent storage update rejects a mount path with a ".." segment', function () {
    $storage = LocalPersistentVolume::query()->create([
        'name' => 'data',
        'mount_path' => '/data',
        'resource_id' => $this->database->id,
        'resource_type' => $this->database->getMorphClass(),
    ]);

    $this->withHeaders($this->headers)
        ->patchJson("/api/v1/databases/{$this->database->uuid}/storages", [
            'uuid' => $storage->uuid,
            'type' => 'persistent',
            'mount_path' => '/data/../etc',
        ])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('mount_path');

    expect($storage->fresh()->mount_path)->toBe('/data');
});

test('docker image creation rejects a separate tag for a versioned image', function (string $image, string $tag) {
    $this->withHeaders($this->headers)
        ->postJson('/api/v1/applications/dockerimage', [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'server_uuid' => $this->server->uuid,
            'docker_registry_image_name' => $image,
            'docker_registry_image_tag' => $tag,
            'ports_exposes' => '8080',
            'autogenerate_domain' => false,
        ])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('docker_registry_image_tag');

    expect(Application::query()->count())->toBe(1);
})->with([
    'inline tag' => ['localhost:5000/testbench:1.27', '1.28'],
    'digest' => ['localhost:5000/testbench@sha256:'.str_repeat('a', 64), '1.28'],
    'digest marker with ordinary tag' => ['nginx@sha256', '1.28'],
    'short digest' => ['nginx@sha256', str_repeat('a', 63)],
    'long digest' => ['nginx@sha256', str_repeat('a', 65)],
    'non-hex digest' => ['nginx@sha256', str_repeat('g', 64)],
    'explicit latest' => ['nginx:latest', '0'],
    'variable' => ['nginx:${TAG:-latest}', 'latest'],
]);

test('docker image creation keeps one version and the registry port', function (string $suffix, ?string $tag, string $expectedSuffix, string $expectedTag) {
    $image = 'localhost:5000/testbench';
    $uuid = $this->withHeaders($this->headers)
        ->postJson('/api/v1/applications/dockerimage', [
            'project_uuid' => $this->project->uuid,
            'environment_uuid' => $this->environment->uuid,
            'server_uuid' => $this->server->uuid,
            'docker_registry_image_name' => $image.$suffix,
            'docker_registry_image_tag' => $tag,
            'ports_exposes' => '8080',
            'autogenerate_domain' => false,
        ])
        ->assertCreated()->json('uuid');

    $this->getJson("/api/v1/applications/{$uuid}")
        ->assertOk()
        ->assertJsonPath('docker_registry_image_name', $image.$expectedSuffix)
        ->assertJsonPath('docker_registry_image_tag', $expectedTag);
})->with([
    'separate tag' => ['', '1.28', '', '1.28'],
    'separate digest' => ['@sha256', str_repeat('aB09', 16), '@sha256', str_repeat('aB09', 16)],
    'zero tag' => ['', '0', '', '0'],
    'inline variable' => [':${TAG:-latest}', null, '', '${TAG:-latest}'],
    'inline digest' => ['@sha256:'.str_repeat('a', 64), null, '@sha256', str_repeat('a', 64)],
    'default' => ['', null, '', 'latest'],
]);
