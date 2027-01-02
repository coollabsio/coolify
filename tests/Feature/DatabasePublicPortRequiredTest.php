<?php

use App\Actions\Database\StartDatabaseProxy;
use App\Actions\Database\StopDatabase;
use App\Actions\Database\StopDatabaseProxy;
use App\Actions\Docker\GetContainersStatus;
use App\Jobs\DeleteResourceJob;
use App\Livewire\Project\Database\Clickhouse\General as ClickhouseGeneral;
use App\Livewire\Project\Database\Dragonfly\General as DragonflyGeneral;
use App\Livewire\Project\Database\Keydb\General as KeydbGeneral;
use App\Livewire\Project\Database\Mariadb\General as MariadbGeneral;
use App\Livewire\Project\Database\Mongodb\General as MongodbGeneral;
use App\Livewire\Project\Database\Mysql\General as MysqlGeneral;
use App\Livewire\Project\Database\Postgresql\General as PostgresqlGeneral;
use App\Livewire\Project\Database\Redis\General as RedisGeneral;
use App\Livewire\Project\Service\Index as ServiceIndex;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Str;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    config(['app.maintenance.store' => 'array', 'cache.default' => 'array']);
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);
    Queue::fake();
    Notification::fake();

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);

    $key = PrivateKey::factory()->create(['team_id' => $this->team->id]);
    $this->server = Server::factory()->create(['team_id' => $this->team->id, 'private_key_id' => $key->id]);
    $this->server->settings()->update(['is_reachable' => true, 'is_usable' => true]);
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();
    $this->environment = Environment::factory()->create([
        'project_id' => Project::factory()->create(['team_id' => $this->team->id])->id,
    ]);
});

function publicPortTestApiHeaders(User $user, Team $team, array $abilities = ['*']): array
{
    $plainTextToken = Str::random(40);
    $token = $user->tokens()->create([
        'name' => 'public-port-required-test',
        'token' => hash('sha256', $plainTextToken),
        'abilities' => $abilities,
        'team_id' => $team->id,
    ]);

    return ['Authorization' => 'Bearer '.$token->getKey().'|'.$plainTextToken];
}

function publicPortTestServiceDatabase(object $context, array $attributes = []): ServiceDatabase
{
    $service = Service::factory()->create([
        'environment_id' => $context->environment->id,
        'server_id' => $context->server->id,
        'destination_id' => $context->destination->id,
        'destination_type' => $context->destination->getMorphClass(),
        'docker_compose_raw' => "services:\n  postgres:\n    image: postgres:17-alpine\n",
    ]);

    return ServiceDatabase::create($attributes + [
        'uuid' => (string) Str::uuid(),
        'name' => 'postgres',
        'service_id' => $service->id,
        'image' => 'postgres:17-alpine',
        'is_public' => false,
    ]);
}

function publicPortTestDatabaseEndpoint(object $context, string $endpoint, array $attributes): array
{
    if ($endpoint === 'service') {
        $database = publicPortTestServiceDatabase($context, $attributes);

        return [$database, "/api/v1/services/{$database->service->uuid}/databases/{$database->uuid}"];
    }

    $database = create_standalone_postgresql($context->environment->id, $context->destination, $attributes);

    return [$database, "/api/v1/databases/{$database->uuid}"];
}

dataset('public port API endpoints', [
    'database' => ['database'],
    'service database' => ['service'],
]);

test('a database cannot be saved as public without a public port', function (string $component, string $createDatabase) {
    fakeRemoteProcesses([]);
    $database = $createDatabase($this->environment->id, $this->destination)->fresh();

    Livewire::actingAs($this->user)->test($component, ['database' => $database])
        ->set('isPublic', true)
        ->set('publicPort', '')
        ->call('submit')
        ->assertDispatched('error', 'The Public Port is required when the database is public.')
        ->assertNotDispatched('success');

    expect((bool) $database->fresh()->is_public)->toBeFalse();
})->with([
    'postgresql' => [PostgresqlGeneral::class, 'create_standalone_postgresql'],
    'mysql' => [MysqlGeneral::class, 'create_standalone_mysql'],
    'mariadb' => [MariadbGeneral::class, 'create_standalone_mariadb'],
    'mongodb' => [MongodbGeneral::class, 'create_standalone_mongodb'],
    'redis' => [RedisGeneral::class, 'create_standalone_redis'],
    'keydb' => [KeydbGeneral::class, 'create_standalone_keydb'],
    'dragonfly' => [DragonflyGeneral::class, 'create_standalone_dragonfly'],
    'clickhouse' => [ClickhouseGeneral::class, 'create_standalone_clickhouse'],
]);

