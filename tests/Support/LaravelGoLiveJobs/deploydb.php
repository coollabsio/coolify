<?php

use App\Actions\Database\RestartDatabase;
use App\Actions\Database\StartDatabase;
use App\Actions\Database\StartDatabaseProxy;
use App\Actions\Database\StopDatabase;
use App\Actions\Database\StopDatabaseProxy;
use App\Helpers\SslHelper;
use App\Jobs\DatabaseStartJob;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceDatabase;
use App\Models\SharedEnvironmentVariable;
use App\Models\SslCertificate;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Spatie\Activitylog\Models\Activity;
use Tests\Golden\Support\GoldenHarness;
use Tests\Support\LaravelGoStubs\Vault;

/*
 * Every case builds database 5 on server 9 from the fields of a golden fixture, so the golden database fixtures run here
 * too. Activity 77 is the queued start.
 */
// The test requires this file inside a function, so the names here must stay in a scope of their own.
return (function (): array {
    $uuid = 'database0000000000000005';

    $classes = [];
    foreach (['postgresql', 'mysql', 'mariadb', 'mongodb', 'redis', 'keydb', 'dragonfly', 'clickhouse', 'influxdb', 'sqlite'] as $type) {
        $classes[$type] = 'Standalone'.ucfirst($type);
    }

    $place = function (array $fixture) use ($classes, $uuid): void {
        $server = $fixture['server'] ?? [];
        $row = new Server;
        $row->forceFill([
            'id' => 9, 'uuid' => $server['uuid'] ?? 'server-9', 'name' => $server['name'] ?? 'server-9', 'ip' => $server['ip'] ?? '192.0.2.9',
            'user' => $server['user'] ?? 'root', 'port' => $server['port'] ?? 22, 'team_id' => 0, 'private_key_id' => PrivateKey::firstOrFail()->id,
        ])->save();
        $row->settings->forceFill(['is_reachable' => true, 'is_usable' => true, ...$server['settings'] ?? []])->saveQuietly();
        if ($fixture['ca'] ?? true) {
            // Both runtimes sign with the same CA.
            static $ca = null;
            $ca ??= (function () {
                $made = SslHelper::generateSslCertificate(commonName: 'Coolify CA Certificate', serverId: 9, isCaCertificate: true, validityDays: 3650);

                return [$made->ssl_certificate, $made->ssl_private_key];
            })();
            DB::statement('TRUNCATE ssl_certificates RESTART IDENTITY');
            SslCertificate::create(['ssl_certificate' => $ca[0], 'ssl_private_key' => $ca[1], 'server_id' => 9, 'valid_until' => '2036-01-01 00:00:00', 'is_ca_certificate' => true, 'common_name' => 'Coolify CA Certificate', 'subject_alternative_names' => []]);
        }
        $destination = StandaloneDocker::where('server_id', 9)->firstOrFail();
        $destination->forceFill(['network' => $fixture['destination']['network'] ?? 'coolify'])->save();
        $project = Project::forceCreate(['uuid' => $fixture['project']['uuid'] ?? 'project-9', 'name' => $fixture['project']['name'] ?? 'My Project', 'team_id' => 0]);
        $name = $fixture['project']['environment'] ?? 'production';
        $environment = Environment::where('project_id', $project->id)->where('name', $name)->first() ?? Environment::create(['name' => $name, 'project_id' => $project->id]);

        $fields = $fixture['database'];
        $class = 'App\\Models\\'.$classes[$fields['type']];
        $variables = $fields['environment_variables'] ?? [];
        $legacy = $fields['legacy_password_quoting'] ?? null;
        unset($fields['type'], $fields['environment_variables']);
        $database = new $class;
        $database->forceFill([
            'uuid' => $uuid, 'name' => 'My database', ...$fields, 'id' => 5, 'environment_id' => $environment->id,
            'destination_id' => $destination->id, 'destination_type' => $destination->getMorphClass(),
        ])->save();
        if ($legacy !== null) {
            DB::table($database->getTable())->update(['legacy_password_quoting' => $legacy]);
        }
        foreach ($variables as $variable) {
            $old = $variable['uses_legacy_escaping'] ?? false;
            unset($variable['uses_legacy_escaping']);
            $created = EnvironmentVariable::create([...$variable, 'resourceable_type' => $class, 'resourceable_id' => 5]);
            DB::table('environment_variables')->where('id', $created->id)->update(['uses_legacy_escaping' => $old]);
        }
        foreach ($fixture['files'] ?? [] as $file) {
            $mode = $file['chmod'] ?? null;
            unset($file['chmod']);
            LocalFileVolume::withoutEvents(fn () => LocalFileVolume::forceCreate(['uuid' => 'file-'.md5($file['mount_path']), ...$file, 'chmod' => $mode, 'resource_type' => $class, 'resource_id' => 5]));
        }
        $activity = new Activity;
        $activity->forceFill(['id' => 77, 'log_name' => 'default', 'description' => '[]', 'event' => 'inline']);
        $activity->properties = collect([
            'server_uuid' => $row->uuid, 'type' => 'inline', 'type_uuid' => $database->uuid, 'status' => 'queued', 'team_id' => 0, 'operation' => 'database-start',
            ...$fixture['activity'] ?? [],
        ]);
        $activity->subject()->associate($database);
        $activity->save();
    };

    // Certificates and keys are random. A key gets a number, so a certificate still has to belong to its key.
    $describe = function (array $result): array {
        $keys = [];
        $number = function (OpenSSLAsymmetricKey $key) use (&$keys): string {
            $details = openssl_pkey_get_details($key);
            $keys[$details['key']] ??= count($keys) + 1;

            return "{$details['ec']['curve_name']} key {$keys[$details['key']]}";
        };
        $issuer = SslCertificate::query()->where('is_ca_certificate', true)->value('ssl_certificate');
        $pem = fn (string $text): string => preg_replace_callback('/-----BEGIN ([A-Z ]+)-----\n.*?\n-----END \1-----\n/s', function (array $match) use ($number, $issuer): string {
            if ($match[1] !== 'CERTIFICATE') {
                return "<$match[1] ".$number(openssl_pkey_get_private($match[0])).'>';
            }
            $fields = openssl_x509_parse($match[0]);
            // Only Go names the key of the CA, as OpenSSL 3 and newer clients expect.
            unset($fields['extensions']['authorityKeyIdentifier']);
            $public = openssl_pkey_get_public($match[0]);
            $fields['days'] = ($fields['validTo_time_t'] - $fields['validFrom_time_t']) / 86400;
            expect(abs($fields['validFrom_time_t'] - time()))->toBeLessThan(600);
            $fields['public key'] = $number($public);
            $fields['signed by the CA'] = openssl_x509_verify($match[0], $issuer);
            if (isset($fields['extensions']['subjectKeyIdentifier'])) {
                $der = base64_decode(preg_replace('/-----.*?-----|\s/', '', openssl_pkey_get_details($public)['key']));
                $bits = openssl_pkey_get_details($public)['bits'] === 521 ? 133 : 97;
                $fields['extensions']['subjectKeyIdentifier'] = strtolower(str_replace(':', '', $fields['extensions']['subjectKeyIdentifier'])) === sha1(substr($der, -$bits)) ? 'the hash of the key' : 'wrong';
            }
            // The serial number is random, and the hash covers only the name.
            unset($fields['serialNumber'], $fields['serialNumberHex'], $fields['validFrom'], $fields['validTo'], $fields['validFrom_time_t'], $fields['validTo_time_t']);

            return '<CERTIFICATE '.json_encode($fields).'>';
        }, $text);
        $text = fn (string $value): string => $pem(preg_replace_callback('/[A-Za-z0-9+\/]{200,}={0,2}/', function (array $match): string {
            $decoded = base64_decode($match[0]);

            return str_contains($decoded, '-----BEGIN') ? $decoded : $match[0];
        }, $value));
        $walk = function (mixed $value) use (&$walk, $text): mixed {
            return is_string($value) ? $text($value) : (is_array($value) ? array_map($walk, $value) : $value);
        };
        // PHP sorts the variables by the encrypted values, which are new in each run. One variable has only one order.
        if (EnvironmentVariable::query()->count() > 1) {
            foreach ($result['rows'] as $table => $rows) {
                if (str_starts_with($table, 'standalone_') && isset($rows['changed'][5]['config_hash'])) {
                    $result['rows'][$table]['changed'][5]['config_hash'][1] = '<hash>';
                }
            }
        }

        return $walk($result);
    };

    $ref = fn (string $type, int $id = 5): array => ['model' => $classes[$type] ?? $type, 'id' => $id];
    $case = fn (string $job, array $args, array $fixture, array $more = []): array => $more + [
        'job' => $job, 'args' => $args, 'outcome' => 'done', 'ssh' => $fixture['server_replies'] ?? [], 'normalize' => $describe,
        'before' => function () use ($place, $fixture) {
            test()->travelTo('2026-03-01 00:00:00', function () use ($place, $fixture) {
                $place($fixture);
                ($fixture['then'] ?? fn () => null)();
            });
            test()->travelTo('2026-03-04 05:06:07');
        },
    ];
    $start = fn (array $fixture, array $more = [], array $args = []): array => $case(DatabaseStartJob::class, $args + [
        'databaseClass' => 'App\\Models\\'.$classes[$fixture['database']['type']], 'databaseId' => 5, 'teamId' => 0, 'activityId' => 77, 'userId' => 1,
    ], $fixture, $more);
    $action = fn (string $class, array $fixture, array $more = [], array $args = []): array => $case($class, ['database' => $ref($fixture['database']['type'])] + $args, $fixture, $more);
    $started = fn (array $result) => expect(json_encode($result['outside']))->toContain('up -d')
        ->and($result['rows']['activity_log']['changed'][77]['properties'][1]['status'])->toBe('finished');
    $log = fn (array $result): string => json_encode($result['rows']['activity_log'] ?? []);
    $missing = [['match' => 'for path in "$@"', 'stdout' => "1:missing\n2:missing"], ['match' => 'resolve() {', 'stdout' => 'OK']];
    $inspect = fn (string $state, ?string $health = null): string => json_encode(['Name' => '/'.$uuid, 'State' => ['Status' => $state] + ($health ? ['Health' => ['Status' => $health]] : [])]);
    $state = fn (string|array $reply): array => ['match' => 'docker container inspect', ...is_array($reply) ? ['sequence' => array_map(fn (string $line): array => ['stdout' => $line], $reply)] : ['stdout' => $reply]];
    $user = ['settings' => [], 'user' => 'deploy'];

    $engines = [
        'postgresql' => ['image' => 'postgres:17-alpine', 'postgres_user' => 'app', 'postgres_password' => 'pg-pass', 'postgres_db' => 'shop'],
        'mysql' => ['image' => 'mysql:8', 'mysql_root_password' => 'root-pass', 'mysql_user' => 'app', 'mysql_password' => 'my-pass', 'mysql_database' => 'shop'],
        'mariadb' => ['image' => 'mariadb:11', 'mariadb_root_password' => 'root-pass', 'mariadb_user' => 'app', 'mariadb_password' => 'my-pass', 'mariadb_database' => 'shop'],
        'mongodb' => ['image' => 'mongo:7', 'mongo_initdb_root_username' => 'root', 'mongo_initdb_root_password' => 'mongo-pass', 'mongo_initdb_database' => 'shop'],
        'redis' => ['image' => 'redis:7.2', 'environment_variables' => [['key' => 'REDIS_PASSWORD', 'value' => 'redis-pass'], ['key' => 'REDIS_USERNAME', 'value' => 'default']]],
        'keydb' => ['image' => 'eqalpha/keydb:latest', 'keydb_password' => 'key-pass'],
        'dragonfly' => ['image' => 'docker.dragonflydb.io/dragonflydb/dragonfly', 'dragonfly_password' => 'fly-pass'],
        'clickhouse' => ['image' => 'clickhouse/clickhouse-server:25', 'clickhouse_admin_user' => 'default', 'clickhouse_admin_password' => 'click-pass'],
        'influxdb' => ['image' => 'influxdb:2', 'influxdb_admin_user' => 'admin', 'influxdb_admin_password' => 'flux-pass', 'influxdb_org' => 'shop', 'influxdb_bucket' => 'main', 'influxdb_admin_token' => 'flux-token'],
        'sqlite' => ['image' => 'ghcr.io/coollabsio/sqlite:3', 'sqlite_databases' => 'app.db'],
    ];
    $with = fn (string $type, array $fields = [], array $fixture = []): array => $fixture + ['database' => $fields + ['type' => $type] + $engines[$type]];

    $cases = [];
    foreach (GoldenHarness::cases('databases') as $name => [$path, $variant]) {
        $fixture = GoldenHarness::load($path, $variant);
        $cases["golden $name"] = $start($fixture, ['check' => $started]);
        if ($fixture['database']['is_public'] ?? false) {
            $cases["golden $name proxy"] = $action(StartDatabaseProxy::class, $fixture, ['check' => fn (array $result) => expect(json_encode($result['outside']))->toContain('nginx.conf')]);
        }
    }
    foreach (array_keys($engines) as $type) {
        $cases["starts $type"] = $start($with($type, ['health_check_enabled' => true]), ['check' => $started]);
        $cases["starts $type as another user"] = $start($with($type, [], ['server' => $user]), ['check' => $started]);
        $cases["queues a start of $type"] = $action(StartDatabase::class, $with($type, [], ['activity' => ['status' => 'finished']]), [
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('DatabaseStartJob'),
        ]);
        $cases["stops $type"] = $action(StopDatabase::class, $with($type, ['status' => 'running (healthy)', 'restart_count' => 3]), [
            'check' => fn (array $result) => expect(json_encode($result['outside']))->toContain('docker stop'),
        ]);
    }

    // Variables, storages, limits and options that every engine shares.
    $legacy = ['uses_legacy_escaping' => true];
    $variables = [
        ['key' => 'PLAIN', 'value' => 'a $HOME b'], ['key' => 'LITERAL', 'value' => 'a $HOME b', 'is_literal' => true],
        ['key' => 'LINES', 'value' => "one\ntwo\$x", 'is_multiline' => true], ['key' => 'JSON', 'value' => '{"price":"$5"}'],
        ['key' => 'SHARED', 'value' => '{{team.REGION}}-1'], ['key' => 'UNKNOWN', 'value' => '{{team.NOPE}}'], ['key' => 'NOTHING', 'value' => null],
        ['key' => 'OLD', 'value' => 'it\'s "old" \\ $x', ...$legacy], ['key' => 'OLD_LITERAL', 'value' => 'a $b', 'is_literal' => true, ...$legacy],
        ['key' => 'OLD_JSON', 'value' => '["$1"]', ...$legacy], ['key' => 'OLD_NOTHING', 'value' => null, 'is_literal' => true, ...$legacy],
        ['key' => 'COOLIFY_APP_NAME', 'value' => 'mine'],
    ];
    $files = [
        ['fs_path' => "/data/coolify/databases/$uuid/extra.conf", 'mount_path' => '/etc/extra.conf', 'content' => "a=1\n", 'chmod' => '640'],
        ['fs_path' => '/srv/shared.conf', 'mount_path' => '/etc/shared.conf', 'content' => 'shared'],
        ['fs_path' => "/data/coolify/databases/$uuid/data", 'mount_path' => '/extra', 'is_directory' => true],
    ];
    $shared = [
        'environment_variables' => $variables, 'limits_memory' => '512m', 'limits_memory_swap' => '1g', 'limits_memory_swappiness' => 10, 'limits_memory_reservation' => '256m',
        'limits_cpus' => '1.5', 'limits_cpuset' => '0-1', 'limits_cpu_shares' => 512, 'health_check_interval' => 30, 'health_check_timeout' => 7, 'health_check_retries' => 9, 'health_check_start_period' => 20,
        'custom_docker_run_options' => '--cap-add SYS_ADMIN --ulimit nofile=1024:2048 --shm-size 1g --ip 172.20.0.5 --label x=y', 'is_log_drain_enabled' => true, 'name' => "Müller's \$DB <b>",
    ];
    $drained = ['settings' => ['logdrain_type' => 'axiom', 'is_image_scan_enabled' => true, 'docker_version' => '28.1.0']];
    $everything = function (): void {
        SharedEnvironmentVariable::create(['key' => 'REGION', 'value' => 'eu', 'type' => 'team', 'team_id' => 0]);
        DB::table('local_persistent_volumes')->insert([
            ['uuid' => 'volume-host', 'name' => 'host-volume', 'mount_path' => '/host', 'host_path' => '/srv/host', 'resource_type' => $class = DB::table('local_persistent_volumes')->where('resource_id', 5)->value('resource_type'), 'resource_id' => 5, 'is_external' => false],
            ['uuid' => 'volume-external', 'name' => 'shared-volume', 'mount_path' => '/shared', 'host_path' => null, 'resource_type' => $class, 'resource_id' => 5, 'is_external' => true],
        ]);
    };
    $written = [['match' => 'for path in "$@"', 'stdout' => "1:missing\n2:missing"], ['match' => 'resolve() {', 'stdout' => 'OK'], ['match' => 'test -L', 'stdout' => 'OK']];
    foreach (array_keys($engines) as $type) {
        $fields = $shared + ($type === 'sqlite' ? [] : ['ports_mappings' => '1234:4321,127.0.0.1:99:98']);
        $fields['environment_variables'] = [...$engines[$type]['environment_variables'] ?? [], ...$variables];
        foreach (['root' => $drained, 'another user' => $user + $drained] as $who => $server) {
            $cases["starts $type with all options as $who"] = $start($with($type, $fields, ['server' => ['settings' => $drained['settings']] + $server, 'files' => $files, 'then' => $everything]), ['ssh' => $written, 'check' => $started]);
        }
        if (! in_array($type, ['clickhouse', 'influxdb', 'sqlite'], true)) {
            $cases["starts $type with a new certificate"] = $start($with($type, ['enable_ssl' => true]), ['ssh' => $missing, 'check' => fn (array $result) => expect(json_encode($result['rows']['ssl_certificates']['added']))->toContain('signed by the CA')->toContain('IP Address:192.0.2.9')]);
        }
    }
    $stored = fn (string $type, string $mount, array $names): Closure => function () use ($classes, $type, $mount, $names, $uuid): void {
        $class = 'App\\Models\\'.$classes[$type];
        SslCertificate::create(['ssl_certificate' => 'stored', 'ssl_private_key' => 'stored key', 'server_id' => 9, 'resource_type' => $class, 'resource_id' => 5, 'valid_until' => '2027-01-01 00:00:00', 'common_name' => $uuid, 'subject_alternative_names' => ["DNS:$uuid"]]);
        foreach ([...$names, 'other.txt'] as $file) {
            LocalFileVolume::withoutEvents(fn () => LocalFileVolume::forceCreate(['uuid' => "file-$file", 'fs_path' => "/data/coolify/databases/$uuid/ssl/$file", 'mount_path' => "$mount/$file", 'content' => 'stored', 'resource_type' => $class, 'resource_id' => 5]));
        }
    };
    $pair = ['server.crt', 'server.key'];
    $withoutServer = ['ssh' => [['match' => 'for path in "$@"', 'stdout' => "1:file\n2:file\n3:file"]]];
    $database = fn (array $result): array => $result['rows']['standalone_redis']['changed'][5] ?? [];
    $done = fn (array $result): array => $result['rows']['activity_log']['changed'][77]['properties'][1];
    $error = fn (string $text): Closure => fn (array $result) => expect($done($result))->toMatchArray(['status' => 'error', 'error' => $text]);
    $redis = fn (array $fields = [], array $fixture = []): array => $with('redis', $fields, $fixture);
    $password = fn (string $value, array $more = []): array => ['environment_variables' => [['key' => 'REDIS_PASSWORD', 'value' => $value, ...$more], ['key' => 'REDIS_USERNAME', 'value' => 'default']]];
    $more = fn (string $name, string $message, int $exit): array => ['match' => $name, 'stderr' => $message, 'exit_code' => $exit];

    $cases += [
        // Engine details.
        'removes the certificate files of redis' => $start($redis([], ['then' => $stored('redis', '/etc/redis/certs', $pair)]), $withoutServer + ['check' => fn (array $result) => expect($result['rows']['local_file_volumes']['removed'])->toHaveCount(2)]),
        'removes the certificate files of mongodb' => $start($with('mongodb', [], ['then' => $stored('mongodb', '/etc/mongo/certs', ['server.pem'])]), $withoutServer),
        'keeps the stored certificate' => $start($with('postgresql', ['enable_ssl' => true], ['then' => $stored('postgresql', '/var/lib/postgresql/certs', $pair)]), $withoutServer),
        'makes a missing CA certificate' => $start($with('mysql', ['enable_ssl' => true], ['ca' => false]), ['ssh' => $missing, 'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('RegenerateSslCertJob')]),
        'signs for a host name' => $start($with('keydb', ['enable_ssl' => true], ['server' => ['ip' => 'db.example.com']]), ['ssh' => $missing]),
        'replaces the files of an older certificate' => $start($with('mariadb', ['enable_ssl' => true], ['then' => function () use ($stored, $pair) {
            $stored('mariadb', '/etc/mysql/certs', $pair)();
            SslCertificate::where('is_ca_certificate', false)->delete();
        }]), ['ssh' => $missing]),
        'keeps a certificate file with a backup schedule' => $start($redis([], ['then' => function () use ($stored, $pair) {
            $stored('redis', '/etc/redis/certs', $pair)();
            DB::table('scheduled_volume_backups')->insert(['uuid' => 'schedule', 'team_id' => 0, 'frequency' => 'daily', 'backupable_type' => LocalFileVolume::class, 'backupable_id' => LocalFileVolume::min('id')]);
        }]), ['outcome' => 'failed', 'check' => $error('Database start failed.')]),
        'warns about files that cannot be written' => $start($redis([], ['files' => $files]), ['ssh' => [['match' => 'for path in "$@"', 'stdout' => "1:directory\n2:other"]]]),
        'warns about unreadable files' => $start($redis([], ['files' => $files]), ['ssh' => [$more('for path in "$@"', 'no', 1)]]),
        'replaces an empty directory' => $start($redis([], ['files' => $files]), ['ssh' => [['match' => 'for path in "$@"', 'stdout' => "1:empty-directory\n2:file"], ['match' => 'resolve() {', 'stdout' => 'OK']], 'check' => $started]),

        'runs the init scripts of postgresql' => $start($with('postgresql', [
            'init_scripts' => [['index' => 0, 'filename' => 'one.sql', 'content' => 'SELECT 1;'], ['index' => 1, 'filename' => "../../it's two.sh", 'content' => "echo '\$x'"]],
            'postgres_initdb_args' => '--data-checksums', 'postgres_host_auth_method' => 'trust', 'postgres_conf' => "port = 5433\nlisten_addresses = '*'",
        ]), ['check' => $started]),
        'adds listen_addresses to postgres.conf' => $start($with('postgresql', ['postgres_conf' => 'max_connections = 50', 'limits_cpuset' => '']), [
            'check' => fn (array $result) => expect($result['rows']['standalone_postgresqls']['changed'][5]['postgres_conf'][1])->toContain("\nlisten_addresses = '*'"),
        ]),
        'overrides the credentials of postgresql' => $start($with('postgresql', ['environment_variables' => [
            ['key' => 'POSTGRES_USER', 'value' => 'u$er', 'is_literal' => true], ['key' => 'POSTGRES_PASSWORD', 'value' => 'p$w', 'is_literal' => true], ['key' => 'POSTGRES_DB', 'value' => 'd$b'], ['key' => 'POSTGRES_INITDB_ARGS', 'value' => 'x'],
        ], 'postgres_initdb_args' => 'y'])),
        'starts supabase' => $start($with('postgresql', ['image' => 'supabase/postgres:17.4', 'enable_ssl' => true]), ['ssh' => $missing]),
        'starts supabase without TLS' => $start($with('postgresql', ['image' => 'registry.example.com/supabase/postgres:17.4'])),
        'overrides the credentials of mysql' => $start($with('mysql', ['environment_variables' => [['key' => 'MYSQL_ROOT_PASSWORD', 'value' => 'r$t', 'is_literal' => true, ...$legacy], ['key' => 'MYSQL_USER', 'value' => 'other']], 'mysql_conf' => '0'])),
        'overrides the credentials of mongodb' => $start($with('mongodb', ['environment_variables' => [['key' => 'MONGO_INITDB_DATABASE', 'value' => 'sh/op "ü"'], ['key' => 'MONGO_INITDB_ROOT_PASSWORD', 'value' => '$a\\b', 'is_literal' => true]], 'mongo_conf' => "net:\n  port: 27018"])),
        'overrides the credentials of clickhouse' => $start($with('clickhouse', ['environment_variables' => [['key' => 'CLICKHOUSE_USER', 'value' => 'me$', 'is_literal' => true], ['key' => 'CLICKHOUSE_PASSWORD', 'value' => 'x$y']]])),
        'overrides the credentials of influxdb' => $start($with('influxdb', ['environment_variables' => [['key' => 'DOCKER_INFLUXDB_INIT_MODE', 'value' => 'upgrade']]])),
        'disables the health check and the coolify variables' => $start($redis(['health_check_enabled' => false, 'include_coolify_default_variables' => false])),
        'sends the logs to cloudwatch' => $start($redis(['is_log_drain_enabled' => true], ['server' => ['settings' => ['logdrain_type' => 'cloudwatch', 'logdrain_config' => ['cloudwatch' => ['region' => 'eu-west-1', 'group' => 'g', 'stream_prefix' => 'p-']]]]])),
        'keeps the logs without a log drain of the database' => $start($redis([], ['server' => ['settings' => ['logdrain_type' => 'axiom']]])),

        'escapes the redis password' => $start($redis($password("a\$b'c d"))),
        'resolves a shared redis password' => $start($redis($password('{{team.REGION}}'), ['then' => $everything])),
        'keeps the old quoting of a redis password' => $start($redis(['legacy_password_quoting' => true] + $password("a'b c"))),
        'keeps an old simple redis password' => $start($redis(['legacy_password_quoting' => true] + $password('{{team.REGION}}'), ['then' => $everything])),
        'fills the redis username' => $start($redis(['environment_variables' => [['key' => 'REDIS_PASSWORD', 'value' => 'x'], ['key' => 'REDIS_USERNAME', 'value' => '']]]), [
            'check' => fn (array $result) => expect(json_encode($result['rows']['environment_variables']['changed']))->toContain('default'),
        ]),
        'keeps a shared redis username' => $start($redis(['environment_variables' => [['key' => 'REDIS_USERNAME', 'value' => '{{team.REGION}}']]], ['then' => $everything])),
        'starts redis without a password' => $start($redis(['environment_variables' => []])),
        'starts an old redis with its own password and port' => $start($redis(['image' => 'redis:6.0', 'redis_conf' => "PORT 7000\nport 7001\n  requirepass x"])),
        'starts an old redis' => $start($redis(['image' => 'library/redis:5'])),
        'starts keydb with the password of a variable' => $start($with('keydb', ['environment_variables' => [['key' => 'REDIS_PASSWORD', 'value' => 'v$r']], 'keydb_conf' => 'port 7000', 'enable_ssl' => true]), ['ssh' => $missing]),
        'keeps the stored password of an old keydb' => $start($with('keydb', ['environment_variables' => [['key' => 'REDIS_PASSWORD', 'value' => 'ignored']], 'keydb_password' => 'a b', 'legacy_password_quoting' => true])),
        'starts dragonfly with the password of a variable' => $start($with('dragonfly', ['environment_variables' => [['key' => 'REDIS_PASSWORD', 'value' => 'v$r']]])),
        'keeps the stored password of an old dragonfly' => $start($with('dragonfly', ['environment_variables' => [['key' => 'REDIS_PASSWORD', 'value' => 'ignored']], 'dragonfly_password' => 'a;b', 'legacy_password_quoting' => true])),

        'pulls the scanned build' => $start($redis([], ['server' => $user, 'then' => fn () => Cache::put('image-scan:start-pin:App\\Models\\StandaloneRedis:5', [
            'docker.io/library/redis:7.2' => ['ref' => 'redis:7.2', 'pull' => 'docker.io/library/redis@sha256:'.str_repeat('a', 64)], 'docker.io/library/nginx:1' => ['ref' => 'nginx:1', 'pull' => 'x'],
        ], 600)]), ['cache' => ['image-scan:start-pin:App\\Models\\StandaloneRedis:5'], 'check' => fn (array $result) => expect(json_encode($result['outside']))->toContain('Pulling the scanned build')]),
        'ignores the scanned build of another image' => $start($redis([], ['then' => fn () => Cache::put('image-scan:start-pin:App\\Models\\StandaloneRedis:5', ['docker.io/library/redis:6' => ['ref' => 'redis:6', 'pull' => 'x']], 600)]), ['cache' => ['image-scan:start-pin:App\\Models\\StandaloneRedis:5']]),

        // The output, the errors and the status.
        'saves the output' => $start($redis(), ['ssh' => [['match' => 'Starting database.', 'stdout' => "one\ntwo\rthree"]], 'check' => fn (array $result) => expect($log($result))->toContain('three')]),
        'saves the errors without their secrets' => $start($redis(), ['ssh' => [['match' => 'Starting database.', 'stderr' => "warn\nhttps://bot:hunter22@example.com/x"]], 'check' => fn (array $result) => expect($log($result))->toContain('warn')->not->toContain('hunter22')]),
        'fails with a command' => $start($redis(), ['outcome' => 'failed', 'ssh' => [$more('Starting database.', "manifest unknown\n", 1)], 'check' => fn (array $result) => expect($done($result)['status'])->toBe('error')]),
        'fails without a connection' => $start($redis(), ['outcome' => 'failed', 'ssh' => [$more('Starting database.', "ssh: connect to host 192.0.2.9 port 22: Connection refused\n", 255)]]),
        'stores the running status' => $start($redis(), ['ssh' => [$state($inspect('running', 'healthy'))], 'check' => fn (array $result) => expect($database($result)['status'][1])->toBe('running:healthy')]),
        'waits for the health check' => $start($redis(), ['ssh' => [$state([$inspect('running', 'starting'), $inspect('running', 'healthy')])], 'check' => fn (array $result) => expect($database($result)['status'][1])->toBe('running:healthy')]),
        'stores a status without a health check' => $start($redis(), ['ssh' => [$state($inspect('running'))]]),
        'stores the exited status' => $start($redis(['status' => 'running:healthy']), ['ssh' => [$state($inspect('exited'))]]),
        'keeps an equal status' => $start($redis(['status' => 'running:healthy']), ['ssh' => [$state($inspect('running', 'healthy'))], 'check' => fn (array $result) => expect($database($result))->toHaveKey('last_online_at')->not->toHaveKey('status')]),
        'ignores another container' => $start($redis(), ['ssh' => [$state('{"Name":"/other","State":{"Status":"running"}}')]]),
        'ignores a failed inspection' => $start($redis(), ['ssh' => [$more('docker container inspect', 'No such container', 1)], 'check' => $started]),
        'does not inspect on a server that is not usable' => $start($redis([], ['server' => ['settings' => ['is_usable' => false]]]), ['check' => fn (array $result) => expect(json_encode($result['outside']))->not->toContain('container inspect')]),
        'does not inspect on a swarm' => $start($redis([], ['server' => ['settings' => ['is_swarm_manager' => true]]])),

        // A start that must not run.
        'skips a start that already ran' => $start($redis([], ['activity' => ['status' => 'finished']]), ['check' => fn (array $result) => expect($result['outside']['ssh'] ?? [])->toBe([])]),
        'skips a replaced start' => $start($redis([], ['then' => fn () => DB::table('activity_log')->insert(['id' => 78, 'description' => '[]', 'properties' => json_encode(['type_uuid' => $uuid, 'status' => 'queued', 'operation' => 'database-start'])])]), ['check' => $error('Skipped: a newer start of this database was requested.')]),
        'skips a second start' => $start($redis([], ['then' => fn () => Cache::lock("database-start:$uuid", 900)->get()]), ['check' => $error('Skipped: another start of this database is still running.')]),
        'refuses another team' => $start($redis(), ['outcome' => 'failed', 'check' => $error('Database start failed.')], ['teamId' => 1]),
        'fails without the database' => $start($redis(), ['outcome' => 'failed', 'check' => $error('Database start failed.')], ['databaseId' => 6]),
        'fails without the activity' => $start($redis(), ['outcome' => 'failed'], ['activityId' => 78]),
        'broadcasts nothing without a user' => $start($redis(), [], ['userId' => null]),
    ];

    // StartDatabase.
    $reservation = "database-operation-pending:$uuid";
    $idle = ['activity' => ['status' => 'finished']];
    $queue = fn (string $type, array $fields = [], array $fixture = [], array $more = [], array $args = []): array => $action(StartDatabase::class, $with($type, $fields, $fixture + $idle), $more + ['cache' => [$reservation]], $args);
    $queued = fn (array $result) => expect(json_encode($result['queued']))->toContain('DatabaseStartJob');
    $refused = fn (string $text): Closure => fn (array $result) => expect($log($result))->toContain($text)->and(json_encode($result['queued']))->not->toContain('DatabaseStartJob');
    // The removal of the container, not the one of its proxy.
    $removes = "~docker rm -f [^ ]*<id \d+>'~";
    $unnamed = [['match' => 'docker inspect --format', 'stdout' => "volume 0a1b2c\n"]];
    $cases += [
        'queues the public proxy' => $queue('redis', ['is_public' => true, 'public_port' => 6400, 'restart_count' => 4, 'last_restart_at' => '2026-02-01 00:00:00', 'last_restart_type' => 'crash'], more: ['check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('StartDatabaseProxy')]),
        'queues no proxy without a port' => $queue('redis', ['is_public' => true, 'public_port' => null], more: ['check' => $queued]),
        'uses the reservation of the request' => $queue('redis', fixture: ['then' => fn () => Cache::put($reservation, 'token', 60)], more: ['check' => $queued], args: ['reservation' => 'token']),
        'refuses an expired reservation' => $queue('redis', more: ['check' => $refused('waited too long in the queue')], args: ['reservation' => 'token']),
        'refuses a lost reservation' => $queue('redis', fixture: ['then' => fn () => Cache::put($reservation, 'other', 60)], args: ['reservation' => 'token']),
        'refuses a reserved database' => $queue('redis', fixture: ['then' => fn () => Cache::put($reservation, 'other', 60)]),
        'refuses a second queued start' => $queue('redis', fixture: ['activity' => ['status' => 'queued'], 'then' => fn () => DB::table('activity_log')->update(['updated_at' => '2026-03-04 05:00:00'])], more: ['check' => fn (array $result) => expect(json_encode($result['queued']))->not->toContain('DatabaseStartJob')]),
        'fails a stale start first' => $queue('redis', fixture: ['activity' => ['status' => 'in_progress']], more: ['check' => $queued]),
        'refuses a server that is not usable' => $queue('redis', fixture: ['server' => ['settings' => ['is_usable' => false]]], more: ['check' => $refused('Server is not functional')]),
        'checks the CA certificate' => $queue('postgresql', ['enable_ssl' => true], more: ['check' => $queued]),
        'makes a CA certificate before the start' => $queue('postgresql', ['enable_ssl' => true], ['ca' => false], ['check' => $queued]),
        'refuses clickhouse data in an unnamed volume' => $queue('clickhouse', more: ['ssh' => $unnamed, 'check' => $refused('unnamed Docker volume 0a1b2c')]),
        'accepts a known clickhouse volume' => $queue('clickhouse', more: ['ssh' => [['match' => 'docker inspect --format', 'stdout' => "volume clickhouse-data-$uuid\n"]], 'check' => $queued]),
        'queues a start as another user' => $queue('clickhouse', fixture: ['server' => $user], more: ['check' => $queued]),
    ];

    // RestartDatabase.
    $restart = fn (string $type, array $fields = [], array $fixture = [], array $more = [], array $args = []): array => $action(RestartDatabase::class, $with($type, $fields, $fixture + $idle), $more + ['cache' => [$reservation, "resource-stop-expected:App\\Models\\{$classes[$type]}:5"]], $args);
    foreach (array_keys($classes) as $type) {
        $cases["queues a restart of $type"] = $restart($type, ['restart_count' => 4, 'last_restart_at' => '2026-02-01 00:00:00', 'last_restart_type' => 'crash'], more: ['check' => $queued]);
    }
    $remoteVariable = ['environment_variables' => [['key' => 'A', 'value' => '{{vault.TOKEN}}']]];
    $restartLinked = ['then' => fn () => Vault::link(EnvironmentVariable::query()->where('resourceable_id', 5)->firstOrFail()->resourceable)];
    $cases += [
        'queues a restart and the public proxy' => $restart('redis', ['is_public' => true, 'public_port' => 6400], more: ['check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('StartDatabaseProxy')]),
        'restarts with the reservation of the request' => $restart('redis', fixture: ['then' => fn () => Cache::put($reservation, 'token', 60)], more: ['check' => $queued], args: ['reservation' => 'token']),
        'refuses a restart with an expired reservation' => $restart('redis', more: ['check' => $refused('waited too long in the queue')], args: ['reservation' => 'token']),
        'refuses a restart of a reserved database' => $restart('redis', fixture: ['then' => fn () => Cache::put($reservation, 'other', 60)]),
        'refuses a restart on a server that is not usable' => $restart('redis', fixture: ['server' => ['settings' => ['is_usable' => false]]], more: ['check' => $refused('Server is not functional')]),
        'refuses a restart of clickhouse data in an unnamed volume' => $restart('clickhouse', more: ['ssh' => $unnamed, 'check' => $refused('unnamed Docker volume 0a1b2c')]),
        'checks the CA certificate before a restart' => $restart('postgresql', ['enable_ssl' => true], ['ca' => false], ['check' => $queued]),
        'queues a start of a database in the trash' => $queue('redis', fixture: ['then' => fn () => DB::table('standalone_redis')->update(['deleted_at' => '2026-03-04 05:00:00'])], more: ['check' => $queued]),
        'queues a restart of a database in the trash' => $restart('redis', fixture: ['then' => fn () => DB::table('standalone_redis')->update(['deleted_at' => '2026-03-04 05:00:00'])], more: ['check' => $queued]),
        'restarts with remote secrets' => $restart('redis', $remoteVariable, $restartLinked, ['http' => Vault::replies(), 'check' => $queued]),
        'keeps the database when the secret manager refuses' => $restart('redis', $remoteVariable, $restartLinked, ['http' => Vault::refusal(), 'check' => $refused('Could not fetch remote secrets')]),
    ];

    // StopDatabase.
    $stop = fn (string $type, array $fields = [], array $fixture = [], array $more = [], array $args = []): array => $action(StopDatabase::class, $with($type, $fields + ['status' => 'running:healthy', 'restart_count' => 3, 'last_restart_at' => '2026-02-01 00:00:00', 'last_restart_type' => 'crash'], $fixture), $more, $args);
    $exited = fn (array $result) => expect($database($result)['status'][1])->toStartWith('exited');
    $cases += [
        'stops as another user' => $stop('redis', fixture: ['server' => $user], more: ['check' => $exited]),
        'stops with a new docker' => $stop('redis', fixture: ['server' => ['settings' => ['docker_version' => '29.0.0']]]),
        'stops a public database' => $stop('redis', ['is_public' => true, 'public_port' => 6400], more: ['check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('DatabaseProxyStopped')]),
        'stops a stopped database' => $stop('redis', ['status' => 'exited', 'restart_count' => 0, 'last_restart_at' => null, 'last_restart_type' => null]),
        'stops with other options' => $stop('redis', args: ['dockerCleanup' => false, 'resetRestartCount' => false, 'removeContainer' => false], more: ['check' => $exited]),
        'reports a failed stop' => $stop('redis', more: ['ssh' => [$more('docker stop', 'permission denied', 1)], 'check' => fn (array $result) => expect($database($result))->toBe([])]),
        'keeps the status when the removal fails' => $stop('redis', more: ['ssh' => [['match' => 'docker stop'], $more('docker rm', 'device busy', 1)], 'check' => $exited]),
        'does not stop on a server that is not usable' => $stop('redis', fixture: ['server' => ['settings' => ['is_reachable' => false]]]),
        'does not stop clickhouse on a server that is not usable' => $stop('clickhouse', fixture: ['server' => ['settings' => ['is_reachable' => false]]]),
        'keeps the container of an unnamed clickhouse volume' => $stop('clickhouse', more: ['ssh' => $unnamed, 'check' => fn (array $result) => expect(json_encode($result['outside']))->not->toMatch($removes)]),
        'removes the container of an unnamed clickhouse volume' => $stop('clickhouse', more: ['ssh' => $unnamed, 'check' => fn (array $result) => expect(json_encode($result['outside']))->toMatch($removes)], args: ['keepAnonymousDataVolume' => false]),
    ];

    // StartDatabaseProxy and StopDatabaseProxy, also for the databases of a service.
    $public = ['is_public' => true, 'public_port' => 15000];
    $proxy = fn (string $type, array $fields = [], array $fixture = [], array $more = []): array => $action(StartDatabaseProxy::class, $with($type, $fields + $public, $fixture), $more);
    $part = fn (array $fields, array $server = []): array => $redis([], ['server' => $server, 'then' => function () use ($fields) {
        $destination = StandaloneDocker::where('server_id', 9)->firstOrFail();
        Service::factory()->create(['id' => 4, 'uuid' => 'service-4', 'name' => 'Shop', 'server_id' => 9, 'environment_id' => Environment::where('project_id', Project::max('id'))->value('id'), 'destination_type' => $destination->getMorphClass(), 'destination_id' => $destination->id]);
        ServiceDatabase::forceCreate($fields + ['id' => 3, 'uuid' => 'service-database-3', 'service_id' => 4, 'name' => 'db', 'image' => 'postgres:16', 'is_public' => true, 'public_port' => 15001]);
    }]);
    $ofService = fn (string $class, array $fixture, array $more = []): array => $case($class, ['database' => $ref('ServiceDatabase', 3)], $fixture, $more);
    $published = fn (array $result) => expect(json_encode($result['outside']))->toContain('nginx.conf');
    foreach (['postgresql', 'mysql', 'mariadb', 'mongodb', 'redis', 'keydb', 'dragonfly', 'clickhouse', 'influxdb'] as $type) {
        $cases["publishes $type"] = $proxy($type, ['public_port_timeout' => 60], more: ['check' => $published]);
        $cases["stops the proxy of $type"] = $action(StopDatabaseProxy::class, $with($type, $public), ['check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('DatabaseProxyStopped')]);
    }
    foreach (['port is already allocated', 'address already in use', 'Bind for 0.0.0.0:15000 failed'] as $message) {
        $cases["disables the proxy: $message"] = $proxy('redis', more: ['ssh' => [$more('nginx.conf', "Error: $message\n", 1)], 'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('ContainerRestarted')->and($database($result)['is_public'][1])->toBeFalse()]);
    }
    $cases += [
        'publishes redis with TLS' => $proxy('redis', ['enable_ssl' => true, 'public_port_timeout' => 0], more: ['check' => $published]),
        'publishes on IPv6 as another user' => $proxy('postgresql', fixture: ['server' => $user, 'destination' => ['network' => 'my-net']], more: ['ssh' => [['match' => 'EnableIPv6', 'stdout' => "true\n"]], 'check' => $published]),
        'publishes nothing for a private database' => $proxy('redis', ['is_public' => false]),
        'publishes nothing without a port' => $proxy('redis', ['public_port' => null]),
        'fails to publish' => $proxy('redis', more: ['outcome' => 'failed', 'ssh' => [$more('nginx.conf', 'no space left', 1)]]),
        'fails to stop the proxy' => $action(StopDatabaseProxy::class, $with('mysql'), ['outcome' => 'failed', 'ssh' => [$more('docker rm', 'device busy', 1)]]),
        'publishes a service database' => $ofService(StartDatabaseProxy::class, $part([]), ['check' => $published]),
        'publishes a service database as another user' => $ofService(StartDatabaseProxy::class, $part(['image' => 'timescale/timescaledb:2'], $user), ['check' => $published]),
        'publishes a service database with a custom type' => $ofService(StartDatabaseProxy::class, $part(['image' => 'example.com:5000/x', 'custom_type' => 'mysql']), ['check' => $published]),
        'publishes supabase' => $ofService(StartDatabaseProxy::class, $part(['image' => 'supabase/postgres:15']), ['check' => $published]),
        'publishes cassandra' => $ofService(StartDatabaseProxy::class, $part(['image' => 'cassandra:5']), ['check' => $published]),
        'does not publish an unknown image' => $ofService(StartDatabaseProxy::class, $part(['image' => 'nginx']), ['outcome' => 'failed']),
        'does not publish an unsafe name' => $ofService(StartDatabaseProxy::class, $part(['name' => 'a;b']), ['outcome' => 'failed']),
        'disables the proxy of a service database' => $ofService(StartDatabaseProxy::class, $part([]), ['ssh' => [$more('nginx.conf', 'port is already allocated', 1)], 'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('ContainerRestarted')]),
        'publishes a service database on the testing host' => ['env' => ['APP_ENV' => 'local']] + $ofService(StartDatabaseProxy::class, ['then' => function () use ($part) {
            $part([])['then']();
            config(['app.env' => 'local']);
        }] + $part([], ['ip' => Server::DEV_TESTING_HOST_IP]), ['check' => fn (array $result) => expect(json_encode($result['outside']))->toContain('nginx.conf')]),
        'stops the proxy of a service database' => $ofService(StopDatabaseProxy::class, $part([])),
    ];

    // Values of a secret manager.
    $linked = fn (?Closure $then = null): Closure => function () use ($then): void {
        Vault::link(EnvironmentVariable::query()->where('resourceable_id', 5)->firstOrFail()->resourceable);
        SharedEnvironmentVariable::create(['key' => 'REMOTE', 'value' => 'x-{{vault.TOKEN}}', 'type' => 'team', 'team_id' => 0]);
        $then && $then();
    };
    $remote = [
        ['key' => 'TOKEN', 'value' => 'a {{vault.TOKEN}} {{ vault.ops.TOKEN }} $HOME'], ['key' => 'DOLLAR', 'value' => '{{vault.DOLLAR}}', 'is_literal' => true], ['key' => 'QUOTES', 'value' => '{{vault.QUOTES}}'],
        ['key' => 'LINES', 'value' => '{{vault.LINES}}', 'is_multiline' => true], ['key' => 'JSON', 'value' => '{{vault.JSON}}'], ['key' => 'NUMBER', 'value' => '{{vault.NUMBER}}', ...$legacy],
        ['key' => 'EMPTY', 'value' => '{{vault.EMPTY}}'], ['key' => 'SHARED', 'value' => '{{team.REMOTE}}'], ['key' => 'PLAIN', 'value' => 'a $HOME'],
    ];
    $secret = ['http' => Vault::replies(), 'check' => fn (array $result) => $started($result)->and(json_encode($result['outside']['http']))->toContain('api.doppler.com')];
    $credentials = [
        'postgresql' => ['POSTGRES_USER', 'POSTGRES_PASSWORD', 'POSTGRES_DB'], 'mysql' => ['MYSQL_ROOT_PASSWORD', 'MYSQL_USER'], 'mariadb' => ['MARIADB_ROOT_PASSWORD', 'MARIADB_USER'],
        'mongodb' => ['MONGO_INITDB_ROOT_USERNAME', 'MONGO_INITDB_ROOT_PASSWORD', 'MONGO_INITDB_DATABASE'], 'redis' => ['REDIS_PASSWORD', 'REDIS_USERNAME'], 'keydb' => ['REDIS_PASSWORD'],
        'dragonfly' => ['REDIS_PASSWORD'], 'clickhouse' => ['CLICKHOUSE_USER', 'CLICKHOUSE_PASSWORD'], 'influxdb' => ['DOCKER_INFLUXDB_INIT_PASSWORD'], 'sqlite' => ['SQLITE_DATABASES'],
    ];
    foreach ($credentials as $type => $keys) {
        $own = array_map(fn (string $key): array => ['key' => $key, 'value' => '{{vault.DOLLAR}}'], $keys);
        $cases["starts $type with remote secrets"] = $start($with($type, ['environment_variables' => [...$own, ...$remote], 'health_check_enabled' => true], ['server' => $user, 'then' => $linked()]), $secret);
    }
    foreach (['redis' => [], 'keydb' => ['keydb_password' => 'a b'], 'dragonfly' => ['dragonfly_password' => 'a b']] as $type => $fields) {
        $cases["quotes the remote password of an old $type"] = $start($with($type, $fields + ['legacy_password_quoting' => true] + $password('{{vault.QUOTES}}'), ['then' => $linked()]), $secret);
    }
    $refuses = fn (string $text, array $variables, bool $link = true, array $http = []): array => $start($redis(['environment_variables' => $variables], ['then' => $link ? $linked() : fn () => null]),
        ['outcome' => 'failed', 'http' => $http ?: Vault::replies(), 'check' => fn (array $result) => $error($text)($result)->and(json_encode($result['outside']['ssh']))->not->toContain('up -d')]);
    $cases += [
        'stops when a secret is missing' => $refuses('Missing secret keys: NOPE, ops.NO (referenced by A).', [['key' => 'A', 'value' => '{{vault.NOPE}}{{vault.ops.NO}}{{vault.TOKEN}}']]),
        'stops when the secret manager refuses' => $refuses('Could not fetch remote secrets: Doppler API error: Invalid token', [['key' => 'A', 'value' => '{{vault.TOKEN}}']], http: Vault::refusal()),
        'stops when a named source refuses' => $refuses('Could not fetch remote secrets of source "ops": Vault API error: HTTP 503', [['key' => 'A', 'value' => '{{vault.ops.TOKEN}}']], http: Vault::refusal()),
        'stops without the named source' => $refuses('Environment variables reference the secret manager source "other", but this resource has no source with that name.', [['key' => 'A', 'value' => '{{vault.other.TOKEN}}']]),
        'stops without a secret manager' => $refuses('Environment variables reference remote secrets, but no secret manager source is configured.', [['key' => 'A', 'value' => '{{vault.TOKEN}}']], link: false),
        'keeps the reference of a literal variable without a secret manager' => $start($redis(['environment_variables' => [['key' => 'A', 'value' => '{{vault.TOKEN}} $x', 'is_literal' => true]]]), ['check' => $started]),
    ];

    return [
        // These jobs must change nothing.
        'idle' => [
            'refuses a second queued start',
            'publishes nothing for a private database',
            'publishes nothing without a port',
        ],
        'seed' => function () {
            InstanceSettings::forceCreate(['id' => 0]);
            Team::factory()->create(['id' => 0])->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/root', 'status_change_webhook_notifications' => true]);
            // The personal team of the user is team 1.
            User::factory()->create(['id' => 1]);
            PrivateKey::factory()->create(['team_id' => 0]);
        },
        'cases' => $cases,
    ];
})();
