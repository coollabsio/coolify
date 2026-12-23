<?php

use App\Actions\Database\StartDatabaseProxy;
use App\Actions\Docker\GetContainersStatus;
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

function publicPortTestApiHeaders(User $user, Team $team): array
{
    $plainTextToken = Str::random(40);
    $token = $user->tokens()->create([
        'name' => 'public-port-required-test',
        'token' => hash('sha256', $plainTextToken),
        'abilities' => ['*'],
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

test('a database becomes public when its public port is free', function () {
    fakeRemoteProcesses([]);
    $database = create_standalone_postgresql($this->environment->id, $this->destination);
    $database->update(['status' => 'running:healthy', 'public_port' => 15432]);

    Livewire::actingAs($this->user)->test(PostgresqlGeneral::class, ['database' => $database->fresh()])
        ->call('instantSave', true)
        ->assertDispatched('success', 'Database is now publicly accessible.');

    expect((bool) $database->fresh()->is_public)->toBeTrue();
});
