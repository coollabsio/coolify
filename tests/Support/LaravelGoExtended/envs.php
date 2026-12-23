<?php

use App\Models\EnvironmentVariable;
use App\Models\SharedEnvironmentVariable;

return static function (object $f, Closure $get): void {
    $project = "/api/v1/projects/{$f->project->uuid}";
    $environment = "$project/environments/{$f->environment->uuid}";
    foreach ([
        'team' => ['/api/v1/team/envs', []],
        'project' => ["$project/envs", ['project_id' => $f->project->id]],
        'environment' => ["$environment/envs", ['environment_id' => $f->environment->id]],
        'server' => ["/api/v1/servers/{$f->server->uuid}/envs", ['server_id' => $f->server->id]],
    ] as $type => [$path, $scope]) {
        foreach ([false, true] as $locked) {
            SharedEnvironmentVariable::create($scope + [
                'team_id' => $f->team->id,
                'type' => $type,
                'key' => $locked ? 'PILOT_LOCKED' : 'PILOT_PUBLIC',
                'value' => $locked ? 'blocked' : "test-$type",
                'is_shown_once' => $locked,
            ]);
        }
        $get($path, 200)->assertJsonMissingPath('0.value');
        $get($path, 200, 'sensitive')->assertJsonFragment(['value' => "test-$type"])->assertJsonMissing(['value' => 'blocked']);
        if ($type !== 'team') {
            $get($path, 404, 'foreign');
        }
    }
    $get("$project/environments/{$f->environment->name}/envs", 200, 'root');
    $get("$project/environments/unknown/envs", 404);
    $get("$project/envs", 401, 'anonymous');
    $get("$project/envs", 403, 'write');
    $get("$project/envs", 403, 'application');
    $get("$environment/envs", 403, 'application');
    $get("$project/envs", 200, 'project');
    $get('/api/v1/team/envs', 403, 'project');
    $get("/api/v1/servers/{$f->server->uuid}/envs", 403, 'server');

    foreach (['applications' => $f->application, 'databases' => $f->database, 'services' => $f->service] as $kind => $resource) {
        app('auth')->forgetGuards();
        auth()->setUser($f->user);
        $path = "/api/v1/$kind/{$resource->uuid}/envs";
        foreach ([
            ['RAILPACK_PILOT', 'demo', false],
            ['PILOT_REF', '{{project.PILOT_PUBLIC}}', false],
            ['PILOT_NESTED', '{{team.PILOT_PUBLIC}}/{{ environment.PILOT_PUBLIC }}/{{server.PILOT_PUBLIC}}', false],
            ['PILOT_MISSING', '{{team.PILOT_UNKNOWN}}/{{team.PILOT_UNKNOWN}}', false],
            ['PILOT_HIDDEN', '{{team.PILOT_LOCKED}}', false],
            ['PILOT_PRIVATE', 'blocked', true],
            ['PILOT_REQUIRED', null, false],
        ] as [$key, $value, $locked]) {
            EnvironmentVariable::create([
                'resourceable_type' => $resource->getMorphClass(),
                'resourceable_id' => $resource->id,
                'key' => $key,
                'value' => $value,
                'is_shown_once' => $locked,
                'is_required' => $value === null,
                'is_preview' => false,
                'is_runtime' => true,
                'is_buildtime' => true,
            ]);
        }
        $get($path, 200)->assertJsonMissingPath('0.value')->assertJsonMissingPath('0.real_value');
        $get($path, 200, 'root')->assertJsonFragment(['real_value' => 'test-project'])
            ->assertJsonFragment(['real_value' => 'test-team/test-environment/test-server'])
            ->assertJsonFragment(['real_value' => '{{team.PILOT_LOCKED}}'])
            ->assertJsonFragment(['real_value' => '{{team.PILOT_UNKNOWN}}/{{team.PILOT_UNKNOWN}}'])
            ->assertJsonMissing(['value' => 'blocked'])->assertJsonMissing(['real_value' => 'blocked']);
        $get($path, 404, 'foreign');
        $get($path, 403, 'write');
        $get($path, $kind === 'services' ? 403 : 200, 'member');
    }

    $app = "/api/v1/applications/{$f->application->uuid}/envs";
    $get($app, 200, 'application');
    $f->application->forceFill(['is_archive_source' => true])->saveQuietly();
    $get($app, 422)->assertJsonPath('message', 'Archive sites do not use environment variables.');
};
