<?php

use App\Actions\Database\StartDatabaseProxy;
use App\Livewire\Project\Service\Heading as ServiceHeading;
use App\Livewire\Project\Service\ResourceCard;
use App\Livewire\Project\Shared\ScheduledTask\Show as ScheduledTaskShow;
use App\Models\Application;
use App\Models\AuditEvent;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\ScheduledTask;
use App\Models\ScheduledVolumeBackup;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\StandaloneKeydb;
use App\Models\Team;
use App\Models\User;
use App\Support\DatabaseGeneralSettings;
use Illuminate\Filesystem\FilesystemAdapter;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Storage;
use Livewire\Livewire;
use Spatie\Activitylog\Models\Activity;

/*
 * Operations that the UI and the REST API share: both apply the same checks and give the same result.
 */
uses(RefreshDatabase::class);

beforeEach(function () {
    $this->withoutVite();
    config([
        'cache.default' => 'array',
        'app.maintenance.store' => 'array',
        'app.maintenance.driver' => 'file',
        'constants.ssh.mux_enabled' => false,
    ]);
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->create(['id' => 0, 'is_api_enabled' => true]));
    Queue::fake();
    Notification::fake();
    Process::fake();

    $this->team = Team::factory()->create(['show_boarding' => false]);
    $this->owner = User::factory()->create();
    $this->team->members()->attach($this->owner, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);

    $this->key = PrivateKey::factory()->create(['team_id' => $this->team->id]);
    $this->server = Server::factory()->create(['team_id' => $this->team->id, 'private_key_id' => $this->key->id, 'ip' => '203.0.113.10']);
    $this->server->settings()->update(['is_reachable' => true, 'is_usable' => true]);
    $this->destination = StandaloneDocker::query()->where('server_id', $this->server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $project->id]);
    $this->placement = [
        'environment_id' => $this->environment->id,
        'destination_id' => $this->destination->id,
        'destination_type' => $this->destination->getMorphClass(),
    ];
});

function sharedRulesToken(array $abilities = ['*']): string
{
    return test()->owner->createToken('shared-rules', $abilities)->plainTextToken;
}

function sharedRulesService(string $status = 'exited'): Service
{
    $service = Service::factory()->create([
        ...test()->placement,
        'server_id' => test()->server->id,
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n",
    ]);
    ServiceApplication::create(['name' => 'web', 'image' => 'nginx:alpine', 'service_id' => $service->id, 'status' => $status]);

    return $service->fresh();
}

function sharedRulesStorage(array $attributes = []): S3Storage
{
    return S3Storage::create([
        'name' => 'Backups', 'region' => 'us-east-1', 'key' => 'key', 'secret' => 'secret', 'bucket' => 'backups',
        'endpoint' => 'https://s3.amazonaws.com', 'team_id' => test()->team->id, 'is_usable' => false, ...$attributes,
    ]);
}

function sharedRulesFakeS3(bool $works): void
{
    $disk = Mockery::mock(FilesystemAdapter::class);
    $files = $disk->shouldReceive('files')->zeroOrMoreTimes();
    $works ? $files->andReturn([]) : $files->andThrow(new RuntimeException('Access Denied'));
    Storage::shouldReceive('build')->zeroOrMoreTimes()->andReturn($disk);
}

