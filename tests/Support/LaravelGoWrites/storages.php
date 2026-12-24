<?php

use App\Models\Application;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\ScheduledVolumeBackup;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use Illuminate\Database\Eloquent\Model;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

return [
    'fixtures' => function (object $f): void {
        $compose = <<<'YAML'
        services:
          web:
            image: nginx
            volumes:
              - './config/app.conf:/etc/app.conf:ro'
              - './free.conf:/etc/free.conf'
              - 'store-data:/shared'
              - type: bind
                source: ./long
                target: /etc/long
                read_only: true
          db:
            image: postgres
            volumes:
              - './init.sql:/init.sql'
        volumes:
          store-data:
            external: true
        YAML;
        $f->sudo = Server::factory()->create(['uuid' => 'store-sudo', 'team_id' => $f->team->id, 'name' => 'sudo', 'ip' => '10.0.0.3', 'user' => 'ubuntu']);
        $f->sudo->settings->update(['is_reachable' => true, 'is_usable' => true]);
        Server::query()->where('team_id', $f->team->id)->update(['private_key_id' => PrivateKey::factory()->create(['team_id' => $f->team->id])->id]);
        $sudo = $f->sudo->standaloneDockers()->firstOrFail();
        $f->rootless = Application::factory()->create(['uuid' => 'store-rootless', 'destination_id' => $sudo->id] + $f->location);
        $f->multiple = Application::factory()->create($f->location + ['uuid' => 'store-multiple']);
        $f->multiple->additional_networks()->attach($sudo->id, ['server_id' => $f->sudo->id]);
        $f->compose = Application::factory()->create($f->location + ['uuid' => 'store-compose', 'build_pack' => 'dockercompose', 'docker_compose_raw' => $compose, 'docker_compose' => $compose]);
        $f->service->forceFill(['docker_compose_raw' => $compose, 'docker_compose' => $compose])->saveQuietly();
        $f->web = ServiceApplication::create(['service_id' => $f->service->id, 'name' => 'web', 'image' => 'nginx']);
        $f->web->forceFill(['uuid' => 'store-web'])->saveQuietly();
        $f->db = ServiceDatabase::create(['service_id' => $f->service->id, 'name' => 'db', 'image' => 'postgres']);
        $f->db->forceFill(['uuid' => 'store-db'])->saveQuietly();
        $f->empty = Service::factory()->create($f->location + ['uuid' => 'store-empty', 'server_id' => $f->server->id]);
        $f->sqlite = Fixtures::database($f, 'sqlite');

        $volume = fn (Model $owner, string $name, array $more = []) => (new LocalPersistentVolume)->forceFill($more + ['uuid' => "store-volume-$name", 'name' => "store-$name", 'mount_path' => "/$name", 'resource_id' => $owner->id, 'resource_type' => $owner->getMorphClass()])->saveQuietly();
        $file = fn (Model $owner, string $name, array $more = []) => (new LocalFileVolume)->forceFill($more + ['uuid' => "store-file-$name", 'fs_path' => "./$name", 'mount_path' => "/$name", 'content' => "secret $name", 'is_directory' => false, 'resource_id' => $owner->id, 'resource_type' => $owner->getMorphClass()])->saveQuietly();
        foreach (['applications' => $f->application, 'databases' => $f->database, 'services' => $f->web] as $type => $owner) {
            $volume($owner, "$type-one");
            $volume($owner, "$type-two");
            $directory = "/data/coolify/$type/".($type === 'services' ? $f->service->uuid : $owner->uuid);
            $file($owner, "$type-plain", ['fs_path' => "$directory/plain.conf"]);
            $file($owner, "$type-relative");
            $file($owner, "$type-binary", ['content' => '[binary file]']);
            $file($owner, "$type-directory", ['fs_path' => "$directory/folder", 'is_directory' => true, 'content' => null]);
            $file($owner, "$type-host", ['fs_path' => '/etc/hosts', 'is_host_file' => true, 'content' => null]);
            $file($owner, "$type-outside", ['fs_path' => '/srv/outside', 'is_directory' => true, 'content' => null]);
            $file($owner, "$type-outside-file", ['fs_path' => '/srv/outside.conf']);
            $file($owner, "$type-detached", ['compose_status' => 'detached']);
            foreach (['two' => LocalPersistentVolume::class, 'directory' => LocalFileVolume::class] as $name => $class) {
                $target = $class::query()->where('uuid', 'store-'.($name === 'two' ? 'volume' : 'file')."-$type-$name")->sole();
                ScheduledVolumeBackup::forceCreate(['uuid' => "store-backup-$type-$name", 'backupable_type' => $class, 'backupable_id' => $target->id, 'team_id' => $f->team->id, 'frequency' => 'daily']);
            }
        }
        $volume($f->db, 'db-data');
        foreach (['compose' => $f->compose, 'web' => $f->web] as $name => $owner) {
            $workdir = $name === 'web' ? $f->service->workdir() : $f->compose->workdir();
            foreach (['app.conf' => './config/app.conf', 'free.conf' => './free.conf', 'long' => './long'] as $mount => $path) {
                $file($owner, "$name-".strtok($mount, '.'), ['fs_path' => $workdir.substr($path, 1), 'mount_path' => "/etc/$mount"]);
            }
        }
        $file($f->db, 'db-init', ['fs_path' => $f->service->workdir().'/init.sql', 'mount_path' => '/init.sql']);
        $file($f->multiple, 'multiple', ['fs_path' => $f->multiple->workdir().'/many.conf']);
        $file($f->rootless, 'rootless', ['fs_path' => $f->rootless->workdir().'/root.conf']);
        $volume($f->sqlite, 'sqlite-linked', ['name' => 'store-linked']);
        $volume($f->sqlite, 'sqlite-external', ['name' => 'store-data']);
        $volume($f->sqlite, 'sqlite-free', ['name' => 'store-free']);
        $volume($f->application, 'mounted', ['name' => 'store-linked', 'mount_path' => '/linked', 'standalone_sqlite_id' => $f->sqlite->id]);
        $volume($f->other->application, 'foreign');
    },
    'run' => function (object $f, Calls $call): void {
        $confined = ['match' => 'readlink -f', 'stdout' => 'OK'];
        $noLink = ['match' => 'test -L', 'stdout' => 'OK'];
        $isFile = ['match' => 'test -f', 'stdout' => 'OK'];
        $isDirectory = ['match' => 'test -d', 'stdout' => 'OK'];
        foreach (['applications' => $f->application, 'databases' => $f->database, 'services' => $f->service] as $type => $resource) {
            $storages = "/api/v1/$type/$resource->uuid/storages";
            $part = $type === 'services' ? ['resource_uuid' => 'store-web'] : [];
            $volume = $part + ['type' => 'persistent', 'name' => 'new', 'mount_path' => '/new'];
            $file = $part + ['type' => 'file', 'mount_path' => '/app/new.conf'];
            $change = ['type' => 'file', 'uuid' => "store-file-$type-plain", 'content' => 'x'];

            foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
                $call('POST', $storages, $volume, $status, $role);
                $call('PATCH', $storages, $change, $status, $role);
                $call('DELETE', "$storages/store-volume-$type-one", null, $status, $role);
            }
            $call('DELETE', "$storages/store-volume-$type-one", null, 403, 'write');
            $call('DELETE', "$storages/store-volume-$type-one", ['uuid' => 'missing'], 404);

            // Validation of new storages
            foreach ([
                ['type' => 'other'], ['type' => null], ['type' => 5], ['name' => 5], ['name' => 'a b'], ['name' => '-a'], ['name' => null], ['mount_path' => null], ['mount_path' => 'relative'], ['mount_path' => '/a:b'],
                ['mount_path' => '/a b'], ['mount_path' => "/a'b"], ['mount_path' => '/a/../b'], ['content' => 'x'], ['is_directory' => false, 'fs_path' => null], ['is_directory' => 'x'], ['is_host_file' => 5], ['fs_path' => 5], ['content' => 5], ['host_path' => '/x', 'other' => 1],
            ] as $body) {
                $call('POST', $storages, $body + $volume, 422);
            }
            foreach ([
                ['name' => 'x'], ['name' => null], ['mount_path' => null], ['mount_path' => 5], ['is_directory' => true, 'is_host_file' => true], ['is_directory' => true], ['is_directory' => true, 'fs_path' => ''], ['is_directory' => true, 'fs_path' => '/srv/$(id)'],
                ['is_directory' => true, 'fs_path' => '/srv/../etc'], ['is_directory' => true, 'fs_path' => './../x'], ['is_directory' => true, 'fs_path' => '/srv', 'mount_path' => '/a/../b'], ['is_directory' => true, 'fs_path' => '/srv\\x'],
                ['is_host_file' => true], ['is_host_file' => true, 'fs_path' => '/etc/hosts', 'content' => 'x'], ['is_host_file' => true, 'fs_path' => 'etc/hosts'], ['is_host_file' => true, 'fs_path' => '/etc/'], ['is_host_file' => true, 'fs_path' => '/etc/./hosts'],
                ['is_host_file' => true, 'fs_path' => '/etc/hosts', 'mount_path' => '/a;b'], ['mount_path' => '/a`b`'], ['mount_path' => '../b'], ['mount_path' => 'a\\b'], ['fs_path' => '/srv/x|y'], ['fs_path' => '../../x'],
            ] as $body) {
                $call('POST', $storages, $body + $file, 422);
            }
            if ($part) {
                $call('POST', $storages, ['resource_uuid' => null] + $volume, 422);
                $call('POST', $storages, ['resource_uuid' => 'missing'] + $volume, 404);
                $call('POST', $storages, ['resource_uuid' => 'store-db'] + $volume, 201);
            }
            foreach (['POST', 'PATCH'] as $method) {
                $call($method, $storages, [], 400);
                $call($method, $storages, '{"type":', 400);
            }
            $call('POST', $storages, ['uuid' => 'missing'] + $volume, 404);
            $call('POST', $storages, ['uuid' => $resource->uuid] + $volume, 422);

            // New volumes and files
            $call('POST', $storages, $volume, 201);
            $call('POST', $storages, $volume, 422);
            $call('POST', $storages, ['name' => 'granted', 'mount_path' => '/a//b/'] + $volume, 201, 'granted');
            $call('POST', $storages, ['name' => 'write'] + $volume, 201, 'write');
            $call('POST', $storages, $file, 201, 'write');
            $call('POST', $storages, $file + ['content' => 'x'], 403, 'write');
            $call('POST', $storages, ['mount_path' => 'relative//x.conf'] + $file + ['content' => "a\nb"], 201);
            $call('POST', $storages, ['mount_path' => '/scoped.conf'] + $file + ['content' => 'x', 'is_directory' => '0'], 201, 'scoped');
            $call('POST', $storages, ['mount_path' => '/null.conf'] + $file + ['content' => null], 201);
            $call->outside(ssh: [$confined]);
            $call('POST', $storages, ['mount_path' => '/inside.conf', 'fs_path' => './sub/inside.conf', 'content' => 'x'] + $file, 201);
            $call('POST', $storages, ['mount_path' => '/bare.conf', 'fs_path' => 'bare.conf'] + $file, 201, 'write');
            $call('POST', $storages, ['mount_path' => '/folder', 'fs_path' => './folder', 'is_directory' => true] + $file, 201, 'write');
            $call('POST', $storages, ['mount_path' => '/out', 'fs_path' => '/srv/out', 'is_directory' => true] + $file, 403, 'write');
            $call('POST', $storages, ['mount_path' => '/out.conf', 'fs_path' => '/srv/out.conf'] + $file, 403, 'write');
            $call->outside(ssh: [['match' => 'readlink -f', 'stdout' => 'NOK'], ['match' => '-L', 'stdout' => 'NOK']]);
            $call('POST', $storages, ['mount_path' => '/link', 'fs_path' => './link', 'is_directory' => true] + $file, 422);
            $call('POST', $storages, ['mount_path' => '/link', 'fs_path' => '/srv/link.conf'] + $file, 422);
            $call->outside(ssh: [['match' => 'sh', 'exit_code' => 255, 'stderr' => 'Connection refused']]);
            $call('POST', $storages, ['mount_path' => '/link', 'fs_path' => './link', 'is_directory' => true] + $file, 422);
            $call->outside(ssh: [$noLink]);
            $call('POST', $storages, ['mount_path' => '/out', 'fs_path' => '/srv/out/', 'is_directory' => true] + $file, 201);
            $call('POST', $storages, ['mount_path' => '/out.conf', 'fs_path' => '/srv/out.conf'] + $file, 201);
            $call('POST', $storages, ['mount_path' => '/host.conf', 'fs_path' => '/etc//hosts', 'is_host_file' => true] + $file, 201, 'write');

            // Changes
            foreach ([['uuid' => 5], ['id' => 'x'], ['type' => null], ['type' => 'x'], ['is_preview_suffix_enabled' => 'x'], ['name' => 'a b'], ['mount_path' => 5], ['content' => 5], ['fs_path' => '/x'], ['name' => 'a'], ['uuid' => null], ['uuid' => '', 'id' => 0]] as $body) {
                $call('PATCH', $storages, $body + $change, 422);
            }
            $call('PATCH', $storages, ['type' => 'persistent', 'uuid' => "store-volume-$type-one", 'mount_path' => 'relative'], 422);
            $call('PATCH', $storages, ['type' => 'persistent', 'uuid' => "store-volume-$type-one", 'content' => 'x'], 422);
            $call('PATCH', $storages, ['type' => 'persistent', 'uuid' => "store-file-$type-plain"], 404);
            $call('PATCH', $storages, ['type' => 'persistent', 'uuid' => 'store-volume-foreign'], 404);
            $call('PATCH', $storages, ['type' => 'file', 'id' => 999999], 404);
            $call('PATCH', $storages, ['type' => 'persistent', 'uuid' => "store-volume-$type-one", 'is_preview_suffix_enabled' => false], 200, 'write');
            $status = $part ? 422 : 200;
            $call('PATCH', $storages, ['type' => 'persistent', 'uuid' => "store-volume-$type-one", 'name' => 'renamed', 'mount_path' => '/renamed/'], $status);
            $call('PATCH', $storages, ['type' => 'persistent', 'uuid' => "store-volume-$type-one", 'name' => "store-$type-two"], 422);
            $call('PATCH', $storages, $change, 403, 'write');
            $call('PATCH', $storages, ['content' => "secret $type-plain"] + $change, 200, 'write');
            $call('PATCH', $storages, $change);
            $call('PATCH', $storages, ['content' => null, 'mount_path' => 'moved'] + $change, 200, 'scoped');
            $call('PATCH', $storages, ['type' => 'file', 'id' => LocalFileVolume::query()->where('uuid', "store-file-$type-relative")->value('id'), 'mount_path' => '/moved', 'is_preview_suffix_enabled' => 0], 200, 'write');
            $call('PATCH', $storages, ['uuid' => "store-file-$type-host", 'content' => 'x'] + $change, 200, 'write');
            $call('PATCH', $storages, ['uuid' => "store-file-$type-directory", 'mount_path' => '/x', 'type' => 'file']);
            $call('PATCH', $storages, ['uuid' => "store-file-$type-binary", 'mount_path' => '/b', 'type' => 'file']);
            $call('PATCH', $storages, ['uuid' => "store-file-$type-detached", 'type' => 'file'], $type === 'databases' ? 200 : 422);

            // Deletions
            $call('DELETE', "$storages/missing", null, 404);
            $call('DELETE', "$storages/store-volume-foreign", null, 404);
            $call('DELETE', "$storages/store-volume-$type-one", null, $status);
            $call('DELETE', "$storages/store-volume-$type-two", null, 422);
            $call('DELETE', "$storages/store-file-$type-directory", null, 422);
            $call->outside(ssh: [$confined, $isFile]);
            $call('DELETE', "$storages/store-file-$type-plain", null, 200, 'granted');
            $call->outside(ssh: [$confined, ['match' => 'test -f', 'stdout' => 'NOK'], $isDirectory]);
            $call('DELETE', "$storages/store-file-$type-relative", null, 200, 'scoped');
            $call->outside(ssh: [$noLink]);
            foreach (['host', 'outside', 'outside-file', 'detached'] as $name) {
                $call('DELETE', "$storages/store-file-$type-$name");
            }
            $call->outside(ssh: [['match' => 'readlink -f', 'stdout' => 'NOK']]);
            $call->mayLog('resolved path must stay inside');
            $call('DELETE', "$storages/store-file-$type-binary", null, 500);
            $call->mayLog();
            $call->outside();
        }

        // Compose
        foreach (['applications/store-compose' => 'compose', 'services/store-service' => 'web'] as $path => $name) {
            foreach (['app' => 422, 'long' => 422, 'free' => 200] as $file => $status) {
                $call('PATCH', "/api/v1/$path/storages", ['type' => 'file', 'uuid' => "store-file-$name-$file", 'content' => 'x', 'mount_path' => "/etc/$file"], $status);
                $call('PATCH', "/api/v1/$path/storages", ['type' => 'file', 'uuid' => "store-file-$name-$file", 'is_preview_suffix_enabled' => false]);
            }
            foreach (['app' => 422, 'long' => 422, 'free' => 200] as $file => $status) {
                $call->outside(ssh: [$confined, $isFile]);
                $call('DELETE', "/api/v1/$path/storages/store-file-$name-$file", null, $status);
            }
        }
        $call('DELETE', '/api/v1/services/store-service/storages/store-volume-db-data', null, 422);
        $call('DELETE', '/api/v1/services/store-service/storages/store-file-db-init');

        // Servers
        $call->outside(ssh: [$confined, $isFile]);
        $call('POST', '/api/v1/applications/store-multiple/storages', ['type' => 'persistent', 'name' => 'x', 'mount_path' => '/x'], 422);
        $call('POST', '/api/v1/applications/store-multiple/storages', ['type' => 'file', 'mount_path' => '/x', 'content' => 'x'], 201);
        $call('DELETE', '/api/v1/applications/store-multiple/storages/store-file-multiple');
        $call('POST', '/api/v1/applications/store-rootless/storages', ['type' => 'file', 'mount_path' => '/x', 'fs_path' => './x', 'is_directory' => true], 201);
        $call('DELETE', '/api/v1/applications/store-rootless/storages/store-file-rootless');

        // SQLite volumes that an application mounts
        foreach (['linked' => 422, 'external' => 422, 'free' => 200] as $name => $status) {
            $call('DELETE', "/api/v1/databases/store-sqlite/storages/store-volume-sqlite-$name", null, $status);
        }
        $call('DELETE', '/api/v1/applications/store-application/storages/store-volume-mounted');
    },
];
