<?php

use App\Jobs\ServerStorageSaveJob;
use App\Models\Application;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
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
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Str;

uses(RefreshDatabase::class);

beforeEach(function () {
    config(['app.maintenance.store' => 'array', 'cache.default' => 'array']);
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);
    Queue::fake();
    Process::fake(fn () => Process::result(output: 'OK'));

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);

    $server = Server::factory()->create([
        'team_id' => $this->team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->team->id])->id,
    ]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $environment = Project::factory()->create(['team_id' => $this->team->id])->environments()->first();
    $destinationAttributes = [
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ];

    $application = Application::factory()->create($destinationAttributes);
    $service = Service::factory()->create($destinationAttributes + ['server_id' => $server->id]);
    $serviceApplication = ServiceApplication::create([
        'uuid' => (string) Str::uuid(),
        'name' => 'web',
        'service_id' => $service->id,
        'image' => 'nginx:alpine',
    ]);
    $database = StandalonePostgresql::create($destinationAttributes + [
        'name' => 'storage-db',
        'image' => 'postgres:17-alpine',
        'postgres_user' => 'postgres',
        'postgres_password' => 'password',
        'postgres_db' => 'postgres',
    ]);

    $this->targets = [
        'applications' => ["/api/v1/applications/{$application->uuid}/storages", [], $application],
        'services' => ["/api/v1/services/{$service->uuid}/storages", ['resource_uuid' => $serviceApplication->uuid], $serviceApplication],
        'databases' => ["/api/v1/databases/{$database->uuid}/storages", [], $database],
    ];
});

function storageContentAbilityHeaders(User $user, int $teamId, array $abilities): array
{
    $plainTextToken = Str::random(40);
    $token = $user->tokens()->create([
        'name' => 'storage-content-ability-test',
        'token' => hash('sha256', $plainTextToken),
        'abilities' => $abilities,
        'team_id' => $teamId,
    ]);

    return ['Authorization' => 'Bearer '.$token->getKey().'|'.$plainTextToken];
}

test('write-only token cannot create a file storage with content', function (string $type) {
    [$url, $payload] = $this->targets[$type];

    $this->withHeaders(storageContentAbilityHeaders($this->user, $this->team->id, ['write']))
        ->postJson($url, [...$payload, 'type' => 'file', 'mount_path' => '/etc/app.conf', 'content' => 'listen 8080;'])
        ->assertForbidden()
        ->assertJsonPath('message', 'Missing required permissions: deploy. Coolify writes the file content on the server immediately, so it needs a token with the deploy permission.');

    expect(LocalFileVolume::query()->count())->toBe(0);
    Queue::assertNotPushed(ServerStorageSaveJob::class);
})->with(['applications', 'services', 'databases']);

test('write-only token can create a directory storage', function (string $type) {
    [$url, $payload, $resource] = $this->targets[$type];

    $this->withHeaders(storageContentAbilityHeaders($this->user, $this->team->id, ['write']))
        ->postJson($url, [...$payload, 'type' => 'file', 'is_directory' => true, 'fs_path' => 'data', 'mount_path' => '/data'])
        ->assertCreated();

    expect($resource->fileStorages()->where('is_directory', true)->count())->toBe(1);
})->with(['applications', 'services', 'databases']);

test('write and deploy token creates a file storage with content', function (string $type) {
    [$url, $payload, $resource] = $this->targets[$type];

    $this->withHeaders(storageContentAbilityHeaders($this->user, $this->team->id, ['write', 'deploy']))
        ->postJson($url, [...$payload, 'type' => 'file', 'mount_path' => '/etc/app.conf', 'content' => 'listen 8080;'])
        ->assertCreated();

    expect($resource->fileStorages()->where('mount_path', '/etc/app.conf')->value('content'))->toBe('listen 8080;');
    Queue::assertPushed(ServerStorageSaveJob::class);
})->with(['applications', 'services', 'databases']);

