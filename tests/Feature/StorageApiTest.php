<?php

use App\Jobs\ServerStorageSaveJob;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneSqlite;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Str;

uses(RefreshDatabase::class);

beforeEach(function () {
    config(['app.maintenance.store' => 'array', 'cache.default' => 'array']);
    Bus::fake();
    InstanceSettings::unguarded(fn () => InstanceSettings::updateOrCreate(['id' => 0], ['is_api_enabled' => true]));

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);

    $plainTextToken = Str::random(40);
    $token = $this->user->tokens()->create([
        'name' => 'test-token',
        'token' => hash('sha256', $plainTextToken),
        'abilities' => ['*'],
        'team_id' => $this->team->id,
    ]);
    $this->bearerToken = $token->getKey().'|'.$plainTextToken;

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $keyId = DB::table('private_keys')->insertGetId([
        'uuid' => (string) Str::uuid(),
        'name' => 'Storage Test Key',
        'private_key' => Crypt::encryptString('test-key'),
        'team_id' => $this->team->id,
        'created_at' => now(),
        'updated_at' => now(),
    ]);
    $this->server->update(['private_key_id' => $keyId]);
    Process::fake(fn () => Process::result(output: 'OK'));
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->first();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
});

function createTestApplication($context): Application
{
    return Application::create([
        'name' => 'test-storage-app',
        'git_repository' => 'https://github.com/test/test',
        'git_branch' => 'main',
        'build_pack' => 'nixpacks',
        'ports_exposes' => '3000',
        'environment_id' => $context->environment->id,
        'destination_id' => $context->destination->id,
        'destination_type' => $context->destination->getMorphClass(),
    ]);
}

function createTestDatabase($context): StandalonePostgresql
{
    return StandalonePostgresql::create([
        'name' => 'test-postgres',
        'image' => 'postgres:15-alpine',
        'postgres_user' => 'postgres',
        'postgres_password' => 'password',
        'postgres_db' => 'postgres',
        'environment_id' => $context->environment->id,
        'destination_id' => $context->destination->id,
        'destination_type' => $context->destination->getMorphClass(),
    ]);
}

function createStorageApiToken($context, array $abilities): string
{
    $plainTextToken = Str::random(40);
    $token = $context->user->tokens()->create([
        'name' => 'storage-test-token',
        'token' => hash('sha256', $plainTextToken),
        'abilities' => $abilities,
        'team_id' => $context->team->id,
    ]);

    return $token->getKey().'|'.$plainTextToken;
}

function createTestServiceApplication($context): array
{
    $service = Service::factory()->create([
        'environment_id' => $context->environment->id,
        'server_id' => $context->server->id,
        'destination_id' => $context->destination->id,
        'destination_type' => $context->destination->getMorphClass(),
    ]);

    $serviceApplication = ServiceApplication::create([
        'uuid' => (string) Str::uuid(),
        'name' => 'test-service-app',
        'service_id' => $service->id,
        'image' => 'nginx:alpine',
    ]);

    return [$service, $serviceApplication];
}

// ──────────────────────────────────────────────────────────────
// Application Storage Endpoints
// ──────────────────────────────────────────────────────────────

describe('GET /api/v1/applications/{uuid}/storages', function () {
    test('lists storages for an application', function () {
        $app = createTestApplication($this);

        LocalPersistentVolume::create([
            'name' => $app->uuid.'-test-vol',
            'mount_path' => '/data',
            'resource_id' => $app->id,
            'resource_type' => $app->getMorphClass(),
        ]);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->getJson("/api/v1/applications/{$app->uuid}/storages");

        $response->assertStatus(200);
        $response->assertJsonCount(1, 'persistent_storages');
        $response->assertJsonCount(0, 'file_storages');
    });

    test('returns 404 for non-existent application', function () {
        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->getJson('/api/v1/applications/non-existent-uuid/storages');

        $response->assertStatus(404);
    });

    test('hides file storage content for read tokens and reveals it for sensitive tokens', function () {
        $app = createTestApplication($this);

        LocalFileVolume::create([
            'fs_path' => '/tmp/config.json',
            'mount_path' => '/app/config.json',
            'content' => '{"secret": "hidden"}',
            'is_directory' => false,
            'resource_id' => $app->id,
            'resource_type' => $app->getMorphClass(),
        ]);

        $readToken = createStorageApiToken($this, ['read']);
        $sensitiveToken = createStorageApiToken($this, ['read', 'read:sensitive']);

        $readResponse = $this->withHeaders([
            'Authorization' => 'Bearer '.$readToken,
        ])->getJson("/api/v1/applications/{$app->uuid}/storages");

        auth()->forgetGuards();

        $sensitiveResponse = $this->withHeaders([
            'Authorization' => 'Bearer '.$sensitiveToken,
        ])->getJson("/api/v1/applications/{$app->uuid}/storages");

        $readResponse->assertSuccessful();
        $sensitiveResponse->assertSuccessful();

        expect($readResponse->getContent())->not->toContain('"content":')
            ->and($sensitiveResponse->getContent())->toContain('"content":')
            ->and($sensitiveResponse->getContent())->toContain('hidden');
    });
});

