<?php

use App\Models\Environment;
use App\Models\LocalPersistentVolume;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

beforeEach(function () {
    $this->team = Team::factory()->create();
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