describe('S3 storage', function () {
    test('the API marks a storage usable only after a connection test', function (bool $works) {
        $storage = sharedRulesStorage();
        sharedRulesFakeS3($works);

        $response = $this->withToken(sharedRulesToken())->patchJson("/api/v1/s3-storages/{$storage->uuid}", ['is_usable' => true, 'name' => 'Renamed']);

        $works ? $response->assertOk() : $response->assertUnprocessable()->assertJsonValidationErrors(['is_usable' => 'Access Denied']);
        expect($storage->fresh())->is_usable->toBe($works)->name->toBe($works ? 'Renamed' : 'Backups');
    })->with(['connection works' => [true], 'connection fails' => [false]]);

    test('the API creates no usable storage when the connection fails', function () {
        sharedRulesFakeS3(false);

        $this->withToken(sharedRulesToken())->postJson('/api/v1/s3-storages', [
            'name' => 'New', 'endpoint' => 'https://s3.amazonaws.com', 'bucket' => 'new-bucket', 'region' => 'us-east-1',
            'key' => 'k', 'secret' => 's', 'is_usable' => true,
        ])->assertUnprocessable()->assertJsonValidationErrors('is_usable');

        expect(S3Storage::query()->count())->toBe(0);
    });

    test('the API keeps the saved keys of a usable storage when the new keys do not work', function () {
        $storage = sharedRulesStorage(['is_usable' => true]);
        sharedRulesFakeS3(false);

        $this->withToken(sharedRulesToken())->patchJson("/api/v1/s3-storages/{$storage->uuid}", ['secret' => 'wrong'])->assertUnprocessable();

        expect($storage->fresh())->secret->toBe('secret')->is_usable->toBeTrue();
    });

    test('the API does not test a usable storage when the connection stays the same', function () {
        $storage = sharedRulesStorage(['is_usable' => true]);
        sharedRulesFakeS3(false);

        $this->withToken(sharedRulesToken())
            ->patchJson("/api/v1/s3-storages/{$storage->uuid}", ['name' => 'Renamed', 'is_usable' => true, 'secret' => 'secret'])
            ->assertOk();

        expect($storage->fresh())->name->toBe('Renamed')->is_usable->toBeTrue();
    });
});

describe('private key of a server', function () {
    test('the API keeps the old key and address when the server refuses the new key', function () {
        $newKey = PrivateKey::factory()->create(['team_id' => $this->team->id, 'private_key' => generateSSHKey('ed25519')['private']]);
        fakeRemoteProcesses(['*ls /*' => Process::result(errorOutput: 'Permission denied (publickey).', exitCode: 255)]);

        $response = $this->withToken(sharedRulesToken())
            ->patchJson("/api/v1/servers/{$this->server->uuid}", ['private_key_uuid' => $newKey->uuid, 'ip' => '203.0.113.20', 'name' => 'renamed'])
            ->assertUnprocessable();

        expect($response->json('errors.private_key_uuid.0'))->toContain('Server is not reachable.')->not->toContain('<')
            ->and($this->server->fresh())->private_key_id->toBe($this->key->id)->ip->toBe('203.0.113.10')->name->toBe($this->server->name);
    });

    test('the API tests the new key at the new address', function () {
        $newKey = PrivateKey::factory()->create(['team_id' => $this->team->id, 'private_key' => generateSSHKey('ed25519')['private']]);
        $tested = [];
        Process::fake(function (PendingProcess $process) use (&$tested) {
            $script = remoteProcessScript($process);
            if (str_contains($script, 'ls /')) {
                $tested[] = str_contains($script, '203.0.113.20');
            }

            return Process::result();
        });

        $this->withToken(sharedRulesToken())
            ->patchJson("/api/v1/servers/{$this->server->uuid}", ['private_key_uuid' => $newKey->uuid, 'ip' => '203.0.113.20'])
            ->assertCreated();

        expect($tested)->toBe([true])
            ->and($this->server->fresh())->private_key_id->toBe($newKey->id)->ip->toBe('203.0.113.20');
    });

    test('the API saves a key without a test when the client asks for it', function () {
        $newKey = PrivateKey::factory()->create(['team_id' => $this->team->id, 'private_key' => generateSSHKey('ed25519')['private']]);
        fakeRemoteProcesses(['*ls /*' => Process::result(errorOutput: 'Connection timed out', exitCode: 255)]);

        $this->withToken(sharedRulesToken())
            ->patchJson("/api/v1/servers/{$this->server->uuid}", ['private_key_uuid' => $newKey->uuid, 'validate_private_key' => false])
            ->assertCreated();

        expect($this->server->fresh()->private_key_id)->toBe($newKey->id);
    });
});