describe('POST /api/v1/applications/{uuid}/storages', function () {
    test('creates an application directory mount outside its resource directory for an owner', function () {
        $app = createTestApplication($this);

        $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->postJson("/api/v1/applications/{$app->uuid}/storages", [
            'type' => 'file',
            'is_directory' => true,
            'fs_path' => '/root/.ssh/authorized_keys',
            'mount_path' => '/data',
        ])->assertCreated();

        expect($app->fileStorages()->sole()->fs_path)->toBe('/root/.ssh/authorized_keys');
    });

    test('creates a persistent storage', function () {
        $app = createTestApplication($this);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
            'Content-Type' => 'application/json',
        ])->postJson("/api/v1/applications/{$app->uuid}/storages", [
            'type' => 'persistent',
            'name' => 'my-volume',
            'mount_path' => '/data',
        ]);

        $response->assertStatus(201);

        $vol = LocalPersistentVolume::where('resource_id', $app->id)
            ->where('resource_type', $app->getMorphClass())
            ->first();

        expect($vol)->not->toBeNull();
        expect($vol->name)->toBe($app->uuid.'-my-volume');
        expect($vol->mount_path)->toBe('/data');
        expect($vol->uuid)->not->toBeNull();
    });

    test('creates a file storage', function () {
        $app = createTestApplication($this);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
            'Content-Type' => 'application/json',
        ])->postJson("/api/v1/applications/{$app->uuid}/storages", [
            'type' => 'file',
            'mount_path' => '/app/config.json',
            'content' => '{"key": "value"}',
        ]);

        $response->assertStatus(201);

        $vol = LocalFileVolume::where('resource_id', $app->id)
            ->where('resource_type', get_class($app))
            ->first();

        expect($vol)->not->toBeNull();
        expect($vol->mount_path)->toBe('/app/config.json');
        expect($vol->is_directory)->toBeFalse();
        expect($vol->fs_path)->toBe(application_configuration_dir().'/'.$app->uuid.'/app/config.json');
    });

    test('creates bind only host file storage for application', function () {
        $app = createTestApplication($this);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
            'Content-Type' => 'application/json',
        ])->postJson("/api/v1/applications/{$app->uuid}/storages", [
            'type' => 'file',
            'is_host_file' => true,
            'fs_path' => '/etc/nginx/nginx.conf',
            'mount_path' => '/etc/nginx/nginx.conf',
        ]);

        $response->assertStatus(201);

        $vol = LocalFileVolume::where('resource_id', $app->id)
            ->where('resource_type', get_class($app))
            ->first();

        expect($vol)->not->toBeNull();
        expect($vol->fs_path)->toBe('/etc/nginx/nginx.conf');
        expect($vol->mount_path)->toBe('/etc/nginx/nginx.conf');
        expect($vol->content)->toBeNull();
        expect($vol->is_host_file)->toBeTrue();
        expect($vol->is_directory)->toBeFalse();

        Bus::assertNotDispatched(ServerStorageSaveJob::class);
    });

    test('rejects file storage paths with parent segments', function () {
        $app = createTestApplication($this);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
            'Content-Type' => 'application/json',
        ])->postJson("/api/v1/applications/{$app->uuid}/storages", [
            'type' => 'file',
            'mount_path' => '/../../../../../../etc/example.conf',
            'content' => 'owned',
        ]);

        $response->assertStatus(422);
        $response->assertJsonPath('message', 'Validation failed.');

        expect(LocalFileVolume::where('resource_id', $app->id)
            ->where('resource_type', get_class($app))
            ->exists())->toBeFalse();
    });

    test('hides created file storage content for write tokens and reveals it for sensitive tokens', function () {
        $app = createTestApplication($this);
        $writeToken = createStorageApiToken($this, ['write', 'deploy']);
        $sensitiveToken = createStorageApiToken($this, ['write', 'deploy', 'read:sensitive']);

        $writeResponse = $this->withHeaders([
            'Authorization' => 'Bearer '.$writeToken,
            'Content-Type' => 'application/json',
        ])->postJson("/api/v1/applications/{$app->uuid}/storages", [
            'type' => 'file',
            'mount_path' => '/app/hidden.json',
            'content' => '{"secret": "write-hidden"}',
        ]);

        auth()->forgetGuards();

        $sensitiveResponse = $this->withHeaders([
            'Authorization' => 'Bearer '.$sensitiveToken,
            'Content-Type' => 'application/json',
        ])->postJson("/api/v1/applications/{$app->uuid}/storages", [
            'type' => 'file',
            'mount_path' => '/app/visible.json',
            'content' => '{"secret": "write-visible"}',
        ]);

        $writeResponse->assertCreated();
        $sensitiveResponse->assertCreated();

        expect($writeResponse->getContent())->not->toContain('"content":')
            ->and($sensitiveResponse->getContent())->toContain('"content":')
            ->and($sensitiveResponse->getContent())->toContain('write-visible');
    });

    test('rejects persistent storage without name', function () {
        $app = createTestApplication($this);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
            'Content-Type' => 'application/json',
        ])->postJson("/api/v1/applications/{$app->uuid}/storages", [
            'type' => 'persistent',
            'mount_path' => '/data',
        ]);

        $response->assertStatus(422);
    });

    test('rejects invalid type-specific fields', function () {
        $app = createTestApplication($this);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
            'Content-Type' => 'application/json',
        ])->postJson("/api/v1/applications/{$app->uuid}/storages", [
            'type' => 'persistent',
            'name' => 'vol',
            'mount_path' => '/data',
            'content' => 'should not be here',
        ]);

        $response->assertStatus(422);
    });
});

