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
    $this->withoutVite();
    config(['app.maintenance.store' => 'array', 'cache.default' => 'array']);
    Bus::fake();
    InstanceSettings::unguarded(fn () => InstanceSettings::updateOrCreate(['id' => 0], ['is_api_enabled' => true]));

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);

    $plainTextToken = Str::random(40);
    $token = $this->user->tokens()->create([
        'name' => 'parity-storage-token',
        'token' => hash('sha256', $plainTextToken),
        'abilities' => ['*'],
        'team_id' => $this->team->id,
    ]);
    $this->bearerToken = $token->getKey().'|'.$plainTextToken;

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $keyId = DB::table('private_keys')->insertGetId([
        'uuid' => (string) Str::uuid(),
        'name' => 'Parity Storage Key',
        'private_key' => Crypt::encryptString('test-key'),
        'team_id' => $this->team->id,
        'created_at' => now(),
        'updated_at' => now(),
    ]);
    $this->server->update(['private_key_id' => $keyId]);
    Process::fake(fn () => Process::result(output: 'OK'));
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);

    $this->storageTarget = function (string $type): array {
        $placement = [
            'environment_id' => $this->environment->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
        ];

        if ($type === 'application') {
            $resource = Application::create([
                ...$placement,
                'name' => 'par-e-app',
                'git_repository' => 'https://github.com/test/test',
                'git_branch' => 'main',
                'build_pack' => 'nixpacks',
                'ports_exposes' => '3000',
            ]);

            return ["/api/v1/applications/{$resource->uuid}/storages", $resource];
        }

        if ($type === 'database') {
            $resource = StandalonePostgresql::create([
                ...$placement,
                'name' => 'par-e-db',
                'image' => 'postgres:17',
                'postgres_user' => 'postgres',
                'postgres_password' => 'password',
                'postgres_db' => 'postgres',
            ]);

            return ["/api/v1/databases/{$resource->uuid}/storages", $resource];
        }

        $service = Service::factory()->create([
            ...$placement,
            'server_id' => $this->server->id,
        ]);
        $serviceApplication = ServiceApplication::create([
            'uuid' => (string) Str::uuid(),
            'name' => 'par-e-service-app',
            'service_id' => $service->id,
            'image' => 'nginx:alpine',
        ]);

        return ["/api/v1/services/{$service->uuid}/storages", $serviceApplication];
    };
});

describe('finding 29: persistent volume rename follows the UI rules', function () {
    test('a Compose application volume cannot be renamed or get another mount path through the API', function () {
        $application = Application::create([
            'name' => 'par-e-compose',
            'git_repository' => 'https://github.com/test/test',
            'git_branch' => 'main',
            'environment_id' => $this->environment->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
            'build_pack' => 'dockercompose',
            'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n",
            'ports_exposes' => '80',
        ]);
        $volume = LocalPersistentVolume::create([
            'name' => $application->uuid.'-data',
            'mount_path' => '/data',
            'resource_id' => $application->id,
            'resource_type' => $application->getMorphClass(),
        ]);
        $url = "/api/v1/applications/{$application->uuid}/storages";

        $this->withToken($this->bearerToken)
            ->patchJson($url, ['uuid' => $volume->uuid, 'type' => 'persistent', 'name' => 'par-e-renamed'])
            ->assertUnprocessable();
        $this->withToken($this->bearerToken)
            ->patchJson($url, ['uuid' => $volume->uuid, 'type' => 'persistent', 'mount_path' => '/moved'])
            ->assertUnprocessable();

        expect($volume->refresh()->name)->toBe($application->uuid.'-data')
            ->and($volume->mount_path)->toBe('/data');
    });

    test('an external volume cannot be renamed but can get another mount path', function (string $type) {
        [$url, $resource] = ($this->storageTarget)($type);
        $volume = LocalPersistentVolume::create([
            'name' => 'par-e-external',
            'mount_path' => '/data',
            'is_external' => true,
            'resource_id' => $resource->id,
            'resource_type' => $resource->getMorphClass(),
        ]);

        $this->withToken($this->bearerToken)
            ->patchJson($url, ['uuid' => $volume->uuid, 'type' => 'persistent', 'name' => 'par-e-renamed'])
            ->assertUnprocessable()
            ->assertJsonValidationErrors('name');
        expect($volume->refresh()->name)->toBe('par-e-external');

        $this->withToken($this->bearerToken)
            ->patchJson($url, ['uuid' => $volume->uuid, 'type' => 'persistent', 'mount_path' => '/moved'])
            ->assertOk();
        expect($volume->refresh()->mount_path)->toBe('/moved');
    })->with(['application', 'database']);

    test('a volume connected to a SQLite database cannot be renamed', function (string $type) {
        [$url, $resource] = ($this->storageTarget)($type);
        $sqlite = StandaloneSqlite::create([
            'name' => 'par-e-sqlite',
            'image' => 'alpine',
            'environment_id' => $this->environment->id,
            'destination_id' => $this->destination->id,
            'destination_type' => $this->destination->getMorphClass(),
        ]);
        $volume = LocalPersistentVolume::create([
            'name' => 'par-e-shared',
            'mount_path' => '/data',
            'standalone_sqlite_id' => $sqlite->id,
            'resource_id' => $resource->id,
            'resource_type' => $resource->getMorphClass(),
        ]);

        $this->withToken($this->bearerToken)
            ->patchJson($url, ['uuid' => $volume->uuid, 'type' => 'persistent', 'name' => 'par-e-renamed'])
            ->assertUnprocessable()
            ->assertJsonValidationErrors('name');

        expect($volume->refresh()->name)->toBe('par-e-shared');
    })->with(['application', 'database']);
});