describe('storages', function () {
    test('the API refuses a volume that the Compose file does not have', function (string $type) {
        if ($type === 'services') {
            $resource = sharedRulesService();
            $body = ['resource_uuid' => $resource->applications()->first()->uuid];
        } else {
            $resource = Application::factory()->create([...$this->placement, 'build_pack' => 'dockercompose']);
            $body = [];
        }

        $this->withToken(sharedRulesToken())
            ->postJson("/api/v1/{$type}/{$resource->uuid}/storages", ['type' => 'persistent', 'name' => 'data', 'mount_path' => '/data', ...$body])
            ->assertUnprocessable()
            ->assertJsonPath('message', 'Add the volume to the Docker Compose file. A volume that is not in the file is not mounted in the container.');

        expect(LocalPersistentVolume::query()->count())->toBe(0);
    })->with(['applications', 'services']);

    test('the API can keep the files of a deleted file storage on the server', function (string $query, bool $deletesFiles) {
        $application = Application::factory()->create([...$this->placement, 'build_pack' => 'dockerfile']);
        $storage = LocalFileVolume::withoutEvents(fn () => LocalFileVolume::forceCreate([
            'uuid' => 'shared-rules-file', 'fs_path' => application_configuration_dir()."/{$application->uuid}/app.conf", 'mount_path' => '/app.conf',
            'is_directory' => false, 'resource_id' => $application->id, 'resource_type' => $application->getMorphClass(),
        ]));
        $scripts = '';
        Process::fake(function (PendingProcess $process) use (&$scripts) {
            $scripts .= remoteProcessScript($process)."\n";

            return Process::result('OK');
        });

        $this->withToken(sharedRulesToken())->deleteJson("/api/v1/applications/{$application->uuid}/storages/{$storage->uuid}{$query}")->assertOk();

        expect($storage->fresh())->toBeNull()
            ->and(str_contains($scripts, 'rm -rf') && str_contains($scripts, 'app.conf'))->toBe($deletesFiles);
    })->with([
        'default' => ['', true],
        'delete_files=false' => ['?delete_files=false', false],
    ]);

    test('the API can keep the archives of a deleted volume backup schedule', function (string $query, bool $deletesArchives) {
        $application = Application::factory()->create([...$this->placement, 'build_pack' => 'dockerfile']);
        $volume = LocalPersistentVolume::create([
            'name' => 'app-data', 'mount_path' => '/data', 'resource_id' => $application->id, 'resource_type' => $application->getMorphClass(),
        ]);
        $backup = $volume->scheduledBackups()->create(['team_id' => $this->team->id, 'frequency' => 'daily']);
        $backup->executions()->create(['status' => 'success', 'filename' => '/data/coolify/backups/volumes/app-data.tar.gz']);
        $scripts = '';
        Process::fake(function (PendingProcess $process) use (&$scripts) {
            $scripts .= remoteProcessScript($process)."\n";

            return Process::result();
        });

        $this->withToken(sharedRulesToken())->deleteJson("/api/v1/applications/{$application->uuid}/storages/{$volume->uuid}/backups{$query}")->assertOk();

        expect(ScheduledVolumeBackup::query()->count())->toBe(0)
            ->and(str_contains($scripts, 'app-data.tar.gz'))->toBe($deletesArchives);
    })->with([
        'default' => ['', true],
        'delete_local_archives=false' => ['?delete_local_archives=false', false],
    ]);
});

