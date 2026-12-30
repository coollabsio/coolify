<?php

use App\Actions\Database\StartDatabaseProxy;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Str;
use Lorisleiva\Actions\Decorators\JobDecorator;

uses(RefreshDatabase::class);

beforeEach(function () {
    config(['app.maintenance.driver' => 'file', 'cache.default' => 'array']);
    InstanceSettings::unguarded(fn () => InstanceSettings::firstOrCreate(['id' => 0], ['is_api_enabled' => true]));
    Server::flushIdentityMap();

    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    session(['currentTeam' => $this->team]);

    $this->server = Server::factory()->create(['team_id' => $this->team->id]);
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->firstOrFail();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);

    Queue::fake();
});

function parityDatabaseApiHeaders(User $user, int $teamId, array $abilities = ['write', 'deploy']): array
{
    $plainTextToken = Str::random(40);
    $token = $user->tokens()->create([
        'name' => 'parity-database-api-test',
        'token' => hash('sha256', $plainTextToken),
        'abilities' => $abilities,
        'team_id' => $teamId,
    ]);

    return ['Authorization' => 'Bearer '.$token->getKey().'|'.$plainTextToken];
}

function parityDatabaseApiCreatePayload(object $test, array $overrides = []): array
{
    return array_merge([
        'name' => 'par-b-database',
        'project_uuid' => $test->project->uuid,
        'environment_uuid' => $test->environment->uuid,
        'server_uuid' => $test->server->uuid,
    ], $overrides);
}

function parityDatabaseApiPostgres(object $test, array $attributes = []): StandalonePostgresql
{
    return create_standalone_postgresql($test->environment->id, $test->destination, array_merge([
        'name' => 'par-b-database',
        'status' => 'exited',
    ], $attributes));
}

test('API rejects invalid resource limits on create and update', function (string $method, string $field, mixed $value) {
    $headers = parityDatabaseApiHeaders($this->user, $this->team->id);

    if ($method === 'create') {
        $this->withHeaders($headers)
            ->postJson('/api/v1/databases/postgresql', parityDatabaseApiCreatePayload($this, [$field => $value]))
            ->assertUnprocessable()
            ->assertJsonValidationErrors($field);

        expect(StandalonePostgresql::query()->count())->toBe(0);

        return;
    }

    $database = parityDatabaseApiPostgres($this);
    $before = $database->fresh()->getAttribute($field);

    $this->withHeaders($headers)
        ->patchJson("/api/v1/databases/{$database->uuid}", [$field => $value])
        ->assertUnprocessable()
        ->assertJsonValidationErrors($field);

    expect($database->fresh()->getAttribute($field))->toBe($before);
})->with([
    'create memory' => ['create', 'limits_memory', 'lots'],
    'create swappiness' => ['create', 'limits_memory_swappiness', 500],
    'update memory' => ['update', 'limits_memory', 'lots'],
    'update swappiness' => ['update', 'limits_memory_swappiness', 500],
]);

test('API creates a public database that starts later', function () {
    $this->withHeaders(parityDatabaseApiHeaders($this->user, $this->team->id))
        ->postJson('/api/v1/databases/postgresql', parityDatabaseApiCreatePayload($this, [
            'is_public' => true,
            'public_port' => 25432,
            'instant_deploy' => false,
        ]))
        ->assertCreated();

    expect((bool) StandalonePostgresql::query()->sole()->is_public)->toBeTrue();
});

test('API creates a public database with instant_deploy', function () {
    $this->withHeaders(parityDatabaseApiHeaders($this->user, $this->team->id))
        ->postJson('/api/v1/databases/postgresql', parityDatabaseApiCreatePayload($this, [
            'is_public' => true,
            'public_port' => 25432,
            'instant_deploy' => true,
        ]))
        ->assertCreated();

    expect((bool) StandalonePostgresql::query()->sole()->is_public)->toBeTrue();
});

test('API rejects making a stopped database public', function () {
    $database = parityDatabaseApiPostgres($this, [
        'status' => 'exited',
        'is_public' => false,
        'public_port' => 25432,
    ]);

    $this->withHeaders(parityDatabaseApiHeaders($this->user, $this->team->id))
        ->patchJson("/api/v1/databases/{$database->uuid}", ['is_public' => true])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('is_public')
        ->assertJsonPath('errors.is_public.0', 'Database must be started to be publicly accessible.');

    expect((bool) $database->fresh()->is_public)->toBeFalse();
    Queue::assertNothingPushed();
});

