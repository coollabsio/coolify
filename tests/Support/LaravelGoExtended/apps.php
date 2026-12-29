<?php

use App\Models\LocalFileVolume;

return static function (object $f, Closure $get): void {
    $base = '/api/v1/applications';
    $path = $base.'/'.$f->application->uuid;
    $get($base, 401, 'anonymous');
    $get($base, 403, 'deploy');
    $get($base.'?page=0&per_page=101', 422);
    $get($base.'?name[]=invalid', 422);
    $get($base.'?server_uuid='.$f->other->server->uuid, 200)->assertExactJson([]);
    $get($base.'?environment_uuid='.$f->environment->uuid.'&project_uuid='.$f->project->uuid.'&page=1&per_page=1', 200)
        ->assertJsonPath('0.uuid', $f->application->uuid)
        ->assertHeader('X-Total-Count', '1');
    $get($base.'?name=%25', 200)->assertExactJson([]);
    $get($base.'?status=EXITED', 200)->assertJsonCount(1);
    $get($base, 200, 'sensitive');
    $get($path, 200, 'application')->assertJsonMissingPath('manual_webhook_secret_github');
    $get($path, 200, 'root')->assertJsonMissingPath('git_https_password');
    $get($path, 200, 'member')->assertJsonMissingPath('destination.server.settings.sentinel_token');
    $get($base.'/0', 400);
    $get($path, 404, 'foreign');
    $get($path.'/destinations', 404, 'foreign');
    $get($path.'/destinations', 200)
        ->assertJsonPath('0.server_uuid', $f->server->uuid)
        ->assertJsonPath('0.is_primary', true);
    $get($path.'/storages', 404, 'foreign');
    $f->application->persistentStorages()->create(['name' => 'example', 'mount_path' => '/mnt/example']);
    LocalFileVolume::withoutEvents(fn () => $f->application->fileStorages()->forceCreate([
        'uuid' => 'appfile', 'fs_path' => './example', 'mount_path' => '/mnt/config', 'content' => 'fixture',
    ]));
    $get($path.'/storages', 200)->assertJsonMissingPath('file_storages.0.content');
    $get($path.'/storages', 200, 'sensitive')->assertJsonPath('file_storages.0.content', 'fixture');
};