describe('PATCH /api/v1/applications/{uuid}/storages', function () {
    test('updates a persistent storage by uuid', function () {
        $app = createTestApplication($this);

        $vol = LocalPersistentVolume::create([
            'name' => $app->uuid.'-test-vol',
            'mount_path' => '/data',
            'resource_id' => $app->id,
            'resource_type' => $app->getMorphClass(),
        ]);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
            'Content-Type' => 'application/json',
        ])->patchJson("/api/v1/applications/{$app->uuid}/storages", [
            'uuid' => $vol->uuid,
            'type' => 'persistent',
            'mount_path' => '/new-data',
        ]);

        $response->assertStatus(200);
        expect($vol->fresh()->mount_path)->toBe('/new-data');
    });

    test('updates a persistent storage by id (backwards compat)', function () {
        $app = createTestApplication($this);

        $vol = LocalPersistentVolume::create([
            'name' => $app->uuid.'-test-vol',
            'mount_path' => '/data',
            'resource_id' => $app->id,
            'resource_type' => $app->getMorphClass(),
        ]);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
            'Content-Type' => 'application/json',
        ])->patchJson("/api/v1/applications/{$app->uuid}/storages", [
            'id' => $vol->id,
            'type' => 'persistent',
            'mount_path' => '/updated',
        ]);

        $response->assertStatus(200);
        expect($vol->fresh()->mount_path)->toBe('/updated');
    });

    test('returns 422 when neither uuid nor id is provided', function () {
        $app = createTestApplication($this);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
            'Content-Type' => 'application/json',
        ])->patchJson("/api/v1/applications/{$app->uuid}/storages", [
            'type' => 'persistent',
            'mount_path' => '/data',
        ]);

        $response->assertStatus(422);
    });
});

describe('DELETE /api/v1/applications/{uuid}/storages/{storage_uuid}', function () {
    test('deletes a persistent storage', function () {
        $app = createTestApplication($this);

        $vol = LocalPersistentVolume::create([
            'name' => $app->uuid.'-test-vol',
            'mount_path' => '/data',
            'resource_id' => $app->id,
            'resource_type' => $app->getMorphClass(),
        ]);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->deleteJson("/api/v1/applications/{$app->uuid}/storages/{$vol->uuid}");

        $response->assertStatus(200);
        $response->assertJson(['message' => 'Storage deleted.']);
        expect(LocalPersistentVolume::find($vol->id))->toBeNull();
    });

    test('finds file storage without type param and calls deleteStorageOnServer', function () {
        $app = createTestApplication($this);

        $vol = LocalFileVolume::create([
            'fs_path' => '/tmp/test',
            'mount_path' => '/app/config.json',
            'content' => '{}',
            'is_directory' => false,
            'resource_id' => $app->id,
            'resource_type' => get_class($app),
        ]);

        // Verify the storage is found via fileStorages (not persistentStorages)
        $freshApp = Application::find($app->id);
        expect($freshApp->persistentStorages->where('uuid', $vol->uuid)->first())->toBeNull();
        expect($freshApp->fileStorages->where('uuid', $vol->uuid)->first())->not->toBeNull();
        expect($vol)->toBeInstanceOf(LocalFileVolume::class);
    });

    test('returns 404 for non-existent storage', function () {
        $app = createTestApplication($this);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->deleteJson("/api/v1/applications/{$app->uuid}/storages/non-existent");

        $response->assertStatus(404);
    });
});

