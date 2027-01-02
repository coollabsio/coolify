<?php

use App\Models\Application;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\SharedEnvironmentVariable;
use Tests\Support\LaravelGoWrites\Support\Calls;

return [
    'fixtures' => function (object $f): void {
        foreach ([$f, $f->other] as $side) {
            $scopes = ['team' => [], 'server' => ['server_id' => $side->server->id], 'project' => ['project_id' => $side->project->id], 'environment' => ['environment_id' => $side->environment->id]];
            foreach ($scopes as $type => $scope) {
                foreach (['PLAIN' => [], 'LOCKED' => ['is_shown_once' => true], 'OTHER' => []] as $key => $more) {
                    $side->shared[$type][$key] = SharedEnvironmentVariable::create($more + $scope + ['key' => $key, 'value' => 'old', 'type' => $type, 'team_id' => $side->team->id])->id;
                }
            }
        }
        // An environment with the UUID of another one as its name
        $f->project->environments()->create(['name' => $f->environment->uuid])->forceFill(['uuid' => 'store-decoy'])->save();
        Application::query()->whereKey([$f->application->id, $f->other->application->id])->update(['docker_compose' => 'generated']);
        Service::query()->whereKey([$f->service->id, $f->other->service->id])->update(['docker_compose' => 'generated', 'service_type' => 'umami']);
        $f->custom = Service::factory()->create($f->location + ['uuid' => 'store-custom', 'server_id' => $f->server->id, 'docker_compose' => 'generated']);
        ServiceApplication::create(['service_id' => $f->custom->id, 'name' => 'web', 'image' => 'nginx']);
    },
    'run' => function (object $f, Calls $call): void {
        $paths = fn (object $f): array => [
            'team' => '/api/v1/team/envs',
            'server' => "/api/v1/servers/{$f->server->uuid}/envs",
            'project' => "/api/v1/projects/{$f->project->uuid}/envs",
            'environment' => "/api/v1/projects/{$f->project->uuid}/environments/{$f->environment->uuid}/envs",
        ];
        foreach ($paths($f) as $type => $envs) {
            $ids = $f->shared[$type];
            $isTeamWide = $type === 'team' || $type === 'server';
            $foreign = $f->other->shared[$type]['PLAIN'];
            foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'granted' => $isTeamWide ? 403 : null, 'scoped' => $isTeamWide ? 403 : null, 'scopedElsewhere' => $isTeamWide ? 403 : 404, 'scopedResource' => 403, 'foreign' => $type === 'team' ? null : 404] as $role => $status) {
                if ($status !== null) {
                    $call('POST', $envs, ['key' => 'NEW', 'value' => 'v'], $status, $role);
                    $call('PATCH', "$envs/{$ids['PLAIN']}", ['value' => 'v'], $status, $role);
                    $call('DELETE', "$envs/{$ids['PLAIN']}", null, $status, $role);
                }
            }
            $call('PATCH', "$envs/$foreign", ['value' => 'v'], 404);
            $call('DELETE', "$envs/$foreign", null, 404);
            $call('PATCH', "$envs/999999", ['value' => 'v'], 404);
            $call('DELETE', "$envs/{$ids['PLAIN']}", null, 403, 'write');
            foreach ([['value' => 'v'], ['key' => '1A'], ['key' => 'A-B'], ['key' => 'A', 'value' => 5], ['key' => 'A', 'is_literal' => 'yes'], ['key' => 'A', 'comment' => str_repeat('a', 257)], ['key' => 'A', 'is_preview' => true, 'team_id' => 0], ['key' => 'A', 'value' => "a\0b"]] as $i => $body) {
                $call('POST', $envs, $body, 422);
                if ($i > 0) {
                    $call('PATCH', "$envs/{$ids['PLAIN']}", $body, 422);
                }
            }
            $call('POST', $envs, [], 400);
            $call('PATCH', "$envs/{$ids['PLAIN']}", [], 400);

            foreach (['v', "\nline\n", '  ', "a\nb\n", 'ü "1"'] as $i => $value) {
                $call('POST', $envs, ['key' => " NEW.$i ", 'value' => $value, 'comment' => $i % 2 ? ' note ' : null], 201);
                $call('PATCH', "$envs/{$ids['PLAIN']}", ['value' => $value, 'is_literal' => $i % 2 === 0], 200, $i % 2 ? 'write' : 'root');
            }
            $call('POST', $envs, ['key' => 'PLAIN'], 409);
            $id = $call('POST', $envs, ['key' => 'SECRET', 'value' => 'v', 'is_shown_once' => true, 'is_multiline' => 1], 201, 'write')['id'];
            $call('PATCH', "$envs/$id", ['is_shown_once' => false]);
            $call('PATCH', "$envs/$id", ['value' => 'next', 'key' => 'RENAMED']);
            $call('PATCH', "$envs/$id", ['key' => 'PLAIN'], 409);
            $call('PATCH', "$envs/$id", ['key' => 'RENAMED', 'comment' => 'same']);
            $call('PATCH', "$envs/{$ids['OTHER']}", ['is_multiline' => true, 'comment' => null]);
            $call('PATCH', "$envs/{$ids['PLAIN']}", ['is_shown_once' => true]);
            $call('DELETE', "$envs/$id");
            $call('DELETE', "$envs/$id", null, 404);
            $call('DELETE', "$envs/{$ids['LOCKED']}");
            $call('DELETE', "$envs/{$ids['OTHER']}");
            if (! $isTeamWide) {
                foreach (['granted', 'scoped'] as $role) {
                    $id = $call('POST', $envs, ['key' => 'SCOPED', 'value' => 'v'], 201, $role)['id'];
                    $call('PATCH', "$envs/$id", ['value' => 'w'], 200, $role);
                    $call('DELETE', "$envs/$id", null, 200, $role);
                }
            }
        }
        $project = "/api/v1/projects/{$f->project->uuid}";
        $call('POST', "$project/environments/production/envs", ['key' => 'BY_NAME', 'value' => 'v'], 201);
        $call('POST', "$project/environments/{$f->other->environment->uuid}/envs", ['key' => 'A', 'value' => 'v'], 404);
        $call('POST', "$project/environments/missing/envs", ['key' => 'A', 'value' => 'v'], 404);
        $call('POST', '/api/v1/projects/missing/envs', ['key' => 'A', 'value' => 'v'], 404);
        $call('POST', '/api/v1/projects/missing/environments/production/envs', ['key' => 'A', 'value' => 'v'], 404);
        $call('POST', '/api/v1/servers/missing/envs', ['key' => 'A', 'value' => 'v'], 404);
    },
];