function createSavedFileStorage(mixed $resource): LocalFileVolume
{
    $storage = LocalFileVolume::create([
        'fs_path' => '/data/coolify/app.conf',
        'mount_path' => '/etc/app.conf',
        'content' => 'listen 80;',
        'resource_id' => $resource->id,
        'resource_type' => $resource->getMorphClass(),
    ]);
    Queue::fake();

    return $storage;
}

test('updating file storage content writes the file on the server', function (string $type) {
    [$url, , $resource] = $this->targets[$type];
    $storage = createSavedFileStorage($resource);

    $this->withHeaders(storageContentAbilityHeaders($this->user, $this->team->id, ['write', 'deploy']))
        ->patchJson($url, ['uuid' => $storage->uuid, 'type' => 'file', 'content' => 'listen 8080;'])
        ->assertOk();

    expect($storage->fresh()->content)->toBe('listen 8080;');
    Queue::assertPushed(ServerStorageSaveJob::class, fn (ServerStorageSaveJob $job) => $job->localFileVolume->is($storage));
})->with(['applications', 'services', 'databases']);

test('write-only token cannot change file storage content', function (string $type) {
    [$url, , $resource] = $this->targets[$type];
    $storage = createSavedFileStorage($resource);

    $this->withHeaders(storageContentAbilityHeaders($this->user, $this->team->id, ['write']))
        ->patchJson($url, ['uuid' => $storage->uuid, 'type' => 'file', 'content' => 'listen 8080;'])
        ->assertForbidden()
        ->assertJsonPath('message', 'Missing required permissions: deploy. Coolify writes the file content on the server immediately, so it needs a token with the deploy permission.');

    expect($storage->fresh()->content)->toBe('listen 80;');
    Queue::assertNotPushed(ServerStorageSaveJob::class);
})->with(['applications', 'services', 'databases']);

test('write-only token can update a file storage without changing its content', function (string $type) {
    [$url, , $resource] = $this->targets[$type];
    $storage = createSavedFileStorage($resource);

    $this->withHeaders(storageContentAbilityHeaders($this->user, $this->team->id, ['write']))
        ->patchJson($url, ['uuid' => $storage->uuid, 'type' => 'file', 'content' => 'listen 80;', 'mount_path' => '/etc/app2.conf'])
        ->assertOk();

    expect($storage->fresh()->mount_path)->toBe('/etc/app2.conf');
})->with(['applications', 'services', 'databases']);

test('updating a file storage without changing its content does not write the file', function (string $type) {
    [$url, , $resource] = $this->targets[$type];
    $storage = createSavedFileStorage($resource);

    $this->withHeaders(storageContentAbilityHeaders($this->user, $this->team->id, ['write', 'deploy']))
        ->patchJson($url, ['uuid' => $storage->uuid, 'type' => 'file', 'content' => 'listen 80;', 'is_preview_suffix_enabled' => false])
        ->assertOk();

    Queue::assertNotPushed(ServerStorageSaveJob::class);
})->with(['applications', 'services', 'databases']);

test('write-only token cannot set content on a directory storage', function (string $type, ?string $storedContent) {
    [$url, , $resource] = $this->targets[$type];
    $storage = LocalFileVolume::create([
        'fs_path' => '/data/coolify/config',
        'mount_path' => '/config',
        'is_directory' => true,
        'content' => $storedContent,
        'resource_id' => $resource->id,
        'resource_type' => $resource->getMorphClass(),
    ]);
    Queue::fake();

    $this->withHeaders(storageContentAbilityHeaders($this->user, $this->team->id, ['write']))
        ->patchJson($url, ['uuid' => $storage->uuid, 'type' => 'file', 'content' => $storedContent === null ? 'x' : ''])
        ->assertForbidden();

    expect($storage->fresh()->content)->toBe($storedContent);
    Queue::assertNotPushed(ServerStorageSaveJob::class);
})->with(['applications', 'services', 'databases'])->with(['no content' => [null], 'empty content' => ['']]);

function serviceComposeWithFileContent(?string $content): string
{
    $compose = "services:\n  web:\n    image: nginx:alpine\n    volumes:\n      - ./html:/usr/share/nginx/html\n";
    if ($content !== null) {
        $compose .= "      - type: bind\n        source: ./html/index.html\n        target: /unused\n        content: {$content}\n";
    }

    return base64_encode($compose);
}