test('a public database keeps its settings when saved with its public port', function () {
    $database = create_standalone_postgresql($this->environment->id, $this->destination);
    $database->update(['is_public' => true, 'public_port' => 25432]);

    Livewire::actingAs($this->user)->test(PostgresqlGeneral::class, ['database' => $database->fresh()])
        ->set('description', 'still public')
        ->call('submit')
        ->assertDispatched('success');

    expect($database->fresh())
        ->description->toBe('still public')
        ->public_port->toBe(25432)
        ->and((bool) $database->fresh()->is_public)->toBeTrue();
});

test('a service database cannot be saved as public without a public port', function () {
    $serviceDatabase = publicPortTestServiceDatabase($this);

    Livewire::actingAs($this->user)->test(ServiceIndex::class, ['serviceApplication' => $serviceDatabase->fresh(), 'embedded' => true])
        ->set('isPublic', true)
        ->set('publicPort', '')
        ->call('submitDatabase')
        ->assertDispatched('error', 'The Public Port is required when the database is public.')
        ->assertNotDispatched('success');

    expect((bool) $serviceDatabase->fresh()->is_public)->toBeFalse();
});

test('the API does not leave a database public without a public port', function (array $stored, array $payload) {
    $database = create_standalone_postgresql($this->environment->id, $this->destination);
    $database->update($stored);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team))
        ->patchJson("/api/v1/databases/{$database->uuid}", $payload)
        ->assertUnprocessable()
        ->assertJsonValidationErrors('public_port');

    expect($database->fresh()->only(['is_public', 'public_port']))->toEqual($database->only(['is_public', 'public_port']));
})->with([
    'made public without a port' => [[], ['is_public' => true]],
    'port cleared while public' => [['is_public' => true, 'public_port' => 25432], ['public_port' => null]],
]);

test('the API updates other fields of a database stored as public without a port', function () {
    $database = create_standalone_postgresql($this->environment->id, $this->destination);
    $database->update(['is_public' => true, 'public_port' => null]);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team))
        ->patchJson("/api/v1/databases/{$database->uuid}", ['name' => 'renamed'])
        ->assertOk();

    expect($database->fresh()->name)->toBe('renamed');
});

test('the API updates other fields of a service database stored as public without a port', function () {
    $serviceDatabase = publicPortTestServiceDatabase($this, ['is_public' => true, 'public_port' => null]);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team))
        ->patchJson("/api/v1/services/{$serviceDatabase->service->uuid}/databases/{$serviceDatabase->uuid}", ['image' => 'postgres:18-alpine'])
        ->assertOk();

    expect($serviceDatabase->fresh()->image)->toBe('postgres:18-alpine');
});

test('the API still clears the public port when the database is made private', function () {
    $database = create_standalone_postgresql($this->environment->id, $this->destination);
    $database->update(['is_public' => true, 'public_port' => 25432]);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team))
        ->patchJson("/api/v1/databases/{$database->uuid}", ['is_public' => false, 'public_port' => null])
        ->assertOk();

    expect($database->fresh())
        ->public_port->toBeNull()
        ->and((bool) $database->fresh()->is_public)->toBeFalse();
});

test('the API does not clear the public port of a public service database', function () {
    $serviceDatabase = publicPortTestServiceDatabase($this, ['is_public' => true, 'public_port' => 25433]);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team))
        ->patchJson("/api/v1/services/{$serviceDatabase->service->uuid}/databases/{$serviceDatabase->uuid}", ['public_port' => null])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('public_port');

    expect($serviceDatabase->fresh()->public_port)->toBe(25433);
});

