<?php

return static function (object $f, Closure $get): void {
    $project = '/api/v1/projects/'.$f->project->uuid;
    $get($project, 401, 'anonymous');
    $get($project, 403, 'deploy');
    $get($project, 404, 'foreign');
    $get('/api/v1/projects/missing', 404);
    $get($project, 200, 'project');
    $get($project, 200, 'application');
    $get($project, 200, 'member');
    $get($project, 404, 'instance');
    $get($project, 200)->assertJsonPath('uuid', $f->project->uuid);
    $get('/api/v1/servers/'.$f->server->uuid.'/resources', 200)
        ->assertJsonCount(3)
        ->assertJsonPath('0.uuid', $f->application->uuid)
        ->assertJsonPath('1.uuid', $f->database->uuid)
        ->assertJsonPath('2.uuid', $f->service->uuid);
};