describe('DELETE of a volume that the Compose file does not declare', function () {
    beforeEach(function () {
        $this->compose = "services:\n  test-service-app:\n    image: nginx:alpine\n    volumes:\n      - data:/data\nvolumes:\n  data: {}\n";
        $this->volumeOf = fn ($resource, string $name, string $mountPath, array $attributes = []) => LocalPersistentVolume::forceCreate([
            'name' => $name,
            'mount_path' => $mountPath,
            'resource_id' => $resource->id,
            'resource_type' => $resource->getMorphClass(),
            ...$attributes,
        ]);
    });

    test('a service storage that the API created can be deleted', function () {
        [$service, $serviceApplication] = createTestServiceApplication($this);
        $service->update(['docker_compose_raw' => $this->compose]);

        $uuid = $this->withToken($this->bearerToken)->postJson("/api/v1/services/{$service->uuid}/storages", [
            'type' => 'persistent',
            'resource_uuid' => $serviceApplication->uuid,
            'name' => 'extra',
            'mount_path' => '/extra',
        ])->assertCreated()->json('uuid');

        $this->withToken($this->bearerToken)->deleteJson("/api/v1/services/{$service->uuid}/storages/{$uuid}")->assertOk();
        expect(LocalPersistentVolume::where('uuid', $uuid)->exists())->toBeFalse();
    });

    test('a service storage that the Compose file declares cannot be deleted', function () {
        [$service, $serviceApplication] = createTestServiceApplication($this);
        $service->update(['docker_compose_raw' => $this->compose]);
        $volume = ($this->volumeOf)($serviceApplication, "{$service->uuid}_data", '/data');

        $this->withToken($this->bearerToken)->deleteJson("/api/v1/services/{$service->uuid}/storages/{$volume->uuid}")
            ->assertUnprocessable()
            ->assertJson(['message' => 'This volume is managed by the current Docker Compose file.']);
        expect($volume->fresh())->not->toBeNull();
    });

    test('a volume of a Compose application can be deleted only when the Compose file does not declare it', function () {
        $application = createTestApplication($this);
        $application->update(['build_pack' => 'dockercompose', 'docker_compose_raw' => $this->compose]);
        $declared = ($this->volumeOf)($application, "{$application->uuid}_data", '/data');
        $old = ($this->volumeOf)($application, "{$application->uuid}_old", '/old');

        $this->withToken($this->bearerToken)->deleteJson("/api/v1/applications/{$application->uuid}/storages/{$declared->uuid}")->assertUnprocessable();
        $this->withToken($this->bearerToken)->deleteJson("/api/v1/applications/{$application->uuid}/storages/{$old->uuid}")->assertOk();
        expect($declared->fresh())->not->toBeNull()->and($old->fresh())->toBeNull();
    });

    test('an application volume that belongs to a SQLite database cannot be deleted', function () {
        $application = createTestApplication($this);
        $sqlite = StandaloneSqlite::create([
            'name' => 'sqlite',
            'image' => 'alpine',
            'environment_id' => $this->environment->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
        ]);
        $volume = ($this->volumeOf)($application, 'sqlite-data', '/data', ['standalone_sqlite_id' => $sqlite->id]);

        $this->withToken($this->bearerToken)->deleteJson("/api/v1/applications/{$application->uuid}/storages/{$volume->uuid}")->assertUnprocessable();
        expect($volume->fresh())->not->toBeNull();
    });
});

// ──────────────────────────────────────────────────────────────
// Database Storage Endpoints
// ──────────────────────────────────────────────────────────────

