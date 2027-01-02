<?php

use App\Models\InstanceSettings;
use App\Models\Server;
use App\Models\SwarmDocker;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

return [
    'fixtures' => function (object $f): void {
        $f->public = Fixtures::database($f, 'mysql', ['is_public' => true, 'public_port' => 13306]);
        $server = function (string $name, array $settings = []) use ($f): Server {
            $server = Server::factory()->create(['uuid' => "store-$name", 'team_id' => $f->team->id, 'name' => $name, 'ip' => '10.0.1.'.strlen($name)]);
            $server->settings->update($settings + ['is_reachable' => true, 'is_usable' => true]);

            return $server;
        };
        $server('builder', ['server_role' => 'build']);
        $server('empty')->standaloneDockers()->delete();
        $double = $server('double');
        $double->standaloneDockers()->sole()->forceFill(['uuid' => 'store-double-first'])->save();
        SwarmDocker::withoutEvents(fn () => SwarmDocker::forceCreate(['uuid' => 'store-double-swarm', 'name' => 'swarm', 'network' => 'swarm', 'server_id' => $double->id]));
        InstanceSettings::query()->update(['public_ipv4' => '192.0.2.10']);
    },
    'run' => function (object $f, Calls $call): void {
        $call->random([
            'postgres_password', 'mysql_root_password', 'mysql_password', 'mariadb_root_password', 'mariadb_password', 'mongo_initdb_root_password',
            'keydb_password', 'dragonfly_password', 'clickhouse_admin_password', 'influxdb_admin_password', 'influxdb_admin_token', 'value',
        ]);
        $url = '/api/v1/databases/postgresql';
        $place = ['project_uuid' => 'store-project', 'environment_name' => $f->environment->name, 'server_uuid' => 'store-server'];

        // Access
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404, 'scopedResource' => 403] as $role => $status) {
            $call('POST', $url, $place, $status, $role);
        }
        $call('POST', $url, ['instant_deploy' => true] + $place, 403, 'write');
        $call('POST', $url, '{"instant_deploy": true', 400, 'write');
        $call('POST', $url, null, 400);
        $call('POST', $url, ['tags' => ['brand new']] + $place, 403, 'granted');

        // Location
        foreach ([
            [['project_uuid' => 'other-project'] + $place, 404],
            [array_diff_key($place, ['project_uuid' => 1]), 404],
            [array_diff_key($place, ['environment_name' => 1]), 422],
            [['environment_name' => 'missing'] + $place, 422],
            [['environment_name' => 'missing', 'environment_uuid' => 'store-environment'] + $place, 201],
            [['environment_name' => null, 'environment_uuid' => 'other-environment'] + $place, 422],
            [['server_uuid' => 'other-server'] + $place, 404],
            [['server_uuid' => 'store-builder'] + $place, 422],
            [['server_uuid' => 'store-empty'] + $place, 400],
            [['server_uuid' => 'store-double'] + $place, 400],
            [['server_uuid' => 'store-double', 'destination_uuid' => 'store-destination'] + $place, 422],
            [['server_uuid' => 'store-double', 'destination_uuid' => 'store-double-swarm'] + $place, 201],
            [['destination_uuid' => 'ignored'] + $place, 201],
            [['x' => 1, 'y' => 2] + $place, 422],
        ] as [$body, $status]) {
            $call('POST', $url, $body, $status);
        }

        // Fields
        foreach ([
            ['name' => 5], ['name' => null], ['name' => 'a'], ['name' => '<script>'], ['name' => 'fine', 'description' => 'bad `value`'],
            ['image' => 5], ['image' => null], ['image' => 'postgres:sha256:abc'], ['image' => 'postgres:$(id)'], ['image' => 'post gres'], ['image' => str_repeat('a', 256)],
            ['is_public' => 'yes', 'public_port' => 15000], ['public_port' => 'abc'], ['public_port' => 80], ['public_port' => 70000], ['public_port_timeout' => 0],
            ['limits_memory' => ['a']], ['limits_memory_swappiness' => 'x'], ['limits_cpus' => 'x'], ['limits_cpuset' => 'x'], ['limits_cpu_shares' => 'x'],
            ['instant_deploy' => 'x'], ['tags' => 'x'], ['tags' => ['a']], ['tags' => ['<b>a</b>']], ['tags' => [5]],
            ['environment_uuid' => 5], ['destination_uuid' => 5], ['mysql_user' => 'app'],
            ['postgres_user' => 'a b'], ['postgres_password' => "a'b"], ['postgres_db' => str_repeat('a', 64)], ['postgres_initdb_args' => 5],
            ['postgres_conf' => 'not base64!'], ['postgres_conf' => 5], ['postgres_conf' => null], ['postgres_conf' => base64_encode("\xff\xfe")],
        ] as $fields) {
            $call('POST', $url, $fields + $place, 422);
        }
        $call('POST', $url, ['is_public' => true, 'public_port' => 13306] + $place, 400);

        // Every engine: generated values, and then all fields
        $shared = [
            'name' => 'My database (ü)', 'description' => "It's here", 'limits_memory' => 536870912, 'limits_memory_swap' => '1g', 'limits_memory_swappiness' => 10,
            'limits_memory_reservation' => 0, 'limits_cpus' => 1.5, 'limits_cpuset' => '0-1', 'limits_cpu_shares' => 512, 'tags' => ['New Tag', 'store-tag'],
        ];
        $conf = base64_encode("max_connections = 5\n# ü\n");
        foreach ([
            'postgresql' => ['image' => 'postgres:16-alpine', 'postgres_user' => 'app', 'postgres_password' => 'secret-1', 'postgres_db' => 'app', 'postgres_initdb_args' => '--x', 'postgres_host_auth_method' => 'trust', 'postgres_conf' => $conf],
            'mysql' => ['image' => 'mysql:8', 'mysql_root_password' => 'secret-1', 'mysql_password' => 'secret-2', 'mysql_user' => 'app', 'mysql_database' => 'app', 'mysql_conf' => $conf],
            'mariadb' => ['image' => 'mariadb:11', 'mariadb_conf' => $conf, 'mariadb_root_password' => 'secret-1', 'mariadb_user' => 'app', 'mariadb_password' => 'secret-2', 'mariadb_database' => 'app'],
            'mongodb' => ['image' => 'mongo:7', 'mongo_conf' => $conf, 'mongo_initdb_root_username' => 'app', 'mongo_initdb_root_password' => 'secret-1', 'mongo_initdb_database' => 'app'],
            'redis' => ['image' => 'redis:7', 'redis_password' => 'secret-1', 'redis_conf' => $conf],
            'keydb' => ['keydb_password' => 'secret-1', 'keydb_conf' => $conf],
            'dragonfly' => ['dragonfly_password' => 'secret-1'],
            'clickhouse' => ['clickhouse_admin_user' => 'app', 'clickhouse_admin_password' => 'secret-1'],
            'influxdb' => ['influxdb_admin_user' => 'app', 'influxdb_admin_password' => 'secret-1', 'influxdb_admin_token' => 'secret-2', 'influxdb_org' => 'org', 'influxdb_bucket' => 'bucket'],
            'sqlite' => ['sqlite_databases' => 'app.db,other.db'],
        ] as $engine => $fields) {
            $url = "/api/v1/databases/$engine";
            $public = $engine === 'sqlite' ? [] : ['is_public' => true, 'public_port' => 20000 + crc32($engine) % 9000, 'public_port_timeout' => 60];
            $call('POST', $url, $place, 201);
            $call('POST', $url, $fields + $shared + $public + ['instant_deploy' => true] + $place, 201);
            $call('POST', $url, array_fill_keys(array_keys($fields), ['x']) + $place, 422);
            $call('POST', $url, ['unknown_user' => 'x', 'public_port' => 30000] + $place, 422);
            $call('POST', $url, [($engine === 'mysql' ? 'keydb' : 'mysql').'_password' => 'secret'] + $place, 422);
            $call('POST', $url, $place, 201, 'write');
            $call('POST', $url, $place, 201, 'granted');
            $call('POST', $url, $place, 403, 'member');
        }
        $url = '/api/v1/databases/postgresql';
        $call('POST', $url, ['is_public' => true] + $place, 201);
        $call('POST', $url, ['is_public' => true, 'public_port' => '15432'] + $place, 201);
        foreach (['supabase/postgres:15.1', 'ghcr.io/supabase/postgres:17', 'postgres@sha256:'.str_repeat('a', 64), 'pgvector/pgvector:pg18', 'pgvector/pgvector:pg17'] as $image) {
            $call('POST', $url, ['image' => $image] + $place, 201);
        }
        $call('POST', $url, ['image' => 'supabase/postgres:15.1', 'postgres_user' => 'app'] + $place, 201);
    },
];