test('a stored public database without a port does not stop the status check of the server', function () {
    $public = create_standalone_postgresql($this->environment->id, $this->destination);
    $public->update(['is_public' => true, 'public_port' => null]);
    $crashed = create_standalone_postgresql($this->environment->id, $this->destination);
    $crashed->update(['status' => 'running:healthy']);

    Process::fake();
    StartDatabaseProxy::run($public->fresh());
    Process::assertNothingRan();

    $containers = collect([[
        'Name' => '/'.$public->uuid,
        'State' => ['Status' => 'running', 'Health' => ['Status' => 'healthy']],
        'RestartCount' => 0,
        'Config' => ['Labels' => [
            'coolify.managed' => 'true',
            'coolify.type' => 'database',
            'com.docker.compose.service' => $public->uuid,
        ]],
    ]]);
    GetContainersStatus::run($this->server->fresh(), $containers, null);

    expect($public->fresh()->status)->toStartWith('running')
        ->and($crashed->fresh()->status)->toStartWith('exited');
});

function fakePublicPortAlreadyInUse(): void
{
    fakeRemoteProcesses([
        '*up -d*' => Process::result(
            errorOutput: 'Error response from daemon: Bind for 0.0.0.0:15432 failed: port is already allocated',
            exitCode: 1,
        ),
    ]);
}

test('a database stays private when its public port is already in use', function (string $component, string $createDatabase) {
    fakePublicPortAlreadyInUse();
    $database = $createDatabase($this->environment->id, $this->destination);
    $database->update(['status' => 'running:healthy', 'public_port' => 15432]);

    Livewire::actingAs($this->user)->test($component, ['database' => $database->fresh()])
        ->set('isPublic', true)
        ->call('instantSave')
        ->assertDispatched('error', 'Public port 15432 is already in use on the server.')
        ->assertNotDispatched('success')
        ->set('description', 'saved after the failed attempt')
        ->call('submit');

    expect($database->fresh())
        ->description->toBe('saved after the failed attempt')
        ->and((bool) $database->fresh()->is_public)->toBeFalse();
})->with([
    'postgresql' => [PostgresqlGeneral::class, 'create_standalone_postgresql'],
    'mysql' => [MysqlGeneral::class, 'create_standalone_mysql'],
    'mariadb' => [MariadbGeneral::class, 'create_standalone_mariadb'],
    'mongodb' => [MongodbGeneral::class, 'create_standalone_mongodb'],
    'redis' => [RedisGeneral::class, 'create_standalone_redis'],
    'keydb' => [KeydbGeneral::class, 'create_standalone_keydb'],
    'dragonfly' => [DragonflyGeneral::class, 'create_standalone_dragonfly'],
    'clickhouse' => [ClickhouseGeneral::class, 'create_standalone_clickhouse'],
]);

test('a service database stays private when its public port is already in use', function () {
    fakePublicPortAlreadyInUse();
    $serviceDatabase = publicPortTestServiceDatabase($this, ['status' => 'running:healthy', 'public_port' => 15432]);

    Livewire::actingAs($this->user)->test(ServiceIndex::class, ['serviceApplication' => $serviceDatabase->fresh(), 'embedded' => true])
        ->set('isPublic', true)
        ->call('instantSave')
        ->assertDispatched('error', 'Public port 15432 is already in use on the server.')
        ->assertNotDispatched('success')
        ->call('submitDatabase');

    expect((bool) $serviceDatabase->fresh()->is_public)->toBeFalse();
});

