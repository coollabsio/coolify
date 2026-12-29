<?php

use App\Models\Environment;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\ScheduledDatabaseBackup;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\CloneCases;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

return [
    'fixtures' => function (object $f): void {
        foreach (Fixtures::databaseKinds() as $kind) {
            Fixtures::database($f, $kind);
        }
        CloneCases::servers($f);

        $database = $f->database;
        $database->tags()->attach($f->tag->id);
        $owner = ['resource_id' => $database->id, 'resource_type' => $database->getMorphClass()];
        foreach (['store-database-extra' => false, 'other-volume' => false, 'shared' => true] as $name => $external) {
            LocalPersistentVolume::forceCreate(['name' => $name, 'mount_path' => "/$name", 'is_external' => $external] + $owner);
        }
        foreach (['/data/coolify/databases/store-database/conf/a.cnf', './b.cnf', '/srv/c.cnf', '/data/coolify/databases/store-database-2/d.cnf'] as $path) {
            LocalFileVolume::create(['fs_path' => $path, 'mount_path' => '/etc/'.basename($path), 'content' => 'a = 1', 'is_directory' => false] + $owner);
        }
        $backup = ScheduledDatabaseBackup::create(['uuid' => 'store-backup', 'frequency' => '0 0 * * *', 'enabled' => true, 'save_s3' => true, 'team_id' => $f->team->id, 'database_id' => $database->id, 'database_type' => $database->getMorphClass()]);
        $backup->s3Storages()->attach([CloneCases::s3Storage($f->team->id, 'mine')->id, CloneCases::s3Storage($f->other->team->id, 'theirs')->id]);
        $database->environment_variables()->create(['key' => 'PLAIN', 'value' => 'one', 'is_multiline' => true]);
        $database->environment_variables()->create(['key' => 'TEAM', 'value' => '{{ team.SECRET }}']);
        $database->environment_variables()->create(['key' => 'LAST', 'value' => 'three']);
        $f->staging = Environment::factory()->create(['uuid' => 'store-staging', 'name' => 'staging', 'project_id' => $f->project->id]);
    },
    'run' => function (object $f, Calls $call): void {
        $url = '/api/v1/databases/store-database/clone';
        $here = ['destination_uuid' => 'store-destination'];
        CloneCases::refusals($call, 'database');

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