test('API checks a stored public port for collisions before making a database public', function () {
    parityDatabaseApiPostgres($this, [
        'status' => 'running:healthy',
        'is_public' => true,
        'public_port' => 25432,
    ]);
    $database = parityDatabaseApiPostgres($this, [
        'status' => 'running:healthy',
        'is_public' => false,
        'public_port' => 25432,
    ]);

    $this->withHeaders(parityDatabaseApiHeaders($this->user, $this->team->id))
        ->patchJson("/api/v1/databases/{$database->uuid}", ['is_public' => true])
        ->assertStatus(400)
        ->assertJsonPath('message', 'Public port already used by another database.');

    expect((bool) $database->fresh()->is_public)->toBeFalse();
    Queue::assertNothingPushed();
});

test('API starts the proxy when a running database with a stored port is made public', function () {
    $database = parityDatabaseApiPostgres($this, [
        'status' => 'running:healthy',
        'is_public' => false,
        'public_port' => 25432,
    ]);

    $this->withHeaders(parityDatabaseApiHeaders($this->user, $this->team->id))
        ->patchJson("/api/v1/databases/{$database->uuid}", ['is_public' => true])
        ->assertOk();

    expect((bool) $database->fresh()->is_public)->toBeTrue();
    Queue::assertPushed(JobDecorator::class, fn ($decorator) => $decorator->getAction()::class === StartDatabaseProxy::class);
});

test('API checks a changed public port of a public database for collisions', function () {
    parityDatabaseApiPostgres($this, [
        'status' => 'running:healthy',
        'is_public' => true,
        'public_port' => 25435,
    ]);
    $database = parityDatabaseApiPostgres($this, [
        'status' => 'running:healthy',
        'is_public' => true,
        'public_port' => 25434,
    ]);

    $this->withHeaders(parityDatabaseApiHeaders($this->user, $this->team->id))
        ->patchJson("/api/v1/databases/{$database->uuid}", ['public_port' => 25435])
        ->assertStatus(400)
        ->assertJsonPath('message', 'Public port already used by another database.');

    expect($database->fresh()->public_port)->toBe(25434);
});

test('API accepts public ports from 1 to 65535 on create and update', function (int $port) {
    $headers = parityDatabaseApiHeaders($this->user, $this->team->id);

    $response = $this->withHeaders($headers)
        ->postJson('/api/v1/databases/postgresql', parityDatabaseApiCreatePayload($this, [
            'public_port' => $port,
        ]))
        ->assertCreated();

    expect(StandalonePostgresql::whereUuid($response->json('uuid'))->value('public_port'))->toBe($port);

    $database = parityDatabaseApiPostgres($this, [
        'status' => 'running:healthy',
        'is_public' => true,
        'public_port' => 25432,
    ]);

    $this->withHeaders($headers)
        ->patchJson("/api/v1/databases/{$database->uuid}", ['public_port' => $port])
        ->assertOk();

    expect($database->fresh()->public_port)->toBe($port);
})->with([1, 80, 1023, 65535]);

test('API rejects public ports outside 1 to 65535 on create and update', function (int $port) {
    $headers = parityDatabaseApiHeaders($this->user, $this->team->id);

    $this->withHeaders($headers)
        ->postJson('/api/v1/databases/postgresql', parityDatabaseApiCreatePayload($this, [
            'public_port' => $port,
        ]))
        ->assertUnprocessable()
        ->assertJsonValidationErrors('public_port');

    expect(StandalonePostgresql::query()->count())->toBe(0);

    $database = parityDatabaseApiPostgres($this, [
        'status' => 'running:healthy',
        'is_public' => true,
        'public_port' => 25432,
    ]);

    $this->withHeaders($headers)
        ->patchJson("/api/v1/databases/{$database->uuid}", ['public_port' => $port])
        ->assertUnprocessable()
        ->assertJsonValidationErrors('public_port');

    expect($database->fresh()->public_port)->toBe(25432);
})->with([0, 65536]);