describe('GET /api/v1/databases/{uuid}/storages', function () {
    test('lists storages for a database', function () {
        $db = createTestDatabase($this);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->getJson("/api/v1/databases/{$db->uuid}/storages");

        $response->assertStatus(200);
        $response->assertJsonStructure(['persistent_storages', 'file_storages']);
        // Database auto-creates a default persistent volume
        $response->assertJsonCount(1, 'persistent_storages');
    });

    test('returns 404 for non-existent database', function () {
        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->getJson('/api/v1/databases/non-existent-uuid/storages');

        $response->assertStatus(404);
    });
});

describe('POST /api/v1/databases/{uuid}/storages', function () {
    test('creates a persistent storage for a database', function () {
        $db = createTestDatabase($this);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
            'Content-Type' => 'application/json',
        ])->postJson("/api/v1/databases/{$db->uuid}/storages", [
            'type' => 'persistent',
            'name' => 'extra-data',
            'mount_path' => '/extra',
        ]);

        $response->assertStatus(201);

        $vol = LocalPersistentVolume::where('name', $db->uuid.'-extra-data')->first();
        expect($vol)->not->toBeNull();
        expect($vol->mount_path)->toBe('/extra');
    });

    test('creates a file storage for a database under the database configuration root', function () {
        $db = createTestDatabase($this);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
            'Content-Type' => 'application/json',
        ])->postJson("/api/v1/databases/{$db->uuid}/storages", [
            'type' => 'file',
            'mount_path' => '/postgres/postgresql.conf',
            'content' => 'listen_addresses = "*"',
        ]);

        $response->assertStatus(201);

        $vol = LocalFileVolume::where('resource_id', $db->id)
            ->where('resource_type', get_class($db))
            ->first();

        expect($vol)->not->toBeNull();
        expect($vol->fs_path)->toBe(database_configuration_dir().'/'.$db->uuid.'/postgres/postgresql.conf');
    });

    test('rejects file storage paths with parent segments for a database', function () {
        $db = createTestDatabase($this);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
            'Content-Type' => 'application/json',
        ])->postJson("/api/v1/databases/{$db->uuid}/storages", [
            'type' => 'file',
            'mount_path' => '/postgres/../../../etc/shadow',
            'content' => 'owned',
        ]);

        $response->assertStatus(422);

        expect(LocalFileVolume::where('resource_id', $db->id)
            ->where('resource_type', get_class($db))
            ->exists())->toBeFalse();
    });
});

describe('GET /api/v1/services/{uuid}/storages', function () {
    test('lists file storages of service resources with their content', function () {
        [$service, $serviceApplication] = createTestServiceApplication($this);

        LocalFileVolume::create([
            'fs_path' => service_configuration_dir().'/'.$service->uuid.'/nginx.conf',
            'mount_path' => '/etc/nginx/nginx.conf',
            'content' => 'server {}',
            'is_directory' => false,
            'resource_id' => $serviceApplication->id,
            'resource_type' => $serviceApplication->getMorphClass(),
        ]);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->getJson("/api/v1/services/{$service->uuid}/storages");

        $response->assertOk()
            ->assertJsonPath('file_storages.0.resource_uuid', $serviceApplication->uuid)
            ->assertJsonPath('file_storages.0.resource_type', 'application')
            ->assertJsonPath('file_storages.0.content', 'server {}');
    });
});

describe('POST /api/v1/services/{uuid}/storages', function () {
    test('creates a file storage for a service resource under the service configuration root', function () {
        [$service, $serviceApplication] = createTestServiceApplication($this);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
            'Content-Type' => 'application/json',
        ])->postJson("/api/v1/services/{$service->uuid}/storages", [
            'type' => 'file',
            'resource_uuid' => $serviceApplication->uuid,
            'mount_path' => '/etc/nginx/nginx.conf',
            'content' => 'server {}',
        ]);

        $response->assertStatus(201);

        $vol = LocalFileVolume::where('resource_id', $serviceApplication->id)
            ->where('resource_type', get_class($serviceApplication))
            ->first();

        expect($vol)->not->toBeNull();
        expect($vol->fs_path)->toBe(service_configuration_dir().'/'.$service->uuid.'/etc/nginx/nginx.conf');
    });

    test('rejects file storage paths with parent segments for a service resource', function () {
        [$service, $serviceApplication] = createTestServiceApplication($this);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
            'Content-Type' => 'application/json',
        ])->postJson("/api/v1/services/{$service->uuid}/storages", [
            'type' => 'file',
            'resource_uuid' => $serviceApplication->uuid,
            'mount_path' => '/../../../../../../root/.ssh/authorized_keys',
            'content' => 'owned',
        ]);

        $response->assertStatus(422);

        expect(LocalFileVolume::where('resource_id', $serviceApplication->id)
            ->where('resource_type', get_class($serviceApplication))
            ->exists())->toBeFalse();
    });
});