test('write-only token cannot add file content through a service Compose file', function (string $content) {
    $service = $this->targets['services'][2]->service;
    $composeBefore = $service->docker_compose_raw;

    $this->withHeaders(storageContentAbilityHeaders($this->user, $this->team->id, ['write']))
        ->patchJson("/api/v1/services/{$service->uuid}", ['docker_compose_raw' => serviceComposeWithFileContent($content)])
        ->assertForbidden()
        ->assertJsonPath('message', 'Missing required permissions: deploy. Coolify writes the file content on the server immediately, so it needs a token with the deploy permission.');

    expect($service->fresh()->docker_compose_raw)->toBe($composeBefore)
        ->and(LocalFileVolume::query()->count())->toBe(0);
    Queue::assertNotPushed(ServerStorageSaveJob::class);
})->with(['text' => ['changed'], 'only white space' => ['" "']]);

test('write-only token can save a service Compose file without file content', function () {
    $service = $this->targets['services'][2]->service;

    $this->withHeaders(storageContentAbilityHeaders($this->user, $this->team->id, ['write']))
        ->patchJson("/api/v1/services/{$service->uuid}", ['docker_compose_raw' => serviceComposeWithFileContent(null)])
        ->assertOk();

    expect(LocalFileVolume::query()->where('mount_path', '/usr/share/nginx/html')->sole()->is_directory)->toBeTrue();
});

test('write and deploy token adds file content through a service Compose file', function () {
    $service = $this->targets['services'][2]->service;

    $this->withHeaders(storageContentAbilityHeaders($this->user, $this->team->id, ['write', 'deploy']))
        ->patchJson("/api/v1/services/{$service->uuid}", ['docker_compose_raw' => serviceComposeWithFileContent('changed')])
        ->assertOk();

    $storage = LocalFileVolume::query()->where('mount_path', '/unused')->sole();
    // A new mount is written on the server by the next start of the service.
    expect($storage->content)->toBe('changed')
        ->and($storage->pending_initialization)->toBeTrue();
});

test('write-only token saves a service Compose file whose file content is unchanged', function () {
    $service = $this->targets['services'][2]->service;
    $this->withHeaders(storageContentAbilityHeaders($this->user, $this->team->id, ['write', 'deploy']))
        ->patchJson("/api/v1/services/{$service->uuid}", ['docker_compose_raw' => serviceComposeWithFileContent('first')])
        ->assertOk();
    app('auth')->forgetGuards();
    Queue::fake();

    $this->withHeaders(storageContentAbilityHeaders($this->user, $this->team->id, ['write']))
        ->patchJson("/api/v1/services/{$service->uuid}", [
            'name' => 'renamed-service',
            'docker_compose_raw' => serviceComposeWithFileContent('first'),
        ])
        ->assertOk();

    expect($service->fresh()->name)->toBe('renamed-service')
        ->and(LocalFileVolume::query()->where('mount_path', '/unused')->sole()->content)->toBe('first');
    Queue::assertNotPushed(ServerStorageSaveJob::class);
});

test('write-only token cannot change file content through a service Compose file', function () {
    $service = $this->targets['services'][2]->service;
    $this->withHeaders(storageContentAbilityHeaders($this->user, $this->team->id, ['write', 'deploy']))
        ->patchJson("/api/v1/services/{$service->uuid}", ['docker_compose_raw' => serviceComposeWithFileContent('first')])
        ->assertOk();
    $composeBefore = $service->fresh()->docker_compose_raw;
    app('auth')->forgetGuards();

    $this->withHeaders(storageContentAbilityHeaders($this->user, $this->team->id, ['write']))
        ->patchJson("/api/v1/services/{$service->uuid}", ['docker_compose_raw' => serviceComposeWithFileContent('second')])
        ->assertForbidden();

    expect($service->fresh()->docker_compose_raw)->toBe($composeBefore)
        ->and(LocalFileVolume::query()->where('mount_path', '/unused')->sole()->content)->toBe('first');
});