test('a start of the proxy on a used port removes the container that Compose created', function (string $user) {
    $this->server->update(['user' => $user]);
    $scripts = [];
    $record = function (int $exitCode, string $error = '') use (&$scripts): Closure {
        return function ($process) use (&$scripts, $exitCode, $error) {
            $scripts[] = remoteProcessScript($process);

            return Process::result(errorOutput: $error, exitCode: $exitCode);
        };
    };
    fakeRemoteProcesses([
        '*up -d*' => $record(1, 'Bind for 0.0.0.0:15432 failed: port is already allocated'),
        // A failed removal changes nothing for the user.
        '*docker rm -f*' => $record(1, 'device busy'),
    ]);
    $database = create_standalone_postgresql($this->environment->id, $this->destination);
    $database->update(['status' => 'running:healthy', 'is_public' => true, 'public_port' => 15432]);

    StartDatabaseProxy::run($database->fresh());

    expect($scripts)->toHaveCount(2)
        ->and($scripts[1])->toContain('docker rm -f', "{$database->uuid}-proxy")->not->toContain('up -d')
        ->and((bool) $database->fresh()->is_public)->toBeFalse();
})->with(['root', 'ubuntu']);

test('a database becomes public when its public port is free', function () {
    fakeRemoteProcesses([]);
    $database = create_standalone_postgresql($this->environment->id, $this->destination);
    $database->update(['status' => 'running:healthy', 'public_port' => 15432]);

    Livewire::actingAs($this->user)->test(PostgresqlGeneral::class, ['database' => $database->fresh()])
        ->call('instantSave', true)
        ->assertDispatched('success', 'Database is now publicly accessible.');

    expect((bool) $database->fresh()->is_public)->toBeTrue();
});

test('the API starts or stops the database proxy for every boolean form of is_public', function (bool $storedPublic, ?int $storedPort, array $payload, bool $expectedPublic, string $job) {
    $database = create_standalone_postgresql($this->environment->id, $this->destination);
    $database->update(['status' => 'running:healthy', 'is_public' => $storedPublic, 'public_port' => $storedPort]);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team))
        ->patchJson("/api/v1/databases/{$database->uuid}", $payload)
        ->assertOk();

    expect((bool) $database->fresh()->is_public)->toBe($expectedPublic);

    if ($job === StartDatabaseProxy::class) {
        StartDatabaseProxy::assertPushed(1);
        StopDatabaseProxy::assertNotPushed();
    } else {
        StopDatabaseProxy::assertPushed(1);
        StartDatabaseProxy::assertNotPushed();
    }
})->with([
    'stops with false and request port' => [true, 25432, ['is_public' => false, 'public_port' => 25432], false, StopDatabaseProxy::class],
    'stops with false and stored port' => [true, 25432, ['is_public' => false], false, StopDatabaseProxy::class],
    'stops with 0 and request port' => [true, 25432, ['is_public' => 0, 'public_port' => 25432], false, StopDatabaseProxy::class],
    'stops with 0 and stored port' => [true, 25432, ['is_public' => 0], false, StopDatabaseProxy::class],
    'stops with "0" and request port' => [true, 25432, ['is_public' => '0', 'public_port' => 25432], false, StopDatabaseProxy::class],
    'stops with "0" and stored port' => [true, 25432, ['is_public' => '0'], false, StopDatabaseProxy::class],
    'starts with true and request port' => [false, null, ['is_public' => true, 'public_port' => 25432], true, StartDatabaseProxy::class],
    'starts with true and stored port' => [false, 25432, ['is_public' => true], true, StartDatabaseProxy::class],
    'starts with 1 and request port' => [false, null, ['is_public' => 1, 'public_port' => 25432], true, StartDatabaseProxy::class],
    'starts with 1 and stored port' => [false, 25432, ['is_public' => 1], true, StartDatabaseProxy::class],
    'starts with "1" and request port' => [false, null, ['is_public' => '1', 'public_port' => 25432], true, StartDatabaseProxy::class],
    'starts with "1" and stored port' => [false, 25432, ['is_public' => '1'], true, StartDatabaseProxy::class],
]);