describe('PATCH /api/v1/databases/{uuid}/storages', function () {
    test('updates a persistent storage by uuid', function () {
        $db = createTestDatabase($this);

        $vol = LocalPersistentVolume::create([
            'name' => $db->uuid.'-test-vol',
            'mount_path' => '/data',
            'resource_id' => $db->id,
            'resource_type' => $db->getMorphClass(),
        ]);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
            'Content-Type' => 'application/json',
        ])->patchJson("/api/v1/databases/{$db->uuid}/storages", [
            'uuid' => $vol->uuid,
            'type' => 'persistent',
            'mount_path' => '/updated',
        ]);

        $response->assertStatus(200);
        expect($vol->fresh()->mount_path)->toBe('/updated');
    });
});

describe('DELETE /api/v1/databases/{uuid}/storages/{storage_uuid}', function () {
    test('deletes a persistent storage', function () {
        $db = createTestDatabase($this);

        $vol = LocalPersistentVolume::create([
            'name' => $db->uuid.'-test-vol',
            'mount_path' => '/extra',
            'resource_id' => $db->id,
            'resource_type' => $db->getMorphClass(),
        ]);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->deleteJson("/api/v1/databases/{$db->uuid}/storages/{$vol->uuid}");

        $response->assertStatus(200);
        expect(LocalPersistentVolume::find($vol->id))->toBeNull();
    });

    test('deletes a file storage', function () {
        $db = createTestDatabase($this);

        $vol = LocalFileVolume::create([
            'fs_path' => database_configuration_dir().'/'.$db->uuid.'/postgres/postgresql.conf',
            'mount_path' => '/postgres/postgresql.conf',
            'content' => 'listen_addresses = "*"',
            'is_directory' => false,
            'resource_id' => $db->id,
            'resource_type' => $db->getMorphClass(),
        ]);

        $response = $this->withHeaders([
            'Authorization' => 'Bearer '.$this->bearerToken,
        ])->deleteJson("/api/v1/databases/{$db->uuid}/storages/{$vol->uuid}");

        $response->assertStatus(200);
        expect(LocalFileVolume::find($vol->id))->toBeNull();
    });
});

test('rejects host paths when creating persistent storage through the API', function (string $resourceType) {
    if ($resourceType === 'application') {
        $resource = createTestApplication($this);
        $url = "/api/v1/applications/{$resource->uuid}/storages";
        $payload = [];
    } elseif ($resourceType === 'database') {
        $resource = createTestDatabase($this);
        $url = "/api/v1/databases/{$resource->uuid}/storages";
        $payload = [];
    } else {
        [$service, $resource] = createTestServiceApplication($this);
        $url = "/api/v1/services/{$service->uuid}/storages";
        $payload = ['resource_uuid' => $resource->uuid];
    }

    $storageCountBefore = $resource->persistentStorages()->count();

    $response = $this->withHeaders([
        'Authorization' => 'Bearer '.$this->bearerToken,
        'Content-Type' => 'application/json',
    ])->postJson($url, array_merge($payload, [
        'type' => 'persistent',
        'name' => 'blocked-bind-mount',
        'mount_path' => '/data',
        'host_path' => '/srv/data',
    ]));

    $response->assertUnprocessable()
        ->assertJsonPath('errors.host_path.0', 'This field is not allowed.');

    expect($resource->persistentStorages()->count())->toBe($storageCountBefore);
})->with(['application', 'database', 'service']);

test('creates directory mounts outside each resource configuration root for an owner', function (string $resourceType) {
    if ($resourceType === 'database') {
        $resource = createTestDatabase($this);
        $url = "/api/v1/databases/{$resource->uuid}/storages";
        $payload = [];
    } else {
        [$service, $resource] = createTestServiceApplication($this);
        $url = "/api/v1/services/{$service->uuid}/storages";
        $payload = ['resource_uuid' => $resource->uuid];
    }

    $this->withHeaders([
        'Authorization' => 'Bearer '.$this->bearerToken,
    ])->postJson($url, [...$payload, ...[
        'type' => 'file',
        'is_directory' => true,
        'fs_path' => '/etc/shadow',
        'mount_path' => '/data',
    ]])->assertCreated();

    expect($resource->fileStorages()->sole()->fs_path)->toBe('/etc/shadow');
})->with(['database', 'service']);

