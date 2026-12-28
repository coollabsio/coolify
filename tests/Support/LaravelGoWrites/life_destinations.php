<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\StandaloneDocker;
use Tests\Support\LaravelGoWrites\Support\Calls;

/*
 * More destinations of an application, and a deployment to one of them.
 */

return [
    'fixtures' => function (object $f): void {
        $key = PrivateKey::factory()->create(['uuid' => 'store-key', 'team_id' => $f->team->id]);
        foreach (['second' => '10.0.0.3', 'third' => '10.0.0.4'] as $name => $ip) {
            $f->{$name} = Server::factory()->create(['uuid' => "server-$name", 'team_id' => $f->team->id, 'name' => $name, 'ip' => $ip, 'private_key_id' => $key->id]);
            $f->{$name}->settings->update(['is_reachable' => true, 'is_usable' => true]);
            $f->{$name}->standaloneDockers()->firstOrFail()->forceFill(['uuid' => "destination-$name"])->save();
        }
        StandaloneDocker::withoutEvents(function () use ($f): void {
            StandaloneDocker::forceCreate(['uuid' => 'destination-primary-two', 'name' => 'two', 'network' => 'two', 'server_id' => $f->server->id]);
            StandaloneDocker::forceCreate(['uuid' => 'destination-second-two', 'name' => 'two', 'network' => 'two', 'server_id' => $f->second->id]);
        });
    },
    'run' => function (object $f, Calls $call): void {
        $app = $f->application->refresh();
        $path = "/api/v1/applications/$app->uuid/destinations";
        $second = ['destination_uuid' => 'destination-second'];

        // Access. A member with a grant needs a resource on the server.
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404, 'scoped' => 403, 'granted' => 403, 'scopedResource' => 403] as $role => $status) {
            $call('POST', $path, $second, $status, $role);
        }
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'write' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
            $call('DELETE', "$path/destination-second", null, $status, $role);
        }
        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
            $call('POST', "$path/store-destination/deploy", null, $status, $role);
        }
        $call('POST', '/api/v1/applications/missing/destinations', $second, 404);

        // Validation
        $call('POST', $path, null, 400);
        $call('POST', $path, '{}', 400);
        foreach ([['destination_uuid' => 5], ['destination_uuid' => ''], $second + ['force' => true, 'server_id' => 1]] as $body) {
            $call('POST', $path, $body, 422);
        }
        foreach (['missing' => 404, 'other-destination' => 404, 'store-destination' => 422, 'destination-primary-two' => 422] as $uuid => $status) {
            $call('POST', $path, ['destination_uuid' => $uuid], $status);
        }
        $f->second->settings->update(['is_build_server' => true, 'server_role' => 'build']);
        $call('POST', $path, $second, 404);
        $f->second->settings->update(['is_build_server' => false, 'server_role' => 'both']);
        $app->update(['replicas' => 2]);
        $call('POST', $path, $second, 422);
        $app->update(['replicas' => 1, 'build_pack' => 'dockercompose']);
        $call('POST', $path, $second, 422);
        $app->update(['build_pack' => 'nixpacks']);
        $volume = LocalPersistentVolume::create(['name' => 'data', 'mount_path' => '/data', 'resource_id' => $app->id, 'resource_type' => Application::class]);
        $call('POST', $path, $second, 422);
        $volume->delete();
        $proxy = function (Server $server, ?string $type): void {
            $server->refresh()->proxy->set('type', $type);
            $server->save();
        };
        $proxy($f->server, 'TRAEFIK');
        $proxy($f->second, 'CADDY');
        $call('POST', $path, $second, 422);
        $proxy($f->second, 'NONE');

        // Attach, deploy and detach
        $call('POST', "$path/destination-second/deploy", null, 422);
        $call('POST', $path, $second, 201, 'write');
        $call('POST', $path, $second, 422);
        $call('POST', $path, ['destination_uuid' => 'destination-second-two'], 422);
        $call('POST', $path, ['destination_uuid' => 'destination-third'], 201);
        $call('POST', "$path/destination-second/deploy", null, 422);
        $app->update(['docker_registry_image_name' => 'registry.example.com/app']);
        foreach (['root', 'deploy', 'granted', 'scoped', 'scopedResource'] as $role) {
            $call('POST', "$path/destination-second/deploy", null, 200, $role);
            ApplicationDeploymentQueue::query()->delete();
        }
        $call('POST', "$path/destination-second/deploy", ['force' => true]);
        $call('POST', "$path/destination-second/deploy?force=1", null, 409);
        $call('POST', "$path/store-destination/deploy");
        $f->third->settings->update(['deployment_queue_limit' => 0]);
        $call('POST', "$path/destination-third/deploy", null, 400);
        $f->third->settings->update(['is_build_server' => true, 'server_role' => 'build']);
        $call('POST', "$path/destination-third/deploy", null, 422);
        $call('POST', "$path/other-destination/deploy", null, 404);
        $call('DELETE', "$path/store-destination", null, 422);
        $call('DELETE', "$path/other-destination", null, 404);
        // An intended difference: Go also cancels the deployments and stops the containers. The case go_rules checks it.
        ApplicationDeploymentQueue::query()->delete();
        $call->differs('ssh', 'rows.server_settings', 'jobs');
        $call('DELETE', "$path/destination-second", null, 200, 'granted');
        $call('DELETE', "$path/destination-second", null, 404);
        $call->differs('ssh', 'rows.server_settings', 'jobs');
        $call('DELETE', "$path/destination-third", null, 200, 'scoped');
    },
];