test('the API queues no proxy job when the public state does not change', function (bool $storedPublic, array $payload) {
    $database = create_standalone_postgresql($this->environment->id, $this->destination);
    $database->update(['is_public' => $storedPublic, 'public_port' => 25432]);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team))
        ->patchJson("/api/v1/databases/{$database->uuid}", $payload)
        ->assertOk();

    expect((bool) $database->fresh()->is_public)->toBe($storedPublic);
    StartDatabaseProxy::assertNotPushed();
    StopDatabaseProxy::assertNotPushed();
})->with([
    'private stays private with false' => [false, ['is_public' => false]],
    'private stays private with 0' => [false, ['is_public' => 0]],
    'public stays public with 1' => [true, ['is_public' => 1]],
    'public stays public without is_public' => [true, ['name' => 'renamed']],
    'private stays private without is_public' => [false, ['name' => 'renamed']],
]);

test('the API rejects a conflicting stored port when a database is made public without a port', function () {
    $public = create_standalone_postgresql($this->environment->id, $this->destination);
    $public->update(['is_public' => true, 'public_port' => 25432]);
    $private = create_standalone_postgresql($this->environment->id, $this->destination);
    $private->update(['status' => 'running:healthy', 'is_public' => false, 'public_port' => 25432]);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team))
        ->patchJson("/api/v1/databases/{$private->uuid}", ['is_public' => true])
        ->assertStatus(400)
        ->assertJsonPath('message', 'Public port already used by another database.');

    expect($private->fresh())
        ->is_public->toBeFalse()
        ->public_port->toBe(25432);
    StartDatabaseProxy::assertNotPushed();
    StopDatabaseProxy::assertNotPushed();
});

test('the API rejects a conflicting requested port when the database stays public', function () {
    $public = create_standalone_postgresql($this->environment->id, $this->destination);
    $public->update(['is_public' => true, 'public_port' => 25432]);
    $database = create_standalone_postgresql($this->environment->id, $this->destination);
    $database->update(['is_public' => true, 'public_port' => 25433]);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team))
        ->patchJson("/api/v1/databases/{$database->uuid}", ['public_port' => 25432])
        ->assertStatus(400)
        ->assertJsonPath('message', 'Public port already used by another database.');

    expect($database->fresh()->public_port)->toBe(25433);
});

test('the API skips the public port conflict check when only other fields change', function () {
    $public = create_standalone_postgresql($this->environment->id, $this->destination);
    $public->update(['is_public' => true, 'public_port' => 25432]);
    $private = create_standalone_postgresql($this->environment->id, $this->destination);
    $private->update(['is_public' => false, 'public_port' => 25432]);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team))
        ->patchJson("/api/v1/databases/{$private->uuid}", ['name' => 'renamed'])
        ->assertOk();

    expect($private->fresh())
        ->name->toBe('renamed')
        ->is_public->toBeFalse();
    StartDatabaseProxy::assertNotPushed();
    StopDatabaseProxy::assertNotPushed();
});

test('the API restarts the proxy once when the public port of a public database changes', function (string $endpoint) {
    [$database, $url] = publicPortTestDatabaseEndpoint($this, $endpoint, ['status' => 'running:healthy', 'is_public' => true, 'public_port' => 25432]);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team))
        ->patchJson($url, ['public_port' => 25433])
        ->assertOk();

    expect($database->fresh()->public_port)->toBe(25433);
    StartDatabaseProxy::assertPushed(1);
    StopDatabaseProxy::assertNotPushed();
})->with('public port API endpoints');

test('the API restarts the proxy once when the public port timeout of a public database changes', function (string $endpoint) {
    [$database, $url] = publicPortTestDatabaseEndpoint($this, $endpoint, ['status' => 'running:healthy', 'is_public' => true, 'public_port' => 25432, 'public_port_timeout' => 60]);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team))
        ->patchJson($url, ['public_port_timeout' => 120])
        ->assertOk();

    expect($database->fresh()->public_port_timeout)->toBe(120);
    StartDatabaseProxy::assertPushed(1);
    StopDatabaseProxy::assertNotPushed();
})->with('public port API endpoints');

