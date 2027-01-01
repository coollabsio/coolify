<?php

use App\Models\ApplicationDeploymentQueue;
use App\Models\PrivateKey;
use Tests\Support\LaravelGoWrites\Support\Calls;

/*
 * Rollback images and rollback.
 */

return [
    'fixtures' => function (object $f): void {
        $f->server->update(['user' => 'deployer', 'private_key_id' => PrivateKey::factory()->create(['uuid' => 'store-key', 'team_id' => $f->team->id])->id]);
    },
    'run' => function (object $f, Calls $call): void {
        $app = $f->application->refresh();
        $path = "/api/v1/applications/$app->uuid";
        $deployed = fn (string $commit, array $attributes = []) => ApplicationDeploymentQueue::withoutEvents(fn () => ApplicationDeploymentQueue::forceCreate($attributes + [
            'application_id' => $app->id, 'server_id' => $f->server->id, 'destination_id' => $app->destination_id, 'deployment_uuid' => "dep-$commit", 'commit' => $commit, 'status' => 'finished',
        ]));
        $container = fn (string $id, string $image, string $labels = '', string $state = 'running'): string => json_encode(['ID' => $id, 'Names' => $id, 'Image' => $image, 'Labels' => $labels, 'State' => $state]);
        $docker = fn (string $images, string ...$containers): array => [['match' => 'docker images', 'stdout' => $images], ['match' => 'docker ps', 'stdout' => implode("\n", $containers)]];
        $images = "$app->uuid#v2#2026-01-02\n$app->uuid#v1#2026-01-01\n$app->uuid#v1#2025-01-01\n$app->uuid#pr-3-abc#x\n$app->uuid#pr-x#y\n$app->uuid##\nother#v9#x\n{$app->uuid}-two#v8#x\n$app->uuid#bare";

        // Access
        foreach (['anonymous' => 401, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
            $call('GET', "$path/rollback-images", null, $status, $role);
        }
        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
            $call('POST', "$path/rollback", ['commit' => 'v1'], $status, $role);
        }
        $call('GET', '/api/v1/applications/missing/rollback-images', null, 404);
        $call('POST', '/api/v1/applications/missing/rollback', ['commit' => 'v1'], 404);

        // Images
        $call('GET', "$path/rollback-images");
        $call->outside($docker($images, $container('a', "$app->uuid:v1"), $container('b', "$app->uuid:v2", 'coolify.pullRequestId=3'), $container('c', "$app->uuid:v2", '', 'exited'), $container('d', 'postgres:16')));
        foreach (['read', 'granted', 'scoped', 'scopedResource'] as $role) {
            $call('GET', "$path/rollback-images", null, 200, $role);
        }
        foreach ([[$container('a', "$app->uuid:v1"), $container('b', "$app->uuid:v2")], [$container('a', "$app->uuid:v1@sha256:abc")], [$container('a', "$app->uuid:")], ['broken']] as $containers) {
            $call->outside($docker($images, ...$containers));
            $call('GET', "$path/rollback-images");
        }
        $call->outside([['match' => 'docker', 'exit_code' => 1, 'stderr' => 'no docker']]);
        $call('GET', "$path/rollback-images");
        $f->server->settings->update(['is_usable' => false]);
        $call('GET', "$path/rollback-images");

        // Registry
        $app->update(['docker_registry_image_name' => 'registry.example.com:5000/team/app']);
        foreach (['one' => 1, 'two' => 2, 'HEAD' => 3, str_repeat('c', 140) => 4] as $commit => $day) {
            $deployed((string) $commit, ['updated_at' => "2026-01-0$day 00:00:00", 'deployment_uuid' => "dep-$day"]);
        }
        $deployed('one', ['updated_at' => '2026-01-09 00:00:00', 'deployment_uuid' => 'dep-again']);
        $deployed('preview', ['pull_request_id' => 5]);
        $deployed('broken', ['status' => 'failed']);
        $deployed('rolled', ['rollback' => true]);
        $call('GET', "$path/rollback-images");
        $f->server->settings->update(['is_usable' => true]);
        $registry = $docker("registry.example.com:5000/team/app#two#2026-01-02\n$app->uuid#v1#x", $container('a', 'registry.example.com:5000/team/app:one'));
        $call->outside($registry);
        $call('GET', "$path/rollback-images");
        foreach (['dockerimage', 'dockercompose'] as $pack) {
            $app->update(['build_pack' => $pack, 'docker_compose_raw' => "services:\n  web:\n    build: .\n  db:\n    image: postgres:16\n"]);
            $call->outside($docker("{$app->uuid}_web#v5#x\n{$app->uuid}_db#v5#y\n{$app->uuid}_db#v6#y", $container('a', "{$app->uuid}_web:v5"), $container('b', 'postgres:16')));
            $call('GET', "$path/rollback-images");
        }
        $app->update(['docker_compose_raw' => "services: [\n"]);
        $call('GET', "$path/rollback-images");
        $app->update(['build_pack' => 'dockerfile', 'dockerfile' => 'FROM scratch']);
        $call('GET', "$path/rollback-images");
        $app->update(['build_pack' => 'nixpacks', 'dockerfile' => null]);

        // Validation
        $call('POST', "$path/rollback", null, 400);
        $call('POST', "$path/rollback", '{}', 400);
        foreach ([['commit' => ''], ['commit' => 5], ['commit' => ['x']], ['commit' => 'one', 'force' => true], ['commit' => '-x'], ['commit' => 'a;b'], ['commit' => '$(id)'],
            ['commit' => 'unknown'], ['commit' => 'preview'], ['commit' => 'broken'], ['commit' => 'pr-3-abc']] as $body) {
            $call('POST', "$path/rollback", $body, 422);
        }

        // Rollback
        $idle = fn () => ApplicationDeploymentQueue::query()->where('status', '!=', 'finished')->delete();
        foreach (['root', 'deploy', 'granted', 'scoped', 'scopedResource'] as $role) {
            $call('POST', "$path/rollback", ['commit' => ' one '], 200, $role);
            $idle();
        }
        $call->outside($registry);
        $call('POST', "$path/rollback", ['commit' => 'two']);
        $call('POST', "$path/rollback", ['commit' => 'two']);
        $call('POST', "$path/rollback", ['commit' => 'rolled']);
        $call->outside($docker('registry.example.com:5000/team/app#only-local#x'));
        $call('POST', "$path/rollback", ['commit' => 'only-local']);
        $f->server->settings->update(['deployment_queue_limit' => 1]);
        $call('POST', "$path/rollback", ['commit' => 'one'], 400);
        $idle();
        $f->server->settings->update(['deployment_queue_limit' => 25]);
        $call->outside([['match' => 'docker', 'exit_code' => 1, 'stderr' => 'no docker']]);
        $call->mayLog('no docker');
        $call('POST', "$path/rollback", ['commit' => 'only-local'], 500);
    },
];
