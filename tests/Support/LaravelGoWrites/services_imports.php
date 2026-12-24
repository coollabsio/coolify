<?php

use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use Illuminate\Support\Facades\Cache;
use Spatie\Activitylog\Models\Activity;
use Tests\Support\LaravelGoWrites\Support\Calls;

/*
 * Imports into the databases of a service. The case databases_imports compares the import itself in detail.
 */
return [
    'fixtures' => function (object $f): void {
        $key = PrivateKey::factory()->create(['team_id' => $f->team->id])->id;
        Server::query()->where('team_id', $f->team->id)->update(['private_key_id' => $key]);
        $sudo = Server::factory()->create(['uuid' => 'store-sudo', 'team_id' => $f->team->id, 'name' => 'sudo', 'ip' => '10.0.1.2', 'user' => 'deployer', 'private_key_id' => $key]);
        $sudo->settings->update(['is_reachable' => true, 'is_usable' => true]);
        $swarm = SwarmDocker::withoutEvents(fn () => SwarmDocker::forceCreate(['uuid' => 'store-swarm-docker', 'name' => 'swarm', 'network' => 'swarm', 'server_id' => $f->server->id]));
        $stack = function (string $name, array $location, Server $server): void {
            $service = Service::forceCreate($location + ['uuid' => "store-$name", 'name' => $name, 'server_id' => $server->id, 'docker_compose_raw' => "services:\n  db:\n    image: postgres:16\n"]);
            foreach (['pg' => 'postgres:16', 'gis' => 'registry.example.com:5000/postgis/postgis:16', 'supabase' => 'supabase/postgres:15', 'maria' => 'bitnami/mariadb:11', 'mysql' => 'mysql:8', 'mongo' => 'mongo:7', 'cassandra' => 'cassandra:5', 'redis' => 'redis:7', 'custom' => 'example/db:1', 'stopped' => 'postgres:16'] as $part => $image) {
                ServiceDatabase::forceCreate(['uuid' => "store-$name-$part", 'name' => $part, 'image' => $image, 'service_id' => $service->id, 'status' => $part === 'stopped' ? 'exited' : 'running:healthy', 'custom_type' => $part === 'custom' ? 'mysql' : null]);
            }
        };
        $on = fn (string $type, int $id): array => ['environment_id' => $f->environment->id, 'destination_type' => $type, 'destination_id' => $id];
        $stack('stack', $f->location, $f->server);
        $stack('onsudo', $on(StandaloneDocker::class, $sudo->standaloneDockers()->sole()->id), $sudo);
        $stack('onswarm', $on(SwarmDocker::class, $swarm->id), $f->server);
        S3Storage::forceCreate(['uuid' => 'store-s3', 'name' => 'store-s3', 'region' => 'eu-central-1', 'key' => 'key', 'secret' => 'secret', 'bucket' => 'bucket', 'endpoint' => 'http://93.184.216.34', 'team_id' => $f->team->id, 'is_usable' => true]);
    },
    'run' => function (object $f, Calls $call): void {
        $call->random(['operation_uuid', 'operationUuid']);
        $url = fn (string $part, string $stack = 'stack'): string => "/api/v1/services/store-$stack/databases/store-$stack-$part/imports";
        $server = ['source' => 'server', 'path' => '/backups/dump.sql'];
        $own = fn (string $part, string $stack = 'stack'): string => "/data/coolify/backups/databases/store-{$f->team->id}/any-$part-store-$stack/pg-dump.dmp";
        $room = [['match' => 'docker info', 'stdout' => '/var/lib/docker'], ['match' => 'df -Pk', 'stdout' => "Filesystem 1024-blocks Used Available\n/dev/a 1 1 99999999"]];
        $file = [['match' => 'stat -c', 'stdout' => '4096'], ['match' => 'od -An', 'stdout' => ' 50 47 44 4d 50 01'], ...$room];
        $import = function (string $url, array $body, int $status = 202, string $role = 'root') use ($call): void {
            $call('POST', $url, $body, $status, $role);
            Activity::query()->delete();
        };
        $call->outside($file);

        // Access
        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
            $import($url('pg'), $server, $status, $role);
        }
        $import($url('missing'), $server, 404);
        $import(str_replace('services/store-stack', 'services/store-onsudo', $url('pg')), $server, 404);
        $import(str_replace('services/store-stack', 'services/other-service', $url('pg')), $server, 404);
        $import($url('pg'), $server, 403, 'granted');
        $import($url('pg'), ['path' => $own('mysql')] + $server, 403, 'granted');
        $import($url('pg'), ['path' => $own('pg', 'onsudo')] + $server, 403, 'granted');
        $import($url('pg'), ['path' => $own('pg')] + $server, 202, 'granted');

        // State
        $import($url('pg'), ['source' => 'ftp', 'x' => 1], 422);
        $import($url('stopped'), $server, 422);
        $import($url('redis'), $server, 422);
        $import($url('pg', 'onswarm'), $server, 501);
        Cache::put('database-operation-pending:store-stack-pg', 'someone', 600);
        $import($url('pg'), $server, 409);
        Cache::forget('database-operation-pending:store-stack-pg');

        // Each engine
        foreach (['pg', 'gis', 'supabase', 'maria', 'mysql', 'mongo', 'cassandra', 'custom'] as $part) {
            $import($url($part), $server);
            $import($url($part), ['dump_all' => true, 'replace_existing' => true, 'keep_owners' => true, 'restore_mysql_users' => true] + $server);
        }
        $import($url('pg', 'onsudo'), $server);
        $call->outside($room, [['match' => 'HEAD ', 'status' => 200, 'headers' => ['Content-Length' => 4096]]]);
        foreach (['stack', 'onsudo'] as $stack) {
            $import($url('pg', $stack), ['source' => 's3', 's3_storage_uuid' => 'store-s3', 'path' => 'dumps/a.sql.gz']);
        }

        // An upload
        $upload = '6f0d1a52-6d0d-4b63-9a53-1f1a2b3c4d5e';
        $call->files(["upload/imports/{$f->team->id}/store-stack-pg/$upload/restore" => 'SELECT 1;']);
        $import($url('mysql'), ['source' => 'upload', 'upload_id' => $upload], 422);
        $import($url('pg'), ['source' => 'upload', 'upload_id' => $upload]);
        $call->files([]);
    },
];