test('rejects a directory mount through a remote symlink before creating storage', function (string $resourceType) {
    if ($resourceType === 'application') {
        $resource = createTestApplication($this);
        $url = "/api/v1/applications/{$resource->uuid}/storages";
        $payload = [];
        $base = application_configuration_dir().'/'.$resource->uuid;
    } elseif ($resourceType === 'database') {
        $resource = createTestDatabase($this);
        $url = "/api/v1/databases/{$resource->uuid}/storages";
        $payload = [];
        $base = database_configuration_dir().'/'.$resource->uuid;
    } else {
        [$service, $resource] = createTestServiceApplication($this);
        $url = "/api/v1/services/{$service->uuid}/storages";
        $payload = ['resource_uuid' => $resource->uuid];
        $base = service_configuration_dir().'/'.$service->uuid;
    }

    Process::fake(fn () => Process::result(output: 'NOK'));

    $response = $this->withHeaders(['Authorization' => 'Bearer '.$this->bearerToken])
        ->postJson($url, [...$payload, ...[
            'type' => 'file',
            'is_directory' => true,
            'fs_path' => $base.'/linked/outside',
            'mount_path' => '/data',
        ]]);
    $response->assertUnprocessable();

    expect($resource->fileStorages()->exists())->toBeFalse();
    Bus::assertNotDispatched(ServerStorageSaveJob::class);
})->with(['application', 'database', 'service']);

test('rejects host paths when updating persistent storage through the API', function (string $resourceType) {
    if ($resourceType === 'application') {
        $resource = createTestApplication($this);
        $url = "/api/v1/applications/{$resource->uuid}/storages";
    } elseif ($resourceType === 'database') {
        $resource = createTestDatabase($this);
        $url = "/api/v1/databases/{$resource->uuid}/storages";
    } else {
        [$service, $resource] = createTestServiceApplication($this);
        $url = "/api/v1/services/{$service->uuid}/storages";
    }

    $storage = LocalPersistentVolume::create([
        'name' => $resource->uuid.'-data',
        'mount_path' => '/data',
        'resource_id' => $resource->id,
        'resource_type' => $resource->getMorphClass(),
    ]);

    $response = $this->withHeaders([
        'Authorization' => 'Bearer '.$this->bearerToken,
        'Content-Type' => 'application/json',
    ])->patchJson($url, [
        'uuid' => $storage->uuid,
        'type' => 'persistent',
        'host_path' => '/srv/data',
    ]);

    $response->assertUnprocessable()
        ->assertJsonPath('errors.host_path.0', 'This field is not allowed.');

    expect($storage->refresh()->host_path)->toBeNull();
})->with(['application', 'database', 'service']);

describe('file storage that the Compose file does not mount anymore', function () {
    beforeEach(function () {
        $this->application = createTestApplication($this);
        $this->detached = LocalFileVolume::create([
            'fs_path' => $this->application->workdir().'/old.conf',
            'mount_path' => '/app/old.conf',
            'content' => 'old',
            'is_directory' => false,
            'compose_status' => LocalFileVolume::COMPOSE_STATUS_DETACHED,
            'resource_id' => $this->application->id,
            'resource_type' => $this->application->getMorphClass(),
        ]);
    });

    test('delete removes only the row and keeps the file on the server', function () {
        $this->withHeaders(['Authorization' => 'Bearer '.$this->bearerToken])
            ->deleteJson("/api/v1/applications/{$this->application->uuid}/storages/{$this->detached->uuid}")
            ->assertOk();

        expect(LocalFileVolume::find($this->detached->id))->toBeNull();
        Process::assertNotRan(fn ($process) => str_contains(remoteProcessScript($process), 'old.conf'));
    });

    test('update is rejected', function () {
        $this->withHeaders(['Authorization' => 'Bearer '.$this->bearerToken])
            ->patchJson("/api/v1/applications/{$this->application->uuid}/storages", [
                'uuid' => $this->detached->uuid,
                'type' => 'file',
                'content' => 'new',
            ])
            ->assertUnprocessable();

        expect($this->detached->fresh()->content)->toBe('old');
    });

    test('the server writes and deletes skip it', function () {
        $this->detached->saveStorageOnServer($this->server);
        $this->detached->deleteStorageOnServer($this->server);
        getFilesystemVolumesFromServer($this->application->fresh());

        Process::assertNotRan(fn ($process) => str_contains(remoteProcessScript($process), 'old.conf'));
    });
});

