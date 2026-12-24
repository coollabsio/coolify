<?php

use App\Models\Application;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\SslCertificate;
use Illuminate\Support\Facades\Cache;
use phpseclib3\Crypt\EC;
use Spatie\Activitylog\Models\Activity;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

return [
    'fixtures' => function (object $f): void {
        foreach (array_diff(Fixtures::databaseKinds(), ['postgresql']) as $kind) {
            $f->$kind = Fixtures::database($f, $kind, ['status' => 'running:healthy']);
        }
        $f->taken = Fixtures::database($f, 'mysql', ['uuid' => 'store-taken', 'is_public' => true, 'public_port' => 13306]);
        // Older versions stored a public database without a port.
        $f->portless = Fixtures::database($f, 'mysql', ['uuid' => 'store-portless', 'is_public' => true]);
        $f->secured = Fixtures::database($f, 'mysql', ['uuid' => 'store-secured', 'enable_ssl' => true]);
        $f->mounted = Fixtures::database($f, 'sqlite', ['uuid' => 'store-mounted']);
        LocalPersistentVolume::create(['name' => 'sqlite-data-store-mounted', 'mount_path' => '/data', 'resource_id' => $f->application->id, 'resource_type' => Application::class, 'standalone_sqlite_id' => $f->mounted->id]);
        Application::factory()->create($f->location + ['uuid' => 'store-compose', 'name' => 'compose app', 'build_pack' => 'dockercompose', 'docker_compose_raw' => "services:\n  app:\n    image: nginx\n    volumes: ['db:/data']\nvolumes:\n  db:\n    external: true\n    name: sqlite-data-store-mounted\n"]);
        // The start of ClickHouse runs a command on the server.
        $f->server->private_key_id = PrivateKey::forceCreate(['uuid' => 'store-ssh-key', 'name' => 'ssh', 'team_id' => $f->team->id, 'private_key' => EC::createKey('Ed25519')->toString('OpenSSH')])->id;
        $f->server->saveQuietly();
        SslCertificate::create(['server_id' => $f->server->id, 'is_ca_certificate' => true, 'ssl_certificate' => 'ca', 'ssl_private_key' => 'key', 'common_name' => 'Coolify CA Certificate', 'valid_until' => '2036-01-01 00:00:00']);
    },
    'run' => function (object $f, Calls $call): void {
        $url = "/api/v1/databases/{$f->database->uuid}";

        // Access
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404, 'scopedResource' => 404] as $role => $status) {
            $call('PATCH', $url, ['name' => 'new'], $status, $role);
        }
        $call('PATCH', "/api/v1/databases/{$f->other->database->uuid}", ['name' => 'new'], 404);
        $call('PATCH', '/api/v1/databases/missing', ['name' => 'new'], 404);
        $call('PATCH', $url, null, 400);
        $call('PATCH', $url, ['uuid' => 'store-redis', 'name' => 'new'], 422);
        $call('PATCH', $url, ['uuid' => 'missing', 'name' => 'new'], 404);
        $call('PATCH', $url, ['instant_deploy' => true], 403, 'write');
        $call('PATCH', $url, ['is_public' => true, 'public_port' => 15000], 403, 'write');
        $call('PATCH', $url, ['name' => 'by granted', 'redact_all_env_values_in_logs' => true, 'include_coolify_default_variables' => false], 200, 'granted');
        $call('PATCH', $url, ['name' => 'by scoped'], 200, 'scoped');

        // Validation
        foreach ([
            ['name' => 5], ['name' => null], ['description' => '`x`'], ['image' => 'a b'], ['is_public' => 'x'], ['public_port' => 80], ['public_port' => 'x'], ['public_port_timeout' => 0],
            ['limits_memory' => 5], ['limits_cpus' => 'x'], ['limits_cpuset' => 'x'], ['instant_deploy' => 'x'], ['redact_all_env_values_in_logs' => 'x', 'include_coolify_default_variables' => 'x', 'is_log_drain_enabled' => 'x'],
            ['is_log_drain_enabled' => true], ['is_public' => true], ['is_public' => true, 'public_port' => null], ['mysql_user' => 'app', 'x' => 1],
            ['postgres_user' => 'a b', 'health_check_interval' => 0, 'x' => 1], ['postgres_conf' => 'x!', 'postgres_user' => 'a b'], ['postgres_conf' => 5],
            ['health_check_enabled' => 'x', 'health_check_timeout' => 0, 'health_check_retries' => 'x', 'health_check_start_period' => -1],
        ] as $body) {
            $call('PATCH', $url, $body, 422);
        }
        $call('PATCH', $url, ['is_public' => true, 'public_port' => 13306], 400);

        // Every engine
        $conf = base64_encode("a = 1\n# ü\n");
        $shared = [
            'name' => 'Renamed (ü)', 'description' => null, 'image' => 'custom:2', 'limits_memory' => '512m', 'limits_memory_swap' => '1g', 'limits_memory_swappiness' => 10, 'limits_memory_reservation' => '1m',
            'limits_cpus' => '1.5', 'limits_cpuset' => null, 'limits_cpu_shares' => 512, 'health_check_enabled' => false, 'health_check_interval' => 9, 'health_check_timeout' => '8', 'health_check_retries' => 7, 'health_check_start_period' => 0,
        ];
        foreach ([
            'postgresql' => ['postgres_user' => 'root', 'postgres_password' => 'changed', 'postgres_db' => 'main', 'postgres_initdb_args' => '--x', 'postgres_host_auth_method' => 'trust', 'postgres_conf' => $conf],
            'mysql' => ['mysql_root_password' => 'changed', 'mysql_password' => 'changed', 'mysql_user' => 'main', 'mysql_database' => 'main', 'mysql_conf' => $conf],
            'mariadb' => ['mariadb_conf' => $conf, 'mariadb_root_password' => 'changed', 'mariadb_user' => 'main', 'mariadb_password' => 'changed', 'mariadb_database' => 'main'],
            'mongodb' => ['mongo_conf' => $conf, 'mongo_initdb_root_username' => 'main', 'mongo_initdb_root_password' => 'changed', 'mongo_initdb_database' => 'main'],
            'keydb' => ['keydb_password' => 'changed', 'keydb_conf' => $conf],
            'dragonfly' => ['dragonfly_password' => 'changed'],
            'clickhouse' => ['clickhouse_admin_user' => 'main', 'clickhouse_admin_password' => 'changed'],
            'influxdb' => ['influxdb_admin_user' => 'main', 'influxdb_admin_password' => 'changed', 'influxdb_admin_token' => 'changed', 'influxdb_org' => 'main', 'influxdb_bucket' => 'main'],
            'redis' => ['redis_password' => 'changed', 'redis_conf' => $conf],
            'sqlite' => ['sqlite_databases' => 'main.db'],
        ] as $engine => $fields) {
            $database = $engine === 'postgresql' ? $f->database : $f->$engine;
            $url = "/api/v1/databases/$database->uuid";
            $call('PATCH', $url, $fields + $shared, 200, 'write');
            $call('PATCH', $url, $fields + $shared, 200, 'write');
            $call('PATCH', $url, array_map(fn ($value) => $value === $conf ? 'x!' : ['x'], $fields), 422);
            if ($engine !== 'sqlite') {
                $call('PATCH', $url, ['is_public' => true, 'public_port' => 15000, 'public_port_timeout' => 60]);
                $call('PATCH', $url, ['public_port' => 15000]);
                $call('PATCH', $url, ['public_port' => null], 422);
                $call('PATCH', $url, ['is_public' => false]);
                $call('PATCH', $url, ['public_port' => null, 'public_port_timeout' => null]);
            }
        }
        $call('PATCH', '/api/v1/databases/store-sqlite', ['is_public' => true, 'public_port' => 15000], 422);
        $call('PATCH', '/api/v1/databases/store-portless', ['name' => 'still editable']);
        $call('PATCH', '/api/v1/databases/store-portless', ['is_public' => true], 422);
        $call('PATCH', '/api/v1/databases/store-influxdb', ['influxdb_org' => 'other']);
        $f->influxdb->forceFill(['started_at' => '2026-01-01 00:00:00'])->saveQuietly();
        $call('PATCH', '/api/v1/databases/store-influxdb', ['influxdb_org' => 'a b', 'influxdb_bucket' => 'x', 'name' => 'x'], 422);
        $f->server->settings()->update(['logdrain_type' => 'axiom']);
        $call('PATCH', '/api/v1/databases/store-keydb', ['is_log_drain_enabled' => true, 'redact_all_env_values_in_logs' => false, 'name' => 'drained']);

        // Start, stop and restart
        $url = '/api/v1/databases/store-mysql';
        foreach (['anonymous' => 401, 'read' => 403, 'write' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
            foreach (['start', 'stop', 'restart'] as $action) {
                $call('POST', "$url/$action", null, $status, $role);
            }
            $call('DELETE', $url, null, $status, $role);
        }
        $call('POST', "$url/start", null, 400);
        $call('POST', '/api/v1/databases/store-taken/stop', null, 400);
        $call('POST', "$url/stop", null, 200, 'deploy');
        $call('POST', "$url/stop?docker_cleanup=false", null, 200, 'granted');
        $call('POST', "$url/stop", ['docker_cleanup' => 0]);
        $call('POST', "$url/restart", null, 200, 'deploy');
        $call('POST', "$url/restart", null, 409);
        $call('PATCH', $url, ['instant_deploy' => true, 'name' => 'refused'], 409);
        $call('POST', '/api/v1/databases/store-taken/start', null, 200, 'granted');
        $call('POST', '/api/v1/databases/store-taken/start', null, 409);
        $call('POST', '/api/v1/databases/store-secured/start');
        $call('PATCH', '/api/v1/databases/store-redis', ['instant_deploy' => true, 'name' => 'restarted']);

        // Running and stale operations
        $activity = fn (string $uuid, array $properties, string $at, string $description = '[]') => Activity::withoutTimestamps(fn () => Activity::forceCreate([
            'log_name' => 'default', 'description' => $description, 'event' => 'inline', 'created_at' => $at, 'updated_at' => $at, 'properties' => ['type_uuid' => $uuid] + $properties,
        ]));
        $activity('store-mongodb', ['operation' => 'database-start', 'status' => 'queued'], '2026-02-03 04:05:00');
        $activity('store-mongodb', ['operation' => 'database_import', 'status' => 'in_progress'], '2026-02-03 04:00:00');
        $activity('store-mongodb', ['operation' => 'database_import', 'status' => 'in_progress', 'exitCode' => 3, 'cleanup' => ['serverId' => $f->server->id, 'operationUuid' => '0b9d1c7e-0d4f-4c0e-9d55-0f8a3f6d1a11', 'containerName' => 'x', 'other' => 'x']], '2026-02-02 04:00:00', '[{"type":"stdout","output":"ü","order":4}]');
        $call('POST', '/api/v1/databases/store-mongodb/restart');
        $activity('store-mariadb', ['operation' => 'database-start', 'status' => 'in_progress'], '2026-02-03 04:00:00');
        $activity('store-mariadb', ['operation' => 'database-start', 'status' => 'in_progress'], '2026-02-03 23:00:00');
        $call('POST', '/api/v1/databases/store-mariadb/restart', null, 409);
        $activity('store-dragonfly', ['status' => 'in_progress'], '2026-02-03 23:00:00');
        $call('POST', '/api/v1/databases/store-dragonfly/restart', null, 409);

        // An unnamed volume of ClickHouse
        foreach ([['volume 0123abc', 422], ['volume clickhouse-data-store-clickhouse', 200], ['bind /data', 200], ['', 200]] as [$output, $status]) {
            $call->outside(ssh: [['match' => 'docker inspect', 'stdout' => $output]]);
            $call('POST', '/api/v1/databases/store-clickhouse/restart', null, $status);
            Cache::forget('database-operation-pending:store-clickhouse');
        }
        $f->server->update(['user' => 'ubuntu']);
        $call('POST', '/api/v1/databases/store-clickhouse/restart');

        // Delete
        $call('DELETE', '/api/v1/databases/store-mounted', null, 422);
        $call('DELETE', '/api/v1/databases/store-sqlite', null, 200, 'granted');
        $call('DELETE', '/api/v1/databases/store-sqlite', null, 404);
        $call('DELETE', $url, ['delete_volumes' => false, 'delete_configurations' => false, 'docker_cleanup' => false, 'delete_connected_networks' => false, 'delete_backups' => true]);
        $call('DELETE', "/api/v1/databases/{$f->database->uuid}?delete_volumes=0");
    },
];