describe('Compose file path', function () {
    beforeEach(function () {
        $this->application = Application::factory()->create([
            ...$this->placement, 'name' => 'shop', 'build_pack' => 'dockercompose', 'git_repository' => 'https://github.com/coollabsio/example',
            'git_branch' => 'main', 'base_directory' => '/', 'docker_compose_location' => '/docker-compose.yml',
            'docker_compose_raw' => "services:\n  old:\n    image: nginx\n",
        ]);
    });

    test('the API keeps the old path and saves nothing when the new file does not exist', function () {
        fakeRemoteProcesses(['*git ls-tree*' => Process::result(errorOutput: 'No such file', exitCode: 1)]);

        $response = $this->withToken(sharedRulesToken())
            ->patchJson("/api/v1/applications/{$this->application->uuid}", ['docker_compose_location' => '/missing.yml', 'name' => 'renamed'])
            ->assertUnprocessable();

        expect($response->json('errors.docker_compose_location.0'))->toContain('Docker Compose file not found at: /missing.yml')->not->toContain('<br>')
            ->and($this->application->fresh())->docker_compose_location->toBe('/docker-compose.yml')->name->toBe('shop');
    });

    test('the API loads the file at the new path', function () {
        fakeRemoteProcesses(['*git ls-tree*' => "services:\n  new:\n    image: redis:7\n"]);

        $this->withToken(sharedRulesToken())
            ->patchJson("/api/v1/applications/{$this->application->uuid}", ['docker_compose_location' => '/compose.prod.yml'])
            ->assertOk();

        expect($this->application->fresh())->docker_compose_location->toBe('/compose.prod.yml')->docker_compose_raw->toContain('redis:7');
    });

    test('the API needs the deploy ability to change the path', function (array $change) {
        fakeRemoteProcesses(['*git ls-tree*' => "services:\n  new:\n    image: redis:7\n"]);

        $this->withToken(sharedRulesToken(['read', 'write']))
            ->patchJson("/api/v1/applications/{$this->application->uuid}", [...$change, 'name' => 'renamed'])
            ->assertForbidden()
            ->assertJsonPath('message', 'Missing required permissions: deploy. Changing the Compose path loads the file from the repository on the server, so it needs a token with the deploy permission.');

        Process::assertNothingRan();
        expect($this->application->fresh())
            ->name->toBe('shop')
            ->docker_compose_location->toBe('/docker-compose.yml')
            ->base_directory->toBe('/')
            ->docker_compose_raw->toContain('nginx');

        // The guard keeps the user and token of the first request.
        auth()->forgetGuards();
        $this->withToken(sharedRulesToken(['read', 'write', 'deploy']))
            ->patchJson("/api/v1/applications/{$this->application->uuid}", $change)
            ->assertOk();

        expect($this->application->fresh()->docker_compose_raw)->toContain('redis:7');
    })->with([
        'docker_compose_location' => [['docker_compose_location' => '/compose.prod.yml']],
        'base_directory' => [['base_directory' => '/stack']],
    ]);

    test('a token without the deploy ability can send the stored path again', function () {
        $this->withToken(sharedRulesToken(['read', 'write']))
            ->patchJson("/api/v1/applications/{$this->application->uuid}", ['docker_compose_location' => '/docker-compose.yml', 'base_directory' => '/', 'name' => 'renamed'])
            ->assertOk();

        expect($this->application->fresh()->name)->toBe('renamed');
    });

    test('the audit log lists all fields that the API changed with the path', function () {
        fakeRemoteProcesses(['*git ls-tree*' => "services:\n  new:\n    image: redis:7\n"]);

        $this->withToken(sharedRulesToken())
            ->patchJson("/api/v1/applications/{$this->application->uuid}", ['docker_compose_location' => '/compose.prod.yml', 'name' => 'renamed'])
            ->assertOk();

        $event = AuditEvent::query()->where('event', 'api.application.updated')->sole();
        expect($event->metadata['changed_fields'])->toEqualCanonicalizing(['name', 'docker_compose_location', 'docker_compose_raw']);
    });

    test('the API does not read the repository when the path stays the same', function () {
        fakeRemoteProcesses(['*' => Process::result(errorOutput: 'Connection timed out', exitCode: 255)]);

        $this->withToken(sharedRulesToken())
            ->patchJson("/api/v1/applications/{$this->application->uuid}", ['docker_compose_location' => '/docker-compose.yml', 'base_directory' => '/', 'name' => 'renamed'])
            ->assertOk();

        expect($this->application->fresh()->name)->toBe('renamed');
    });
});

test('a scheduled task that the API stored with a short timeout stays editable in the UI', function () {
    $application = Application::factory()->create($this->placement);
    $task = ScheduledTask::create([
        'name' => 'ping', 'command' => 'true', 'frequency' => 'daily', 'timeout' => 10, 'enabled' => false,
        'application_id' => $application->id, 'team_id' => $this->team->id,
    ]);
    $this->actingAs($this->owner);

    Livewire::test(ScheduledTaskShow::class, ['resource' => $application, 'task' => $task])
        ->set('name', 'renamed')->call('submit')->assertHasNoErrors()
        ->set('timeout', 9)->call('submit')->assertDispatched('error');

    expect($task->fresh())->name->toBe('renamed')->timeout->toBe(10);
});

