<?php

return static function (object $f, Closure $get): void {
    $base = '/api/v1/projects/'.$f->project->uuid.'/';
    $path = $base.$f->environment->uuid;
    $get($path, 401, 'anonymous');
    $get($path, 403, 'deploy');
    $get($path, 404, 'foreign')->assertJsonPath('message', 'Project not found.');
    $get($base.$f->other->environment->uuid, 404)->assertJsonPath('message', 'Environment not found.');
    $get('/api/v1/projects/0/production', 422)->assertJsonPath('message', 'UUID is required.');
    $get($base.'0', 422)->assertJsonPath('message', 'Environment name or UUID is required.');

    // A name collision must not redirect a UUID lookup to another environment.
    $f->project->environments()->create(['name' => 'collision']);
    $staging = $f->project->environments()->create(['name' => 'QA staging', 'uuid' => 'collision']);
    $get($base.'collision', 200)->assertJsonPath('uuid', $staging->uuid);
    $get($base.rawurlencode($staging->name), 200)
        ->assertJsonPath('uuid', $staging->uuid)
        ->assertJsonCount(0, 'applications')
        ->assertJsonCount(0, 'services');
    $get($base.$staging->uuid, 404, 'application');
    $get($path, 200, 'application')
        ->assertJsonPath('applications.0.uuid', $f->application->uuid)
        ->assertJsonCount(0, 'postgresqls')
        ->assertJsonCount(0, 'services');

    $get($base.$f->environment->name, 200)
        ->assertJsonPath('applications.0.uuid', $f->application->uuid)
        ->assertJsonPath('services.0.uuid', $f->service->uuid)
        ->assertJsonPath('postgresqls.0.uuid', $f->database->uuid)
        ->assertJsonMissingPath('postgresqls.0.postgres_password');
    $get($path, 200, 'sensitive')
        ->assertJsonStructure(['postgresqls' => [['postgres_password']]])
        ->assertJsonMissingPath('applications.0.destination.server.settings.logdrain_config')
        ->assertJsonMissingPath('services.0.server.settings.sentinel_token')
        ->assertJsonMissingPath('postgresqls.0.destination.server.settings.sentinel_token')
        ->assertJsonMissingPath('postgresqls.0.runtime_environment_variables');
};