test('the API queues no proxy job when a public port or timeout keeps its stored value', function (string $endpoint, array $payload) {
    [$database, $url] = publicPortTestDatabaseEndpoint($this, $endpoint, ['is_public' => true, 'public_port' => 25432, 'public_port_timeout' => 60]);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team))
        ->patchJson($url, $payload)
        ->assertOk();

    expect($database->fresh()->public_port)->toBe(25432);
    StartDatabaseProxy::assertNotPushed();
    StopDatabaseProxy::assertNotPushed();
})->with('public port API endpoints')->with([
    'same port as integer' => [['public_port' => 25432]],
    'same port as string' => [['public_port' => '25432']],
    'same timeout as string' => [['public_port_timeout' => '60']],
]);

test('the API queues no proxy job when the public port of a private database changes', function (string $endpoint) {
    [$database, $url] = publicPortTestDatabaseEndpoint($this, $endpoint, ['is_public' => false, 'public_port' => 25432]);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team))
        ->patchJson($url, ['public_port' => 25433])
        ->assertOk();

    expect($database->fresh()->public_port)->toBe(25433);
    StartDatabaseProxy::assertNotPushed();
    StopDatabaseProxy::assertNotPushed();
})->with('public port API endpoints');

test('a write-only token cannot change the public port or timeout of a public database', function (string $endpoint, array $payload) {
    [$database, $url] = publicPortTestDatabaseEndpoint($this, $endpoint, ['is_public' => true, 'public_port' => 25432, 'public_port_timeout' => 60]);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team, ['read', 'write']))
        ->patchJson($url, $payload)
        ->assertForbidden()
        ->assertJsonPath('message', 'Missing required permissions: deploy. Changing the public port or timeout of a public database restarts its proxy on the server, so it needs a token with the deploy permission.');

    expect($database->fresh())
        ->public_port->toBe(25432)
        ->public_port_timeout->toBe(60);
    StartDatabaseProxy::assertNotPushed();
    StopDatabaseProxy::assertNotPushed();
})->with('public port API endpoints')->with([
    'port' => [['public_port' => 25433]],
    'timeout' => [['public_port_timeout' => 120]],
]);

test('a write-only token can send unchanged public port and timeout values', function (string $endpoint) {
    [$database, $url] = publicPortTestDatabaseEndpoint($this, $endpoint, ['is_public' => true, 'public_port' => 25432, 'public_port_timeout' => 60]);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team, ['read', 'write']))
        ->patchJson($url, ['public_port' => '25432', 'public_port_timeout' => 60, 'description' => 'unchanged proxy'])
        ->assertOk();

    expect($database->fresh()->description)->toBe('unchanged proxy');
    StartDatabaseProxy::assertNotPushed();
    StopDatabaseProxy::assertNotPushed();
})->with('public port API endpoints');

test('the API makes only a running database public', function (string $endpoint, string $status, bool $allowed) {
    [$database, $url] = publicPortTestDatabaseEndpoint($this, $endpoint, ['status' => $status, 'is_public' => false, 'public_port' => 25432]);

    $response = $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team))->patchJson($url, ['is_public' => true]);

    if ($allowed) {
        $response->assertOk();
    } else {
        $response->assertUnprocessable()->assertJsonPath('errors.is_public.0', 'Database must be started to be publicly accessible.');
    }
    expect((bool) $database->fresh()->is_public)->toBe($allowed);
    StartDatabaseProxy::assertPushed($allowed ? 1 : 0);
})->with('public port API endpoints')->with([
    'stopped' => ['exited', false],
    'running' => ['running:healthy', true],
]);

test('the API keeps a stopped public database public when the request repeats the value', function (string $endpoint) {
    [$database, $url] = publicPortTestDatabaseEndpoint($this, $endpoint, ['status' => 'exited', 'is_public' => true, 'public_port' => 25432]);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team))
        ->patchJson($url, ['is_public' => true, 'description' => 'changed'])
        ->assertOk();

    expect($database->fresh()->description)->toBe('changed');
    StartDatabaseProxy::assertNotPushed();
})->with('public port API endpoints');