describe('www redirect of a service', function () {
    test('the API adds the missing domain with the port of its counterpart', function () {
        $service = sharedRulesService();
        $web = $service->applications()->first();
        $web->update(['fqdn' => 'https://example.com', 'domain_port_overrides' => ['https://example.com' => 3000]]);

        $this->withToken(sharedRulesToken())->patchJson("/api/v1/services/{$service->uuid}/applications/{$web->uuid}", ['redirect' => 'www'])->assertOk();

        expect($web->fresh())->redirect->toBe('www')->fqdn->toBe('https://example.com,https://www.example.com')
            ->and($web->fresh()->domain_port_overrides)->toEqual(['https://example.com' => 3000, 'https://www.example.com' => 3000]);
    });

    test('the API does not take the missing domain from another resource', function () {
        Application::factory()->create([...$this->placement, 'fqdn' => 'https://www.example.com']);
        $service = sharedRulesService();
        $web = $service->applications()->first();
        $web->update(['fqdn' => 'https://example.com']);

        $this->withToken(sharedRulesToken())->patchJson("/api/v1/services/{$service->uuid}/applications/{$web->uuid}", ['redirect' => 'www'])->assertConflict();

        expect($web->fresh())->redirect->not->toBe('www')->fqdn->toBe('https://example.com');
    });
});

describe('service lifecycle', function () {
    test('a member with only deploy access can restart one service container', function (string $ui) {
        $service = sharedRulesService('running:healthy');
        $web = $service->applications()->first();
        $member = User::factory()->create();
        $this->team->members()->attach($member->id, [
            'role' => 'member',
            'access' => json_encode([['scope' => 'environment', 'uuid' => $this->environment->uuid, 'levels' => ['deploy']]]),
        ]);
        $this->actingAs($member);
        session(['currentTeam' => $this->team]);

        if ($ui === 'livewire') {
            Livewire::test(ResourceCard::class, ['service' => $service, 'resource' => $web, 'parameters' => []])->call('restart')->assertDispatched('success');
        } else {
            $this->postJson(route('project.service.stack.restart', [
                'project_uuid' => $this->environment->project->uuid, 'environment_uuid' => $this->environment->uuid,
                'service_uuid' => $service->uuid, 'stack_service_uuid' => $web->uuid,
            ]))->assertOk();
        }

        Process::assertRan(fn (PendingProcess $process): bool => str_contains(remoteProcessScript($process), "docker restart 'web-{$service->uuid}'"));
    })->with(['livewire', 'svelte']);

    test('a member without deploy access cannot restart one service container', function () {
        $service = sharedRulesService('running:healthy');
        $member = User::factory()->create();
        $this->team->members()->attach($member->id, ['role' => 'member']);
        $this->actingAs($member);
        session(['currentTeam' => $this->team]);

        $this->postJson(route('project.service.stack.restart', [
            'project_uuid' => $this->environment->project->uuid, 'environment_uuid' => $this->environment->uuid,
            'service_uuid' => $service->uuid, 'stack_service_uuid' => $service->applications()->first()->uuid,
        ]))->assertForbidden();

        Process::assertNothingRan();
    });

    test('the UI does not start a service that already starts', function (string $ui) {
        $service = sharedRulesService();
        $activity = activity()->withProperties(['type_uuid' => $service->uuid, 'status' => 'in_progress'])->event('test')->log('start');
        $this->actingAs($this->owner);

        if ($ui === 'livewire') {
            Livewire::test(ServiceHeading::class, ['service' => $service, 'parameters' => []])
                ->call('start')->assertDispatched('error', 'There is a deployment in progress.');
        } else {
            $this->postJson("/resources/layout/service/{$service->uuid}/actions/start")
                ->assertOk()->assertJsonPath('toasts.0.description', 'There is a deployment in progress.');
        }

        expect(Activity::query()->where('id', '>', $activity->id)->count())->toBe(0);
    })->with(['livewire', 'svelte']);
});