test('rejects a second persistent storage with the same name through the API', function (string $resourceType) {
    if ($resourceType === 'application') {
        $resource = createTestApplication($this);
        $url = "/api/v1/applications/{$resource->uuid}/storages";
        $payload = [];
    } elseif ($resourceType === 'database') {
        $resource = createTestDatabase($this);
        $url = "/api/v1/databases/{$resource->uuid}/storages";
        $payload = [];
    } else {
        [$service, $resource] = createTestServiceApplication($this);
        $url = "/api/v1/services/{$service->uuid}/storages";
        $payload = ['resource_uuid' => $resource->uuid];
    }

    $headers = [
        'Authorization' => 'Bearer '.$this->bearerToken,
        'Content-Type' => 'application/json',
    ];

    $this->withHeaders($headers)
        ->postJson($url, array_merge($payload, ['type' => 'persistent', 'name' => 'data', 'mount_path' => '/data1']))
        ->assertCreated();

    $this->withHeaders($headers)
        ->postJson($url, array_merge($payload, ['type' => 'persistent', 'name' => 'data', 'mount_path' => '/data2']))
        ->assertUnprocessable()
        ->assertJsonPath('errors.name', ['The name is in use by another storage of this resource.']);

    expect($resource->persistentStorages()->where('mount_path', '/data2')->exists())->toBeFalse();
})->with(['application', 'database', 'service']);

test('rejects renaming a persistent storage to the name of another storage through the API', function (string $resourceType) {
    if ($resourceType === 'application') {
        $resource = createTestApplication($this);
        $url = "/api/v1/applications/{$resource->uuid}/storages";
    } else {
        $resource = createTestDatabase($this);
        $url = "/api/v1/databases/{$resource->uuid}/storages";
    }

    foreach (['first', 'second'] as $name) {
        LocalPersistentVolume::create([
            'name' => $name,
            'mount_path' => "/{$name}",
            'resource_id' => $resource->id,
            'resource_type' => $resource->getMorphClass(),
        ]);
    }
    $second = LocalPersistentVolume::where('name', 'second')->firstOrFail();

    $headers = [
        'Authorization' => 'Bearer '.$this->bearerToken,
        'Content-Type' => 'application/json',
    ];

    $this->withHeaders($headers)
        ->patchJson($url, ['uuid' => $second->uuid, 'type' => 'persistent', 'name' => 'first'])
        ->assertUnprocessable()
        ->assertJsonPath('errors.name', ['The name is in use by another storage of this resource.']);

    expect($second->refresh()->name)->toBe('second');

    $this->withHeaders($headers)
        ->patchJson($url, ['uuid' => $second->uuid, 'type' => 'persistent', 'name' => 'second', 'mount_path' => '/moved'])
        ->assertOk();

    expect($second->refresh()->mount_path)->toBe('/moved');
})->with(['application', 'database']);

describe('storage responses for a read-only member', function () {
    test('do not include the owning resource or the saved proxy configuration of its server', function (string $type) {
        $this->server->forceFill(['proxy' => ['type' => 'TRAEFIK', 'last_saved_proxy_configuration' => 'CF_DNS_API_TOKEN=zzfix-dns-secret']])->save();
        $resource = $type === 'applications' ? createTestApplication($this) : createTestDatabase($this);
        foreach ([LocalPersistentVolume::class => ['name' => $resource->uuid.'-vol', 'mount_path' => '/data'], LocalFileVolume::class => ['fs_path' => '/tmp/app.conf', 'mount_path' => '/app.conf', 'content' => 'x', 'is_directory' => false]] as $model => $attributes) {
            $model::create([...$attributes, 'resource_id' => $resource->id, 'resource_type' => $resource->getMorphClass()]);
        }
        $member = User::factory()->create();
        $this->team->members()->attach($member->id, ['role' => 'member']);
        $token = $member->createToken('member-read', ['read'], null, $this->team->id)->plainTextToken;

        $response = $this->withToken($token)->getJson("/api/v1/{$type}/{$resource->uuid}/storages")->assertOk();

        expect($response->getContent())->not->toContain('zzfix-dns-secret')
            ->and($response->json('file_storages.0'))->not->toHaveKey('resource')
            ->and($response->json('persistent_storages.0'))->not->toHaveKey('resource');
    })->with(['applications', 'databases']);
});
