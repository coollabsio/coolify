<?php

use App\Models\LocalFileVolume;
use Spatie\Activitylog\Models\Activity;
use Tests\Support\LaravelGoExtendedDatabase;

return static function (object $f, Closure $get): void {
    $base = '/api/v1/databases';
    $path = $base.'/'.$f->database->uuid;
    $get($base, 401, 'anonymous');
    $get($base, 403, 'deploy');
    $get($base.'?page=0&per_page=101', 422);
    $get($base.'?name[]=invalid', 422);
    $get($base.'?project_uuid='.$f->other->project->uuid, 200)->assertExactJson([]);
    $get($base.'?server_uuid='.$f->other->server->uuid, 200)->assertExactJson([]);
    $get($base.'?name=%25', 200)->assertExactJson([]);
    $get($base.'?name=STORE&status=EXITED&environment_uuid='.$f->environment->uuid.'&page=1&per_page=1', 200)
        ->assertHeader('X-Total-Count', '1')
        ->assertJsonPath('0.uuid', $f->database->uuid)
        ->assertJsonMissingPath('0.postgres_password');
    $get($base.'?server_uuid='.$f->server->uuid, 200)->assertJsonCount(1);
    $get($base, 200, 'sensitive');
    $get($path, 404, 'foreign');
    $get($base.'/missing', 404);
    $get($path, 200, 'member')->assertJsonMissingPath('internal_db_url');
    $get($path, 200, 'root')->assertJsonStructure(['internal_db_url', 'postgres_password']);
    $get($path, 200)->assertJsonMissingPath('id')->assertJsonPath('database_type', 'standalone-postgresql');
    LocalFileVolume::withoutEvents(fn () => $f->database->fileStorages()->forceCreate([
        'uuid' => 'dbfile', 'fs_path' => './database', 'mount_path' => '/mnt/config', 'content' => 'fixture',
    ]));
    $get($path.'/storages', 404, 'foreign');
    $get($path.'/storages', 200)->assertJsonMissingPath('file_storages.0.content');
    $get($path.'/storages', 200, 'sensitive')->assertJsonPath('file_storages.0.content', 'fixture');
    $activity = Activity::create([
        'log_name' => 'default',
        'description' => json_encode([['order' => 1, 'output' => 'restored', 'type' => 'stdout']]),
        'properties' => ['team_id' => $f->team->id, 'type_uuid' => $f->database->uuid, 'operation' => 'database_import', 'status' => 'finished', 'exitCode' => 0],
    ]);
    $get($path.'/imports/'.$activity->id, 200)->assertJsonPath('output', null)->assertJsonPath('exit_code', 0);
    $get($path.'/imports/'.$activity->id, 404, 'foreign');
    $get($path.'/imports/'.($activity->id + 1), 404);

    LaravelGoExtendedDatabase::seedOtherEngines([
        'environment_id' => $f->environment->id,
        'destination_id' => $f->destination->id,
        'destination_type' => $f->destination->getMorphClass(),
    ]);
    $get($base, 200)->assertJsonCount(10);
    $get($base, 200, 'sensitive')->assertJsonCount(10);
};