test('API database clone copies the secret manager links', function () {
    $source = parityDatabaseApiPostgres($this);
    $token = IntegrationToken::factory()->create([
        'team_id' => $this->team->id,
        'provider' => 'vault',
        'capabilities' => ['secrets'],
        'metadata' => ['base_url' => 'https://vault.example.com'],
    ]);
    $source->secretManagerLink()->create([
        'integration_token_id' => $token->id,
        'settings' => ['mount' => 'secret', 'path' => 'db'],
    ]);

    $this->withHeaders(parityDatabaseApiHeaders($this->user, $this->team->id, ['write']))
        ->postJson("/api/v1/databases/{$source->uuid}/clone", [
            'destination_uuid' => $this->destination->uuid,
            'name' => 'par-b-clone',
        ])
        ->assertCreated();

    $clone = StandalonePostgresql::query()->whereKeyNot($source->id)->sole();
    $link = $clone->secretManagerLink()->first();

    expect($link)->not->toBeNull()
        ->and($link->integration_token_id)->toBe($token->id)
        ->and($link->settings)->toBe(['mount' => 'secret', 'path' => 'db']);
});

test('API rejects changing database credentials after the first start', function (string $create, string $field, string $value) {
    $database = $create($this->environment->id, $this->destination, [
        'name' => 'par-b-credentials',
        'started_at' => now(),
    ]);
    $before = $database->fresh()->getAttribute($field);

    $this->withHeaders(parityDatabaseApiHeaders($this->user, $this->team->id))
        ->patchJson("/api/v1/databases/{$database->uuid}", [$field => $value])
        ->assertUnprocessable()
        ->assertJsonPath("errors.{$field}.0", 'This value can only be changed before the first start.');

    expect($database->fresh()->getAttribute($field))->toBe($before);
})->with([
    'clickhouse admin user' => ['create_standalone_clickhouse', 'clickhouse_admin_user', 'changeduser'],
    'clickhouse admin password' => ['create_standalone_clickhouse', 'clickhouse_admin_password', 'ChangedPassword123'],
]);

test('API accepts the stored credentials again after the first start', function (string $create, string $field) {
    $database = $create($this->environment->id, $this->destination, ['name' => 'par-b-credentials', 'started_at' => now()]);

    $this->withHeaders(parityDatabaseApiHeaders($this->user, $this->team->id))
        ->patchJson("/api/v1/databases/{$database->uuid}", [$field => $database->fresh()->getAttribute($field), 'description' => 'changed'])
        ->assertOk();

    expect($database->fresh()->description)->toBe('changed');
})->with([
    'clickhouse admin password' => ['create_standalone_clickhouse', 'clickhouse_admin_password'],
]);

test('API still changes database credentials before the first start', function (string $create, string $field, string $value) {
    $database = $create($this->environment->id, $this->destination, ['name' => 'par-b-credentials']);

    $this->withHeaders(parityDatabaseApiHeaders($this->user, $this->team->id))
        ->patchJson("/api/v1/databases/{$database->uuid}", [$field => $value])
        ->assertOk();

    expect($database->fresh()->getAttribute($field))->toBe($value);
})->with([
    'clickhouse admin user' => ['create_standalone_clickhouse', 'clickhouse_admin_user', 'beforeuser'],
    'clickhouse admin password' => ['create_standalone_clickhouse', 'clickhouse_admin_password', 'BeforePassword123'],
    'keydb password' => ['create_standalone_keydb', 'keydb_password', 'BeforePassword123'],
    'dragonfly password' => ['create_standalone_dragonfly', 'dragonfly_password', 'BeforePassword123'],
]);

test('API changes the KeyDB and Dragonfly password after the first start, because each start sets it', function (string $create, string $field) {
    $database = $create($this->environment->id, $this->destination, ['name' => 'par-b-credentials', 'started_at' => now()]);

    $this->withHeaders(parityDatabaseApiHeaders($this->user, $this->team->id))
        ->patchJson("/api/v1/databases/{$database->uuid}", [$field => 'ChangedPassword123'])
        ->assertOk();

    expect($database->fresh()->getAttribute($field))->toBe('ChangedPassword123');
})->with([
    'keydb' => ['create_standalone_keydb', 'keydb_password'],
    'dragonfly' => ['create_standalone_dragonfly', 'dragonfly_password'],
]);

test('API rejects a public port that is not a number when it creates a public database', function () {
    $this->withHeaders(parityDatabaseApiHeaders($this->user, $this->team->id))
        ->postJson('/api/v1/databases/postgresql', parityDatabaseApiCreatePayload($this, ['is_public' => true, 'public_port' => 'abc']))
        ->assertUnprocessable()
        ->assertJsonValidationErrors('public_port');
});
