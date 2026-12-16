<?php

use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalPersistentVolume;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneCassandra;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Str;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);
    $this->team = Team::factory()->create();
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user->id, ['role' => 'owner']);
    $this->server = Server::factory()->create(['team_id' => $this->team->id, 'ip' => '203.0.113.10']);
    $this->destination = StandaloneDocker::where('server_id', $this->server->id)->first();
    $this->project = Project::factory()->create(['team_id' => $this->team->id]);
    $this->environment = Environment::factory()->create(['project_id' => $this->project->id]);
});

test('a new cassandra database gets the default image, user, and a generated password', function () {
    $database = create_standalone_cassandra($this->environment->id, $this->destination)->fresh();

    expect($database->name)->toBe('cassandra-database-'.$database->uuid)
        ->and($database->image)->toBe('cassandra:5.0')
        ->and($database->cassandra_admin_user)->toBe('cassandra')
        ->and($database->cassandra_admin_password)->toHaveLength(64)
        ->and($database->environment_id)->toBe($this->environment->id)
        ->and($database->destination_id)->toBe($this->destination->id)
        ->and($database->destination_type)->toBe($this->destination->getMorphClass())
        ->and($database->isBackupSolutionAvailable())->toBeFalse();
});

test('a new cassandra database stores its data in a named volume', function () {
    $database = create_standalone_cassandra($this->environment->id, $this->destination);

    $volumes = LocalPersistentVolume::where('resource_id', $database->id)
        ->where('resource_type', $database->getMorphClass())
        ->get(['name', 'mount_path', 'host_path'])
        ->toArray();

    expect($volumes)->toBe([
        ['name' => 'cassandra-data-'.$database->uuid, 'mount_path' => '/var/lib/cassandra', 'host_path' => null],
    ]);
});

test('a new cassandra database keeps the given name, image, and user', function () {
    $database = create_standalone_cassandra($this->environment->id, $this->destination, [
        'name' => 'my-cassandra',
        'image' => 'cassandra:4.1',
        'cassandra_admin_user' => 'admin',
    ])->fresh();

    expect($database->name)->toBe('my-cassandra')
        ->and($database->image)->toBe('cassandra:4.1')
        ->and($database->cassandra_admin_user)->toBe('admin');
});

test('cassandra connection urls use the cql port inside the network and the public port outside', function () {
    $database = create_standalone_cassandra($this->environment->id, $this->destination, [
        'cassandra_admin_user' => 'app user',
        'cassandra_admin_password' => 'p@ss/word',
        'is_public' => true,
        'public_port' => 19042,
    ])->fresh();

    expect($database->internal_db_url)->toBe("cassandra://app%20user:p%40ss%2Fword@{$database->uuid}:9042")
        ->and($database->external_db_url)->toBe('cassandra://app%20user:p%40ss%2Fword@203.0.113.10:19042');
});

test('a private cassandra database has no external url', function () {
    $database = create_standalone_cassandra($this->environment->id, $this->destination, ['public_port' => 19042])->fresh();

    expect($database->external_db_url)->toBeNull();
});

test('cassandra credentials and docker options are hidden in default serialization', function () {
    $database = create_standalone_cassandra($this->environment->id, $this->destination, [
        'custom_docker_run_options' => '--env SECRET=1',
    ])->fresh();

    expect($database->toArray())->not->toHaveKeys([
        'cassandra_admin_password',
        'custom_docker_run_options',
        'internal_db_url',
        'external_db_url',
    ]);
});

function patchCassandra(StandaloneCassandra $database, array $payload)
{
    $plainTextToken = Str::random(40);
    $token = test()->user->tokens()->create([
        'name' => 'cassandra-update-test',
        'token' => hash('sha256', $plainTextToken),
        'abilities' => ['write'],
        'team_id' => test()->team->id,
    ]);

    return test()->withHeaders(['Authorization' => 'Bearer '.$token->getKey().'|'.$plainTextToken])
        ->patchJson('/api/v1/databases/'.$database->uuid, $payload);
}

test('the api changes cassandra credentials before the first start', function () {
    $database = create_standalone_cassandra($this->environment->id, $this->destination);

    patchCassandra($database, ['cassandra_admin_user' => 'app_admin', 'cassandra_admin_password' => 'NewPassword123'])->assertOk();

    expect($database->fresh()->only(['cassandra_admin_user', 'cassandra_admin_password']))
        ->toBe(['cassandra_admin_user' => 'app_admin', 'cassandra_admin_password' => 'NewPassword123']);
});

test('the api rejects cassandra credential changes after the first start', function (string $field, string $value) {
    $database = create_standalone_cassandra($this->environment->id, $this->destination, ['started_at' => now()]);
    $before = $database->fresh()->getAttribute($field);

    patchCassandra($database, [$field => $value])
        ->assertUnprocessable()
        ->assertJsonPath("errors.{$field}.0", 'This value can only be changed before the first start.');

    expect($database->fresh()->getAttribute($field))->toBe($before);
})->with([
    'admin user' => ['cassandra_admin_user', 'app_admin'],
    'admin password' => ['cassandra_admin_password', 'NewPassword123'],
]);