describe('finding 38: file storage update follows the UI rules', function () {
    test('rejects a mount path with relative segments', function (string $type) {
        [$url, $resource] = ($this->storageTarget)($type);
        $file = LocalFileVolume::create([
            'fs_path' => '/tmp/par-e/par-e.conf',
            'mount_path' => '/app/par-e.conf',
            'content' => 'old',
            'is_directory' => false,
            'resource_id' => $resource->id,
            'resource_type' => $resource->getMorphClass(),
        ]);

        $this->withToken($this->bearerToken)
            ->patchJson($url, ['uuid' => $file->uuid, 'type' => 'file', 'mount_path' => '/a/../b'])
            ->assertUnprocessable()
            ->assertJsonValidationErrors('mount_path');

        expect($file->refresh()->mount_path)->toBe('/app/par-e.conf');
    })->with(['application', 'database', 'service']);

    test('rejects a content change on a host file, a file that is too large, or a directory', function (string $type, string $kind) {
        [$url, $resource] = ($this->storageTarget)($type);
        $attributes = match ($kind) {
            'host' => [
                'fs_path' => '/tmp/par-e-host.txt',
                'is_host_file' => true,
                'content' => null,
                'is_directory' => false,
            ],
            'large' => [
                'fs_path' => '/tmp/par-e-large.conf',
                'content' => LocalFileVolume::TOO_LARGE_PLACEHOLDER,
                'is_directory' => false,
            ],
            'directory' => [
                'fs_path' => '/tmp/par-e-dir',
                'content' => null,
                'is_directory' => true,
            ],
        };
        $file = LocalFileVolume::create([
            ...$attributes,
            'mount_path' => '/app/par-e',
            'resource_id' => $resource->id,
            'resource_type' => $resource->getMorphClass(),
        ]);
        $originalContent = $file->content;

        $this->withToken($this->bearerToken)
            ->patchJson($url, ['uuid' => $file->uuid, 'type' => 'file', 'content' => 'new content'])
            ->assertUnprocessable()
            ->assertJsonValidationErrors('content');

        expect($file->refresh()->content)->toBe($originalContent);
    })->with(['application', 'database', 'service'])->with(['host', 'large', 'directory']);

    test('still updates the content and mount path of a normal file', function (string $type) {
        [$url, $resource] = ($this->storageTarget)($type);
        $file = LocalFileVolume::create([
            'fs_path' => '/tmp/par-e/par-e.conf',
            'mount_path' => '/app/par-e.conf',
            'content' => 'old',
            'is_directory' => false,
            'resource_id' => $resource->id,
            'resource_type' => $resource->getMorphClass(),
        ]);

        $this->withToken($this->bearerToken)
            ->patchJson($url, [
                'uuid' => $file->uuid,
                'type' => 'file',
                'mount_path' => '/app/par-e-new.conf',
                'content' => 'new',
            ])
            ->assertOk();

        expect($file->refresh()->mount_path)->toBe('/app/par-e-new.conf')
            ->and($file->content)->toBe('new');
        Bus::assertDispatched(ServerStorageSaveJob::class);
    })->with(['application', 'database', 'service']);
});

test('a client can send the stored content and mount path of a file storage again', function (string $type, array $attributes) {
    [$url, $resource] = ($this->storageTarget)($type);
    $file = LocalFileVolume::withoutEvents(fn () => LocalFileVolume::forceCreate([
        'uuid' => (string) Str::uuid(),
        'fs_path' => '/tmp/par-e-same',
        'mount_path' => '/app/a&b',
        'resource_id' => $resource->id,
        'resource_type' => $resource->getMorphClass(),
        ...$attributes,
    ]));

    $this->withToken($this->bearerToken)
        ->patchJson($url, [
            'uuid' => $file->uuid,
            'type' => 'file',
            'content' => $file->content,
            'mount_path' => '/app/a&b',
            'is_preview_suffix_enabled' => false,
        ])
        ->assertOk();

    expect((bool) $file->refresh()->is_preview_suffix_enabled)->toBeFalse()
        ->and($file->mount_path)->toBe('/app/a&b');
})->with(['application', 'database', 'service'])->with([
    'directory' => [['is_directory' => true, 'content' => null]],
    'host file' => [['is_directory' => false, 'is_host_file' => true, 'content' => null]],
]);
