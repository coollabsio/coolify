<?php

use App\Models\Application;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\Server;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\CloneCases;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

return [
    'fixtures' => function (object $f): void {
        $far = CloneCases::servers($f);
        $f->server->forceFill(['private_key_id' => $far->private_key_id])->save();
        $f->server->settings->forceFill(['ssh_host_key' => $far->settings->ssh_host_key])->save();
        $second = StandaloneDocker::forceCreate(['uuid' => 'store-second', 'name' => 'second', 'network' => 'second', 'server_id' => $f->server->id]);
        DB::table('servers')->update(['proxy' => json_encode(['type' => 'TRAEFIK', 'status' => 'running'])]);
        Fixtures::database($f, 'clickhouse');
        Fixtures::database($f, 'redis', ['is_public' => true, 'public_port' => 16379, 'status' => 'running:healthy', 'restart_count' => 2, 'started_at' => now()]);

        $volumes = function (object $owner, array $names): void {
            foreach ($names as $name => $more) {
                LocalPersistentVolume::forceCreate($more + ['name' => $name, 'mount_path' => "/$name", 'resource_id' => $owner->id, 'resource_type' => $owner->getMorphClass()]);
            }
        };
        $files = function (object $owner, array $paths): void {
            foreach ($paths as $path => $more) {
                LocalFileVolume::create($more + ['fs_path' => $path, 'mount_path' => '/etc/'.basename($path), 'content' => 'a = 1', 'is_directory' => false, 'resource_id' => $owner->id, 'resource_type' => $owner->getMorphClass()]);
            }
        };
        $app = $f->application;
        $app->forceFill(['fqdn' => 'https://app.example.com', 'status' => 'running:healthy', 'docker_compose' => 'services: {}', 'custom_labels' => base64_encode('old')])->save();
        $app->additional_networks()->attach($second->id, ['server_id' => $f->server->id]);
        $volumes($app, ['data' => [], 'host' => ['host_path' => '/srv/data'], 'host-again' => ['host_path' => '/srv/data'], 'same-as-host' => [], 'shared' => ['is_external' => true]]);
        $files($app, ['/data/coolify/applications/store-application/a.cnf' => [], '/srv/b.cnf' => [], '/srv/c.cnf' => ['is_host_file' => true]]);
        $make = fn (string $uuid, array $more, array $settings = []): Application => tap(Application::factory()->create($more + $f->location + ['uuid' => $uuid, 'name' => $uuid, 'status' => 'exited']), fn (Application $app) => $app->settings->forceFill($settings)->save());
        $make('store-manual', ['fqdn' => null, 'custom_labels' => base64_encode('a=b')], ['is_container_label_readonly_enabled' => false]);
        $files($make('store-compose', ['build_pack' => 'dockercompose', 'docker_compose_raw' => "services:\n  web:\n    image: nginx\n    volumes:\n      - './web.conf:/etc/web.conf'\n", 'docker_compose_domains' => json_encode(['web' => ['domain' => 'https://compose.example.com']])]), ['./web.conf' => [], './other.conf' => []]);

        $web = ServiceApplication::forceCreate(['uuid' => 'store-web', 'name' => 'web', 'service_id' => $f->service->id, 'status' => 'running:healthy', 'image' => 'nginx']);
        $db = ServiceDatabase::forceCreate(['uuid' => 'store-db', 'name' => 'db', 'service_id' => $f->service->id, 'status' => 'running:healthy', 'image' => 'postgres']);
        $volumes($web, ['service-data' => []]);
        $volumes($db, ['service-data' => [], 'service-db' => []]);
        $files($web, ['/data/coolify/services/store-service/web.conf' => []]);
        $volumes($f->database, ['other-data' => []]);
    },
    'run' => function (object $f, Calls $call): void {
        config(['app.env' => 'testing']);
        $url = fn (string $kind, ?string $uuid = null): string => "/api/v1/{$kind}s/".($uuid ?? "store-$kind").'/migrate';
        $there = ['destination_uuid' => 'far-destination'];

        // Only a development instance has the routes.
        foreach (['application', 'database', 'service'] as $kind) {
            $call('POST', $url($kind), $there, 404);
            $call('POST', $url($kind), $there, 403, 'member');
            $call('POST', $url($kind, 'missing'), $there, 404);
        }

        config(['app.env' => 'local']);
        foreach (['application', 'database', 'service'] as $kind) {
            foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'foreign' => 404, 'instance' => 404, 'scopedElsewhere' => 404] as $role => $status) {
                $call('POST', $url($kind), $there, $status, $role);
            }
            $call('POST', $url($kind, "other-$kind"), $there, 404);
            foreach ([null, [], ['destination_uuid' => 5], $there + ['migrate_volumes' => 'x'], $there + ['x' => 1, 'y' => 2]] as $body) {
                $call('POST', $url($kind), $body, 422);
            }
            foreach (['missing', 'other-destination', 'builder-destination'] as $destination) {
                $call('POST', $url($kind), ['destination_uuid' => $destination], 404);
            }
            $call('POST', $url($kind), ['destination_uuid' => 'store-destination'], 422);
            $call('POST', $url($kind), ['destination_uuid' => 'store-second'], 422);
        }

        // The servers
        $far = Server::firstWhere('uuid', 'store-far')->id;
        $setting = fn (int $server, array $values) => DB::table('server_settings')->where('server_id', $server)->update($values);
        $setting($far, ['is_usable' => false]);
        $call('POST', $url('application'), $there, 422);
        $setting($far, ['is_usable' => true]);
        DB::table('servers')->where('id', $far)->update(['proxy' => json_encode(['type' => 'TRAEFIK', 'status' => 'exited'])]);
        $call('POST', $url('application'), $there, 422);
        $call('POST', $url('application', 'store-compose'), $there, 422);
        $call('POST', $url('application', 'store-manual'), $there + ['migrate_volumes' => false], 200);
        DB::table('service_applications')->where('uuid', 'store-web')->update(['fqdn' => 'https://web.example.com']);
        $call('POST', $url('service'), $there, 422);
        DB::table('servers')->where('id', $far)->update(['proxy' => json_encode(['type' => 'NONE'])]);
        $setting($f->server->id, ['is_reachable' => false]);
        $call('POST', $url('application'), $there, 422);
        $setting($f->server->id, ['is_reachable' => true]);
        $call->outside(ssh: [['match' => 'docker volume inspect', 'stdout' => '__COOLIFY_VOLUME_ABSENT__']]);
        $call('POST', $url('application'), $there, 422);

        // With a copy of the data, the last job of the chain moves the resource.
        $here = ['match' => 'docker volume inspect', 'stdout' => '__COOLIFY_VOLUME_PRESENT__'];
        $call->outside(ssh: [$here, ['match' => 'docker ps', 'stdout' => json_encode(['ID' => 'one', 'Names' => 'store-application-1', 'Labels' => 'coolify.applicationId=1', 'State' => 'running'])]]);
        $call('POST', $url('application'), $there, 200);
        $call('POST', $url('service'), $there, 200);
        $call('POST', $url('database', 'store-redis'), $there, 200, 'write');
        $call->outside(ssh: [['match' => 'docker inspect --format', 'stdout' => 'volume abcdef']]);
        $call('POST', $url('database', 'store-clickhouse'), $there + ['migrate_volumes' => '1'], 200);

        // Without one, it moves at once, also when the stop fails.
        $call->outside(ssh: [$here, ['match' => 'docker', 'exit_code' => 1, 'stderr' => 'no route to the server']]);
        $call->mayLog('failed to stop application');
        $move = $there + ['migrate_volumes' => false];
        $call('POST', $url('database', 'store-redis'), $move, 200);
        $call->outside(ssh: [$here]);
        DB::table('servers')->where('id', $far)->update(['proxy' => json_encode(['type' => 'TRAEFIK', 'status' => 'running'])]);
        foreach (['store-application', 'store-compose'] as $uuid) {
            $call('POST', $url('application', $uuid), $move, 200);
        }
        $call('POST', $url('service'), $move, 200);
        $call('POST', $url('database'), ['destination_uuid' => 'far-swarm', 'migrate_volumes' => false], 200);
        $call('POST', $url('database'), ['destination_uuid' => 'store-destination'], 200);
        config(['app.env' => 'testing']);
    },
];