test('the API rejects a public port used by a database of another type with the same id', function () {
    $postgresql = create_standalone_postgresql($this->environment->id, $this->destination, ['is_public' => true, 'public_port' => 25432]);
    $mysql = create_standalone_mysql($this->environment->id, $this->destination, ['is_public' => true, 'public_port' => 25433]);
    expect($mysql->id)->toBe($postgresql->id);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team))
        ->patchJson("/api/v1/databases/{$mysql->uuid}", ['public_port' => 25432])
        ->assertStatus(400)
        ->assertJsonPath('message', 'Public port already used by another database.');

    expect($mysql->fresh()->public_port)->toBe(25433);
    StartDatabaseProxy::assertNotPushed();
    StopDatabaseProxy::assertNotPushed();
});

test('the API rejects a public port used by a public service database on the same server', function () {
    publicPortTestServiceDatabase($this, ['is_public' => true, 'public_port' => 25432]);
    $database = create_standalone_postgresql($this->environment->id, $this->destination, ['is_public' => true, 'public_port' => 25433]);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team))
        ->patchJson("/api/v1/databases/{$database->uuid}", ['public_port' => 25432])
        ->assertStatus(400)
        ->assertJsonPath('message', 'Public port already used by another database.');

    expect($database->fresh()->public_port)->toBe(25433);
    StartDatabaseProxy::assertNotPushed();
    StopDatabaseProxy::assertNotPushed();
});

test('the API does not treat a public port as a conflict with itself', function (string $endpoint) {
    [$database, $url] = publicPortTestDatabaseEndpoint($this, $endpoint, ['is_public' => true, 'public_port' => 25432]);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team))
        ->patchJson($url, ['public_port' => 25432, 'description' => 'still the same port'])
        ->assertOk();

    expect($database->fresh())
        ->public_port->toBe(25432)
        ->description->toBe('still the same port');
    StartDatabaseProxy::assertNotPushed();
    StopDatabaseProxy::assertNotPushed();
})->with('public port API endpoints');

test('the API renames a public database that shares its stored port with another database', function (string $endpoint) {
    create_standalone_mysql($this->environment->id, $this->destination, ['is_public' => true, 'public_port' => 25432]);
    [$database, $url] = publicPortTestDatabaseEndpoint($this, $endpoint, ['is_public' => true, 'public_port' => 25432]);

    $this->withHeaders(publicPortTestApiHeaders($this->user, $this->team))
        ->patchJson($url, ['description' => 'still editable'])
        ->assertOk();

    expect($database->fresh()->description)->toBe('still editable');
})->with('public port API endpoints');

/**
 * @return ArrayObject<int, string> the names of the containers that the server is told to remove
 */
function recordRemovedContainers(): ArrayObject
{
    $removed = new ArrayObject;
    fakeRemoteProcesses(['*' => function ($process) use ($removed) {
        preg_match_all('/docker rm -f [\'"\\\\]*([\w-]+)/', remoteProcessScript($process), $matches);
        foreach ($matches[1] as $container) {
            $removed->append($container);
        }

        return Process::result();
    }]);

    return $removed;
}

test('a stop or delete of a database removes its proxy, also when the database is private', function (bool $isPublic, Closure $act) {
    $removed = recordRemovedContainers();
    $database = create_standalone_postgresql($this->environment->id, $this->destination);
    $database->update(['status' => 'running:healthy', 'is_public' => $isPublic, 'public_port' => 25432]);

    $act($database->fresh());

    expect($removed->getArrayCopy())->toBe(["{$database->uuid}-proxy", $database->uuid]);
})->with(['public' => true, 'private' => false])->with([
    'stop' => [fn ($database) => expect(StopDatabase::run($database, dockerCleanup: false))->toBeNull()],
    'delete' => [fn ($database) => (new DeleteResourceJob($database, dockerCleanup: false))->handle()],
]);

test('a stop of a SQLite database, which has no proxy, removes only its container', function () {
    $removed = recordRemovedContainers();
    $database = create_standalone_sqlite($this->environment->id, $this->destination);

    expect(StopDatabase::run($database->fresh(), dockerCleanup: false))->toBeNull()
        ->and($removed->getArrayCopy())->toBe([$database->uuid]);
});