describe('databases', function () {
    test('the API restarts the proxy of a public database when the port or its timeout changes', function (string $type, array $body, string $status, array $abilities, int $expectedStatus, bool $restarts) {
        if ($type === 'standalone') {
            $database = StandaloneKeydb::create([
                ...$this->placement, 'name' => 'cache', 'keydb_password' => 'password', 'image' => 'eqalpha/keydb:latest',
                'status' => $status, 'is_public' => true, 'public_port' => 16379, 'public_port_timeout' => 3600,
            ]);
            $url = "/api/v1/databases/{$database->uuid}";
        } else {
            $service = sharedRulesService();
            $database = ServiceDatabase::create([
                'name' => 'db', 'image' => 'postgres:17', 'service_id' => $service->id,
                'status' => $status, 'is_public' => true, 'public_port' => 16379, 'public_port_timeout' => 3600,
            ]);
            $url = "/api/v1/services/{$service->uuid}/databases/{$database->uuid}";
        }

        $this->withToken(sharedRulesToken($abilities))->patchJson($url, $body)->assertStatus($expectedStatus);

        $restarts ? StartDatabaseProxy::assertPushed(1) : StartDatabaseProxy::assertNotPushed();
        expect($database->fresh()->public_port)->toBe($expectedStatus === 200 ? ($body['public_port'] ?? 16379) : 16379);
    })->with(['standalone', 'service'])->with([
        'new port' => [['public_port' => 16380], 'running:healthy', ['*'], 200, true],
        'new timeout' => [['public_port_timeout' => 60], 'running:healthy', ['*'], 200, true],
        'same values' => [['public_port' => 16379, 'public_port_timeout' => 3600, 'is_public' => true], 'running:healthy', ['write'], 200, false],
        'stopped database' => [['public_port' => 16380], 'exited', ['*'], 200, false],
        'token without deploy' => [['public_port' => 16380], 'running:healthy', ['write'], 403, false],
    ]);

    test('the UI changes the KeyDB and Dragonfly password after the first start', function (string $create, string $field, string $column) {
        $database = $create($this->environment->id, $this->destination);
        $database->forceFill(['started_at' => now()])->save();

        DatabaseGeneralSettings::write($database, [$field => 'new-password']);

        expect($database->fresh()->{$column})->toBe('new-password');
    })->with([
        'KeyDB' => ['create_standalone_keydb', 'keydbPassword', 'keydb_password'],
        'Dragonfly' => ['create_standalone_dragonfly', 'dragonflyPassword', 'dragonfly_password'],
    ]);

    test('the API refuses a new KeyDB or Dragonfly password that another setting replaces', function (string $create, string $column, ?string $variable, array $body, ?string $source) {
        $database = $create($this->environment->id, $this->destination)->fresh();
        $stored = $database->{$column};
        if ($variable !== null) {
            $database->environment_variables()->create(['key' => 'REDIS_PASSWORD', 'value' => $variable]);
        }

        $response = $this->withToken(sharedRulesToken())
            ->patchJson("/api/v1/databases/{$database->uuid}", [$column => 'new-password', ...$body])
            ->assertStatus($source === null ? 200 : 422);

        expect($database->fresh()->{$column})->toBe($source === null ? 'new-password' : $stored);
        if ($source !== null) {
            expect($response->json("errors.{$column}.0"))->toContain($source);
            $this->withToken(sharedRulesToken())->patchJson("/api/v1/databases/{$database->uuid}", [$column => $stored, 'description' => 'same password'])->assertOk();
        }
    })->with([
        'KeyDB variable' => ['create_standalone_keydb', 'keydb_password', 'from-variable', [], 'REDIS_PASSWORD'],
        'KeyDB empty variable' => ['create_standalone_keydb', 'keydb_password', '', [], null],
        'KeyDB configuration' => ['create_standalone_keydb', 'keydb_password', null, ['keydb_conf' => base64_encode("requirepass secret\n")], 'requirepass'],
        'KeyDB configuration with a comment' => ['create_standalone_keydb', 'keydb_password', null, ['keydb_conf' => base64_encode("# requirepass secret\n")], null],
        'Dragonfly variable' => ['create_standalone_dragonfly', 'dragonfly_password', 'from-variable', [], 'REDIS_PASSWORD'],
        'Dragonfly without a variable' => ['create_standalone_dragonfly', 'dragonfly_password', null, [], null],
    ]);
});
