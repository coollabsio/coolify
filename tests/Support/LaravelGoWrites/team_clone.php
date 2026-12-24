<?php

use App\Models\Environment;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\Server;
use App\Models\SwarmDocker;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

return [
    'fixtures' => function (object $f): void {
        foreach (Fixtures::databaseKinds() as $kind) {
            Fixtures::database($f, $kind);
        }
        $server = function (string $name, array $settings = [], array $attributes = []) use ($f): Server {
            $server = Server::factory()->create($attributes + ['uuid' => "store-$name", 'team_id' => $f->team->id, 'name' => $name, 'ip' => '10.0.1.'.strlen($name)]);
            $server->settings->forceFill($settings + ['is_reachable' => true, 'is_usable' => true, 'ssh_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f'])->save();
            $server->standaloneDockers()->sole()->forceFill(['uuid' => "$name-destination"])->save();

            return $server;
        };
        $far = $server('far', [], ['user' => 'deploy', 'private_key_id' => PrivateKey::factory()->create(['team_id' => $f->team->id])->id]);
        $server('builder', ['server_role' => 'build']);
        SwarmDocker::withoutEvents(fn () => SwarmDocker::forceCreate(['uuid' => 'far-swarm', 'name' => 'swarm', 'network' => 'swarm', 'server_id' => $far->id]));

        $database = $f->database;
        $database->tags()->attach($f->tag->id);
        $owner = ['resource_id' => $database->id, 'resource_type' => $database->getMorphClass()];
        foreach (['store-database-extra' => false, 'other-volume' => false, 'shared' => true] as $name => $external) {
            LocalPersistentVolume::forceCreate(['name' => $name, 'mount_path' => "/$name", 'is_external' => $external] + $owner);
        }
        foreach (['/data/coolify/databases/store-database/conf/a.cnf', './b.cnf', '/srv/c.cnf', '/data/coolify/databases/store-database-2/d.cnf'] as $path) {
            LocalFileVolume::create(['fs_path' => $path, 'mount_path' => '/etc/'.basename($path), 'content' => 'a = 1', 'is_directory' => false] + $owner);
        }
        $storage = fn (int $team, string $name): S3Storage => S3Storage::withoutEvents(fn () => S3Storage::forceCreate(['uuid' => $name, 'name' => $name, 'region' => 'eu', 'key' => 'k', 'secret' => 's', 'bucket' => 'b', 'endpoint' => 'https://s3.example.com', 'team_id' => $team, 'is_usable' => true]));
        $backup = ScheduledDatabaseBackup::create(['uuid' => 'store-backup', 'frequency' => '0 0 * * *', 'enabled' => true, 'save_s3' => true, 'team_id' => $f->team->id, 'database_id' => $database->id, 'database_type' => $database->getMorphClass()]);
        $backup->s3Storages()->attach([$storage($f->team->id, 'mine')->id, $storage($f->other->team->id, 'theirs')->id]);
        $database->environment_variables()->create(['key' => 'PLAIN', 'value' => 'one', 'is_multiline' => true]);
        $database->environment_variables()->create(['key' => 'TEAM', 'value' => '{{ team.SECRET }}']);
        $database->environment_variables()->create(['key' => 'LAST', 'value' => 'three']);
        $f->staging = Environment::factory()->create(['uuid' => 'store-staging', 'name' => 'staging', 'project_id' => $f->project->id]);
    },
    'run' => function (object $f, Calls $call): void {
        $url = '/api/v1/databases/store-database/clone';
        $here = ['destination_uuid' => 'store-destination'];
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'instance' => 404, 'scopedElsewhere' => 404, 'scopedResource' => 404] as $role => $status) {
            $call('POST', $url, $here, $status, $role);
        }
        $call('POST', $url, $here + ['clone_volumes' => true], 403, 'write');
        $call('POST', '/api/v1/databases/other-database/clone', $here, 404);
        $call('POST', '/api/v1/databases/missing/clone', $here, 404);
        $call('POST', '/api/v1/databases/missing/clone', [], 400);
        $call('POST', $url, null, 400);
        $call('POST', $url, '{"destination_uuid"', 400);
        foreach ([['name' => 'x'], ['destination_uuid' => 5], ['destination_uuid' => ''], $here + ['name' => 'a'], $here + ['name' => '<b>name</b>'], $here + ['name' => str_repeat('a', 256)], $here + ['name' => 5], $here + ['clone_volumes' => 'yes'], $here + ['x' => 1, 'environment_uuid' => 'y']] as $body) {
            $call('POST', $url, $body, 422);
        }
        foreach (['missing', 'other-destination', 'builder-destination'] as $destination) {
            $call('POST', $url, ['destination_uuid' => $destination], 404);
        }
        $call('POST', $url, ['destination_uuid' => 'far-destination'], 403, 'granted');

        // The clone of the token without access to the team stops at its team variable and keeps the rows before it.
        $call('POST', $url, $here, 422, 'granted');
        $name = $call('POST', $url, $here, 201, 'write')['uuid'];
        $call('POST', "/api/v1/databases/$name/clone", $here, 201);
        $call('POST', $url, $here + ['name' => 'My clone', 'clone_volumes' => false], 201);
        $call('POST', $url, $here + ['name' => null, 'clone_volumes' => '1'], 201);
        DB::table('standalone_postgresqls')->where('uuid', 'store-database')->update(['status' => 'running:healthy', 'name' => str_repeat('データ', 60).' ends here']);
        $call('POST', $url, $here + ['clone_volumes' => true], 201);

        // The external volume must exist on another server.
        $far = ['destination_uuid' => 'far-destination', 'clone_volumes' => true];
        $call->outside(ssh: [['match' => 'docker volume inspect', 'stdout' => '__COOLIFY_VOLUME_ABSENT__']]);
        $call('POST', $url, $far, 422);
        $call->outside(ssh: [['match' => 'docker volume inspect', 'stdout' => 'what']]);
        $call('POST', $url, $far, 422);
        $call->outside(ssh: [['match' => 'docker volume inspect', 'exit_code' => 1, 'stderr' => 'broken pipe on the server']]);
        $call('POST', $url, $far, 422);
        $call->outside(ssh: [['match' => 'docker volume inspect', 'stdout' => '__COOLIFY_VOLUME_PRESENT__']]);
        $call('POST', $url, $far, 201);
        $call('POST', $url, ['destination_uuid' => 'far-swarm'], 201);

        foreach (Fixtures::databaseKinds() as $kind) {
            $call('POST', "/api/v1/databases/store-$kind/clone", $here + ['clone_volumes' => true], 201);
        }
    },
];
