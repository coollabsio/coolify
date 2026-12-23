<?php

use App\Models\Application;
use App\Models\Project;
use Tests\Support\LaravelGoExtendedDatabase;

return static function (object $f, Closure $get): void {
    $path = '/api/v1/resources';
    $get($path, 401, 'anonymous');
    $get($path, 403, 'deploy');
    $get($path, 200, 'instance')->assertExactJson([]);
    $get($path, 200, 'server')->assertExactJson([]);
    $get($path, 200)->assertJsonCount(3)
        ->assertJsonPath('0.uuid', $f->application->uuid)
        ->assertJsonPath('1.uuid', $f->service->uuid)
        ->assertJsonPath('2.uuid', $f->database->uuid)
        ->assertJsonMissingPath('2.postgres_password');
    $get($path, 200, 'sensitive')->assertJsonStructure(['2' => ['postgres_password']]);
    $get($path, 200, 'member')->assertJsonMissingPath('2.postgres_password');
    $get($path, 200, 'root')->assertJsonStructure(['2' => ['postgres_password']]);
    $get($path, 200, 'foreign')->assertJsonCount(3)->assertJsonPath('0.uuid', $f->other->application->uuid);

    $project = Project::factory()->create(['team_id' => $f->team->id]);
    $location = [
        'environment_id' => $project->environments()->sole()->id,
        'destination_id' => $f->destination->id,
        'destination_type' => $f->destination->getMorphClass(),
    ];
    $application = Application::factory()->create($location + ['name' => 'aaa-app']);
    LaravelGoExtendedDatabase::seedOtherEngines($location);
    $get($path, 200)->assertJsonCount(13)
        ->assertJsonPath('1.uuid', $application->uuid)
        ->assertJsonPath('1.laravel_through_key', $project->id)
        ->assertJsonPath('4.type', 'standalone-redis')
        ->assertJsonPath('12.type', 'standalone-sqlite');
    $get($path, 200, 'sensitive');
    $get($path, 200, 'project')->assertJsonCount(3);
    $get($path, 200, 'application')->assertJsonCount(1)->assertJsonPath('0.uuid', $f->application->uuid);
};
