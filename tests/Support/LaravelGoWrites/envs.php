<?php

use App\Models\Application;
use App\Models\EnvironmentVariable;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\SharedEnvironmentVariable;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

return [
    'fixtures' => function (object $f): void {
        $compose = "services:\n  web:\n    image: nginx\n    environment:\n      - FOO=\${FOO}\n      - RENAMED=\${LEGACY_STORED}\n  worker:\n    image: busybox\n";
        $f->composeApplication = Application::factory()->create($f->location + ['uuid' => 'store-compose', 'build_pack' => 'dockercompose', 'docker_compose_raw' => $compose, 'docker_compose' => 'generated']);
        $f->archive = Application::factory()->create($f->location + ['uuid' => 'store-archive']);
        $f->archive->forceFill(['is_archive_source' => true])->saveQuietly();
        $f->strict = Application::factory()->create($f->location + ['uuid' => 'store-strict']);
        $f->strict->settings->update(['use_production_values_in_previews' => false]);
        $f->service->forceFill(['docker_compose_raw' => $compose, 'docker_compose' => 'generated', 'service_type' => 'umami'])->saveQuietly();
        // Without a domain, clearing the generated file keeps no routing port.
        $f->custom = Service::factory()->create($f->location + ['uuid' => 'store-custom', 'server_id' => $f->server->id, 'docker_compose_raw' => $compose, 'docker_compose' => 'generated']);
        ServiceApplication::create(['service_id' => $f->custom->id, 'name' => 'web', 'image' => 'nginx']);
        Fixtures::database($f, 'redis');

        $f->environment->configLink()->create(['team_id' => $f->team->id, 'mode' => 'api', 'file_path' => 'coolify.json']);
        $f->managed = Application::factory()->create($f->location + ['uuid' => 'store-managed']);
        $f->managedService = Service::factory()->create($f->location + ['uuid' => 'store-managed-service', 'server_id' => $f->server->id, 'docker_compose_raw' => $compose, 'service_type' => 'umami']);
        foreach ([[$f->managed, null], [$f->managed, ['form' => 'required']], [$f->managedService, null]] as $i => [$resource, $meta]) {
            $resource->environment_variables()->create(['key' => $meta ? 'REQUIRED' : 'FIXED', 'value' => 'old', 'config_meta' => $meta])->forceFill(['uuid' => "store-managed-env-$i"])->save();
        }
        $f->managed->forceFill(['config_key' => 'app'])->saveQuietly();
        $f->managedService->forceFill(['config_key' => 'service'])->saveQuietly();

        $shared = fn (string $key, string $type, array $more = []) => SharedEnvironmentVariable::create(['key' => $key, 'value' => "$type \"value\"\n", 'type' => $type, 'team_id' => $f->team->id] + $more);
        $f->shared = [
            'team' => $shared('TEAM', 'team'),
            'project' => $shared('PROJECT', 'project', ['project_id' => $f->project->id]),
            'environment' => $shared('ENVIRONMENT', 'environment', ['environment_id' => $f->environment->id]),
            'server' => $shared('SERVER', 'server', ['server_id' => $f->server->id]),
        ];
        $shared('LOCKED', 'team', ['is_shown_once' => true]);

        foreach (['applications' => $f->application, 'databases' => $f->database, 'services' => $f->service] as $type => $resource) {
            foreach (['PLAIN' => [], 'LOCKED' => ['is_shown_once' => true], 'LEGACY' => ['value' => "it's \"\\ {{team.TEAM}}", 'uses_legacy_escaping' => true], 'LEGACY_LITERAL' => ['value' => 'a"b', 'is_literal' => true, 'uses_legacy_escaping' => true], 'LEGACY_STORED' => ['value' => 'a"b', 'uses_legacy_escaping' => true], 'REQUIRED' => ['value' => null, 'is_required' => true]] as $key => $more) {
                (new EnvironmentVariable)->forceFill($more + ['key' => $key, 'value' => 'old', 'uuid' => 'store-'.strtolower("$type-$key"), 'resourceable_type' => $resource->getMorphClass(), 'resourceable_id' => $resource->id])->save();
            }
        }
        (new EnvironmentVariable)->forceFill(['key' => 'FOREIGN', 'value' => 'x', 'uuid' => 'other-env', 'resourceable_type' => Application::class, 'resourceable_id' => $f->other->application->id])->save();
    },
    'run' => function (object $f, Calls $call): void {
        foreach (['applications' => $f->application, 'databases' => $f->database, 'services' => $f->service] as $type => $resource) {
            $envs = "/api/v1/$type/$resource->uuid/envs";
            $prefix = "store-$type";
            $new = ['key' => 'NEW', 'value' => 'v'];

            foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
                $call('POST', $envs, $new, $status, $role);
                $call('PATCH', $envs, ['key' => 'PLAIN', 'value' => 'v'], $status, $role);
                $call('PATCH', "$envs/bulk", ['data' => [$new]], $status, $role);
                $call('DELETE', "$envs/$prefix-plain", null, $status, $role);
            }
            $call('DELETE', "$envs/$prefix-plain", null, 403, 'write');

            // Validation
            $isApplication = $type === 'applications';
            foreach ([[], ['key' => null], ['key' => '1A'], ['key' => 'A B'], ['key' => 'A-B'], ['key' => str_repeat('A', 256)], ['key' => 'A', 'value' => 5], ['key' => 'A', 'value' => ['x']], ['key' => 'A', 'is_literal' => 'yes'], ['key' => 'A', 'is_multiline' => null], ['key' => 'A', 'is_shown_once' => 2], ['key' => 'A', 'comment' => str_repeat('ü', 257)], ['key' => 'A', 'value' => "a\0b"]] as $body) {
                $call('POST', $envs, $body, 422);
                $call('PATCH', $envs, $body === ['key' => 'A', 'value' => "a\0b"] ? ['key' => 'PLAIN', 'value' => "a\0b"] : $body, $body === [] && $isApplication ? 400 : 422);
                $call('PATCH', "$envs/bulk", ['data' => [['key' => 'KEPT', 'value' => 'v'], $body]], 422);
            }
            $call('POST', $envs, '{"key":', 422);
            $call('PATCH', $envs, '{"key":', $isApplication ? 400 : 422);
            $call('PATCH', $envs, ['key' => 'MISSING', 'value' => 'v'], 404);
            foreach ([[], ['data' => []], ['data' => null], ['x' => 1]] as $body) {
                $call('PATCH', "$envs/bulk", $body, 400);
            }
            if ($isApplication) {
                foreach ([['is_preview' => 'x'], ['is_runtime' => 'x'], ['is_buildtime' => 'x'], ['unknown' => 1, 'id' => 5]] as $more) {
                    $call('POST', $envs, $new + $more, 422);
                    $call('PATCH', $envs, ['key' => 'PLAIN'] + $more, 422);
                }
                $call('POST', $envs, $new + ['copy_value_to_preview' => 'x'], 422);
                $call('PATCH', $envs, ['key' => 'PLAIN', 'copy_value_to_preview' => true], 422);
                $call('PATCH', "$envs/bulk", ['data' => 'text'], 422);
            }

            // Values
            $values = ['plain', null, '', '  edge  ', "\n line \r\n", "two\nlines\n", '{"a":1}', '$PLAIN', '${PLAIN}', "it's \"\\", 'Größe 日本', '{{team.TEAM}}', ' {{ project.PROJECT }}-{{environment.ENVIRONMENT}} ', '{{server.SERVER}}', '{{team.LOCKED}}', '{{team.NONE}}{{other.X}}'];
            foreach ($values as $i => $value) {
                $call('POST', $envs, ['key' => " VALUE_$i ", 'value' => $value], 201);
                $call('PATCH', $envs, ['key' => 'PLAIN', 'value' => $value, 'comment' => "c$i"], 201);
            }
            $call('PATCH', "$envs/bulk", ['data' => array_map(fn ($value, $i) => ['key' => 'BULK_'.intdiv($i, 2), 'value' => $value], $values, array_keys($values))], 201);
            $call('POST', $envs, ['key' => 'VALUE_1', 'value' => 'x'], 409);
            $call('POST', $envs, ['key' => 'FLAGS', 'value' => 'x', 'is_literal' => true, 'is_multiline' => 1, 'comment' => ' note '], 201);
            $call('POST', $envs, ['key' => 'SECRET', 'value' => 'x', 'is_shown_once' => '1'], 201, 'write');
            $call('PATCH', $envs, ['key' => 'SECRET', 'value' => 'y', 'is_shown_once' => false], 201);
            $call('PATCH', $envs, ['key' => 'PLAIN'], 201);
            $call('PATCH', $envs, ['key' => 'PLAIN', 'is_literal' => true, 'is_multiline' => true, 'comment' => null], 201, 'write');
            $call('PATCH', $envs, ['key' => 'PLAIN', 'is_shown_once' => true], 201);
            foreach (['LEGACY', 'LEGACY_LITERAL', 'LEGACY_STORED', 'REQUIRED', 'LOCKED'] as $key) {
                $call('PATCH', $envs, ['key' => $key, 'comment' => 'seen'], 201);
            }
            $call('PATCH', $envs, ['key' => 'REQUIRED', 'value' => 'set'], 201);
            $call('PATCH', $envs, ['key' => 'NIXPACKS_X'], 404);
            $call('POST', $envs, ['key' => 'NIXPACKS_X', 'value' => '1'], 201);
            $call('PATCH', "$envs/bulk", ['data' => ['a' => ['key' => 'SERVICE_FQDN_X', 'value' => '1', 'is_literal' => true, 'comment' => 'x', 'unknown' => 1]]], 201);

            // References that the token cannot read
            foreach (['team.TEAM', 'server.SERVER', 'project.PROJECT', 'environment.ENVIRONMENT'] as $i => $reference) {
                foreach (['granted', 'scoped', 'write'] as $role) {
                    $allowed = $role === 'write' || $i > 1;
                    $call('PATCH', $envs, ['key' => 'FLAGS', 'value' => "x{{ $reference }}"], $allowed ? 201 : 422, $role);
                }
            }
            $call('PATCH', $envs, ['key' => 'FLAGS', 'value' => '{{team.TEAM}}'], 201);
            $call('PATCH', $envs, ['key' => 'FLAGS', 'value' => 'more {{team.TEAM}}'], 201, 'scoped');
            $call('PATCH', "$envs/bulk", ['data' => [['key' => 'KEPT_TOO', 'value' => 'v'], ['key' => 'REF', 'value' => '{{team.TEAM}}']]], 422, 'scoped');

            $call('DELETE', "$envs/other-env", null, 404);
            $call('DELETE', "$envs/$prefix-plain", null, 200, 'scoped');
            $call('DELETE', "$envs/$prefix-plain", null, 404);
            $call('DELETE', "$envs/$prefix-locked");
            $call('POST', "/api/v1/$type/missing/envs", $new, 404);
        }

        // Preview copies
        $envs = "/api/v1/applications/{$f->application->uuid}/envs";
        $call('POST', $envs, ['key' => 'PREVIEW', 'value' => 'p', 'is_preview' => true, 'is_runtime' => false], 201);
        $call('POST', $envs, ['key' => 'PREVIEW', 'value' => 'v', 'is_buildtime' => false], 201);
        $call('POST', $envs, ['key' => 'PREVIEW', 'value' => 'v', 'is_preview' => true], 409);
        $call('POST', $envs, ['key' => 'NO_COPY', 'value' => 'v', 'copy_value_to_preview' => false, 'comment' => 'c', 'is_shown_once' => true], 201);
        $call('PATCH', $envs, ['key' => 'NO_COPY', 'value' => 'own', 'is_preview' => true], 201);
        $call('POST', $envs, ['key' => 'COPIED', 'value' => 'v', 'copy_value_to_preview' => true], 201);
        $call('PATCH', $envs, ['key' => 'COPIED', 'value' => 'own', 'is_preview' => true, 'is_runtime' => false, 'is_buildtime' => false], 201);
        $call('PATCH', "$envs/bulk", ['data' => [['key' => 'COPIED', 'value' => 'bulk', 'is_preview' => true], ['key' => 'B1', 'value' => 'v', 'copy_value_to_preview' => false], ['key' => 'B2', 'value' => 'v', 'is_preview' => true]]], 201);
        $call('POST', '/api/v1/applications/store-strict/envs', ['key' => 'A', 'value' => 'v', 'copy_value_to_preview' => true], 201);

        // Compose
        foreach (['applications/store-compose', "services/{$f->service->uuid}", 'services/store-custom'] as $path) {
            $envs = "/api/v1/$path/envs";
            $call('POST', $envs, ['key' => 'SCOPED', 'value' => 'v', 'compose_services' => ['worker', 'web', 'worker']], 201);
            $call('PATCH', $envs, ['key' => 'SCOPED', 'compose_services' => []], 201);
            $call('PATCH', "$envs/bulk", ['data' => [['key' => 'SCOPED', 'compose_services' => ['web']], ['key' => 'SCOPED2', 'compose_services' => ['web']]]], 201);
            foreach ([['web', 'nope', 'db'], 'web', ['web', 5]] as $services) {
                $call('PATCH', $envs, ['key' => 'SCOPED', 'compose_services' => $services], 422);
            }
            $call('POST', $envs, ['key' => 'SERVICE_PASSWORD_DB', 'value' => 'v'], 201);
            $call('POST', $envs, ['key' => 'SERVICE_FQDN_WEB', 'value' => 'v'], 201);
            // The generated file still has the old value of a locked variable.
            $call('PATCH', $envs, ['key' => 'SCOPED', 'is_shown_once' => true], 201);
        }
        $call('POST', "/api/v1/applications/{$f->application->uuid}/envs", ['key' => 'SCOPED', 'compose_services' => ['web']], 422);
        $call('POST', '/api/v1/applications/store-archive/envs', ['key' => 'A', 'value' => 'v'], 422);
        $call('PATCH', '/api/v1/applications/store-archive/envs', ['key' => 'A', 'value' => 'v'], 422);
        $call('PATCH', '/api/v1/applications/store-archive/envs/bulk', ['data' => [['key' => 'A']]], 422);
        $call('DELETE', '/api/v1/applications/store-archive/envs/x', null, 422);

        // Redis variables, and resources that coolify.json manages
        $call('PATCH', '/api/v1/databases/store-redis/envs', ['key' => 'REDIS_PASSWORD', 'value' => 'next$1'], 201);
        $managed = '/api/v1/applications/store-managed/envs';
        $call('PATCH', $managed, ['key' => 'FIXED', 'value' => 'v'], 422);
        $call('PATCH', $managed, ['key' => 'FIXED'], 201);
        $call('PATCH', $managed, ['key' => 'REQUIRED', 'value' => 'v'], 201);
        $call('PATCH', $managed, ['key' => 'REQUIRED', 'value' => 'v2', 'comment' => 'c'], 422);
        $call('POST', $managed, ['key' => 'NEW', 'value' => 'v'], 422);
        $call('DELETE', "$managed/store-managed-env-0", null, 422);
        $call('POST', '/api/v1/services/store-managed-service/envs', ['key' => 'SERVICE_X', 'value' => 'v'], 201);
        $call('POST', '/api/v1/services/store-managed-service/envs', ['key' => 'FOO', 'value' => 'v'], 201);
        $call('POST', '/api/v1/services/store-managed-service/envs', ['key' => 'NEW', 'value' => 'v'], 422);
        $f->environment->configLink->update(['mode' => 'git', 'branch' => 'main']);
        $call('POST', $managed, ['key' => 'NEW', 'value' => 'v'], 422);
        $f->environment->configLink->update(['suspended_at' => '2026-01-01 00:00:00']);
        $call('POST', $managed, ['key' => 'NEW', 'value' => 'v'], 201);
    },
];
