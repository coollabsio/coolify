<?php

/*
 * Fills every table of the database in DB_DATABASE, at any age of the schema, with the same rows for the same seed:
 * fill.php [rows] [seed]. The values are the ones that a migration of rows looks for, next to values it must leave.
 */

use Illuminate\Contracts\Console\Kernel;
use Illuminate\Database\QueryException;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

$root = dirname(__DIR__, 2);
require $root.'/vendor/autoload.php';
(require $root.'/bootstrap/app.php')->make(Kernel::class)->bootstrap();

$rows = (int) ($argv[1] ?? 130);
mt_srand((int) ($argv[2] ?? 1));

$pick = fn (array $values): mixed => $values[mt_rand(0, count($values) - 1)];
$chance = fn (int $percent): bool => mt_rand(1, 100) <= $percent;
$secret = fn (string $text): string => Crypt::encryptString($text);
$class = fn (string $name): string => 'App\Models\\'.$name;
$key = openssl_pkey_new(['private_key_bits' => 1024]);
openssl_pkey_export($key, $pem);

$databases = ['StandalonePostgresql', 'StandaloneRedis', 'StandaloneMongodb', 'StandaloneMysql', 'StandaloneMariadb', 'StandaloneKeydb', 'StandaloneDragonfly', 'StandaloneClickhouse'];
$traefik = fn (string $labels, string $command, string $image = 'traefik:v3.1'): string => "name: coolify-proxy\nservices:\n  traefik:\n    container_name: coolify-proxy\n    image: '{$image}'\n    command:\n      - '--ping=true'\n{$command}    labels:\n{$labels}networks:\n  coolify:\n    external: true\n";
$dashboard = "      - traefik.enable=true\n      - traefik.http.routers.traefik.entrypoints=http\n      - traefik.http.routers.traefik.service=api@internal\n      - traefik.http.services.traefik.loadbalancer.server.port=8080\n      - coolify.managed=true\n";
$resolver = "      - '--certificatesresolvers.letsencrypt.acme.httpchallenge=true'\n";
$proxies = [
    ['type' => 'TRAEFIK', 'status' => 'running', 'last_saved_proxy_configuration' => $traefik($dashboard, $resolver)],
    ['type' => 'TRAEFIK', 'last_applied_settings' => 'abc', 'last_saved_settings' => 'abc', 'last_saved_proxy_configuration' => $traefik($dashboard, '')],
    ['type' => 'traefik', 'last_saved_proxy_configuration' => $traefik("      - other=é/1\n", "      - \"--certificatesResolvers.LetsEncrypt.acme.email=a@b.c\"\n")],
    ['type' => 'TRAEFIK', 'last_saved_proxy_configuration' => $traefik("      - other=1\n", "      - '--certificatesresolvers.other.acme.x=1'\n")],
    ['type' => 'TRAEFIK', 'last_saved_proxy_configuration' => "services:\n  proxy:\n    image: my/traefik\n    command: --ping=true --certificatesresolvers.letsencrypt.acme=1\n"],
    ['type' => 'TRAEFIK', 'last_saved_proxy_configuration' => "services:\n  proxy:\n    image: my/traefik\n    command: --ping=true\n"],
    ['type' => 'TRAEFIK', 'last_saved_proxy_configuration' => "a: [\n"],
    ['type' => 'TRAEFIK'], ['type' => 'CADDY', 'last_saved_proxy_configuration' => $traefik($dashboard, '')], ['status' => 'exited'], [],
];
$compose = [
    "services:\n  app:\n    image: nginx\n    environment:\n      - SERVICE_URL_APP_3000\n      - SERVICE_URL_API_4000\n",
    "services:\n  app:\n    image: nginx\n    environment:\n      SERVICE_FQDN_APP_80: \$SERVICE_FQDN_APP_80\n      SERVICE_FQDN_ADMIN_8080: /admin\n  db:\n    image: postgres\n",
    "services:\n  app:\n    image: minio/minio\n    environment:\n      - MINIO_SERVER_URL=\$MINIO_SERVER_URL\n      - MINIO_BROWSER_REDIRECT_URL=\$MINIO_BROWSER_REDIRECT_URL\n",
    "services:\n  app:\n    image: nginx\n", 'services: [',
];

// The migration that changes the proxies of the servers saves the models of PHP, which gives two servers with forms of
// one IPv6 address the same address, and removes brackets. The later migration for the addresses, and Go, leave them alone.
$hasCleanVariables = DB::table('migrations')->where('migration', 'like', '2025_01_22_101105%')->exists();
$sameAddresses = DB::table('migrations')->where('migration', 'like', '2026_09_25_210000%')->exists();

// The first pattern that matches "table.column" gives the value: a list to pick from, or a function of the row.
$pools = [
    '/^environment_variables\.key$/' => ['REDIS_USERNAME', 'NIXPACKS_NODE_VERSION', 'FOO', 'BAR', 'MINIO_SERVER_URL', 'MINIO_BROWSER_REDIRECT_URL', 'LOGTO_ENDPOINT', 'LOGTO_ADMIN_ENDPOINT', 'S3_API_BIND_ADDR', 'SERVICE_URL_APP'],
    '/^shared_environment_variables\.key$/' => fn ($n) => $pick(['COOLIFY_SERVER_UUID', 'COOLIFY_SERVER_NAME', 'SHARED', 'é'.str_repeat('K', 253)]),
    '/^(shared_)?environment_variables\.value$/' => fn ($n, $table) => $pick([$table === 'environment_variables' ? null : '', Crypt::encrypt('same'), Crypt::encrypt('same'), Crypt::encrypt('other'), Crypt::encrypt(''), Crypt::encrypt('https://minio.example.com:9000 '), Crypt::encrypt(' '), Crypt::encrypt('text'), 'plain', '']),
    '/^environment_variables\.is_preview$/' => [true, false],
    '/^applications\.build_pack$/' => ['nixpacks', 'dockerfile', 'dockercompose', 'static'],
    '/^applications\.dockerfile/' => ['FROM scratch', null],
    '/\.status$/' => ['running:healthy', 'exited', 'exited:unhealthy', 'finished', 'failed', 'cancelled-by-user', 'queued', 'in_progress', 'skipped', 'enqueued'],
    '/\.last_restart_type$/' => ['crash', 'manual', null],
    '/\.(max_)?restart_count$/' => [0, 3, 10, 10, 12],
    '/\.limits_cpuset$/' => ['0', null, '0,1'],
    '/^service_applications\.fqdn$/' => fn ($n) => $pick([null, "https://s{$n}.example.com", "wss://s{$n}.example.com:3000/x,http://t{$n}.example.com", "http://u{$n}.example.com:4000", "https://v{$n}.example.com:9999"]),
    '/\.fqdn$/' => fn ($n) => $pick([null, "https://a{$n}.example.com", "wss://a{$n}.example.com, WS://b{$n}.example.com:80", "http://wss.example.com/{$n}"]),
    '/\.docker_compose_domains$/' => [null, '{"app":{"domain":"ws://é.example.com/a,https://b"},"n":[1,2.0,null]}', '{"app":{"domain":"https://a.example.com"}}', '[]', '"wss://x"'],
    '/^servers\.ip$/' => fn ($n) => $pick(['10.0.0.1', 'host.docker.internal', $sameAddresses ? '2A01:04f8:0:0::1' : sprintf('2A01:04f8:0:1::%x', $n), '2a01:4f8:c016:bd23::64', '2a01:4f8:c016:bd24::64', '2a01:4f8::2', $sameAddresses ? '[2a01:4f8::3]' : '10.0.0.2', 'host.example.com', '::ffff:1.2.3.4', 'a:b']),
    '/^servers\.proxy$/' => fn () => $chance(10) ? null : json_encode($pick($proxies)),
    '/\.sentinel_custom_url$/' => [null, 'http://2A01:4f8::0:1:8000', 'https://1.2.3.4:8000', 'http://[2a01::1]:8000', 'http://2a01:4f8::1:8000/x', 'http://host:8000'],
    '/^server_settings\.server_id$/' => fn ($n) => $n - 1, // Each server has its settings.
    // Few resources, so that some have the same variable or destination twice.
    '/^environment_variables\.resourceable_id$/' => fn () => mt_rand(1, 6),
    '/^additional_destinations\.(application|server|standalone_docker)_id$/' => [1, 2],
    '/^private_keys\.private_key$/' => [$pem, 'garbage'],
    '/^personal_access_tokens\.abilities$/' => ['["*"]', '["read-only"]', '["view:sensitive"]', '["read-only","view:sensitive"]', '["write"]', '["write","delete"]', '["read","write"]', '["root"]', '[]'],
    '/\.smtp_encryption$/' => ['tls', 'ssl', '', 'starttls', null],
    '/\.smtp_password$|\.resend_api_key$|teams\.smtp_username$/' => fn () => $pick([null, '', $secret('p'), 'plain']),
    '/^s3_storages\.(key|secret)$/' => fn () => $pick([$secret(" k \n"), $secret('k'), 'garbage', $secret("\u{a0}k")]),
    '/^s3_storages\.(endpoint|bucket|region)$/' => [' https://s3.example.com ', "b\t", 'eu', "\0" === '' ? '' : "\u{a0}x"],
    '/^local_file_volumes\.(fs_path|mount_path|content)$/' => fn ($n) => $pick(["/data/{$n}", $secret("/data/{$n}"), $secret('/same'), '/same', '/é']),
    '/^teams\.name$/' => fn ($n) => $pick(["Joe's Team", "<b>Ann</b>'s Team", "!!'s Team", "é日本's Team", "Ops's team", 'Ops']),
    '/^tags\.name$/' => ['a', 'b', 'c'],
    '/^oauth_settings\.provider$/' => fn ($n) => ['azure', 'gitlab', 'authentik', 'github', 'oidc', 'zitadel', 'clerk', 'google'][$n - 1] ?? "p{$n}",
    '/^oauth_(settings|identities)\.base_url$/' => [null, '', 'HTTPS://Auth.Example.com:443/realm/', 'auth.example.com', 'http://x:8080', 'http://'],
    '/^oauth_settings\.tenant$/' => [null, 'common', ' ABC-def ', ''],
    '/^oauth_identities\.(provider|issuer)$/' => ['azure', 'gitlab', 'authentik', 'github', 'oidc', 'zitadel', 'clerk'],
    '/^oauth_identities\.subject/' => fn ($n) => "subject{$n}",
    '/^service_applications\.image$/' => ['minio/minio:latest', 'svhd/logto:1.2', 'dxflrs/garage', 'ghcr.io/coollabsio/minio:x', 'nginx', 'nginx:1', null],
    '/^service_applications\.name$/' => ['app', 'db', 'other'],
    '/\.domain_endpoints$/' => [null],
    '/\.noindex_domains$/' => fn ($n) => $pick([null, '[]', "[\"https://s{$n}.example.com\"]"]),
    '/\.domain_port_overrides$/' => [null, '{"https://s1.example.com":4000}'],
    '/^services\.docker_compose_raw$/' => $compose,
    '/^services\.compose_parsing_version$/' => ['2', '3', '5', '5', '5'],
    '/^services\.service_type$/' => ['plausible', 'minio', 'gitea', 'unknown', null],
    '/^local_persistent_volumes\.mount_path$/' => ['/bitnami/clickhouse', '/data'],
    '/^standalone_clickhouses\.image$/' => ['bitnami/clickhouse', 'bitnamilegacy/clickhouse:25', 'docker.io/bitnami/clickhouse:1', 'clickhouse/clickhouse-server:24'],
    '/^standalone_clickhouses\.clickhouse_admin_password$/' => fn () => $pick(['plain', $secret('p')]),
    '/^standalone_mongodbs\.mongo_initdb_root_password$/' => fn () => $pick(['plain', $secret('p'), Crypt::encrypt('p"é;')]),
    '/^standalone_mariadbs\.mariadb_root_password$|_apps\.(client_secret|webhook_secret|app_secret)$|logdrain_custom_config$|^team_invitations\.link$/' => fn ($n) => $pick(["https://x/{$n}", $chance(50) ? $secret("s{$n}") : ' ']),
    '/\.logdrain_\w+$/' => [null, 'é/x', ''],
    '/^applications\.manual_webhook_secret_/' => fn () => $pick([null, '', 'plain', $secret('w')]),
    '/\.auto_update_frequency$/' => ['0 0 * * *'],
    '/\.docker_cleanup_frequency$/' => ['*/10 * * * *', '0 0 * * *', '5 * * * *'],
    '/\.server_timezone$/' => ['UTC', '', 'Europe/Budapest'],
    '/\.custom_internal_name$/' => [null, '', 'name'],
    '/^team_user\.role$/' => ['admin', 'member', 'member', 'owner'],
    '/^users\.(password|email_verified_at)$/' => [null, 'x'],
    '/\.email$/' => fn ($n) => "u{$n}@example.com",
    '/^teams\.telegram_\w+_id$|^telegram_.*thread_id$/' => [null, '12'],
    '/^subscriptions\.stripe_comment$/' => ['x'],
    '/\.uuid$/' => fn ($n, $table) => substr(md5($table.$n), 0, 24),
    '/\.properties$|\.configuration_(snapshot|diff)$/' => ['{"type_uuid":"x","status":"é"}', null],
    '/^teams\.smtp$|^instance_settings\.smtp$/' => ['{"enabled":true,"host":"mail","port":"25","password":"p"}', '[]', null],
];
// The IDs without a foreign key that always have their row: Coolify deletes the parent only after its children.
$present = ['environments.project_id', 'services.environment_id', 'services.server_id', 'services.destination_id', 'servers.private_key_id', 'service_applications.service_id'];
$morphs = [
    '/^(service|storage_owner)/' => ['Service'],
    '/^(destination|additional)/' => ['StandaloneDocker', 'SwarmDocker'],
    '/^source/' => ['GithubApp', 'GitlabApp'],
    '/^database/' => $databases,
    '/^backupable/' => ['LocalPersistentVolume', 'LocalFileVolume'],
    '/./' => ['Application', 'Application', 'Application', 'Application', 'Service', 'ServiceApplication', 'Server', ...$databases, 'StandaloneRedis'],
];

$tables = DB::table('pg_tables')->where('schemaname', 'public')->where('tablename', '!=', 'migrations')->orderBy('tablename')->pluck('tablename')->all();
$columns = DB::table('information_schema.columns')->where('table_schema', 'public')->orderBy('ordinal_position')->get()->groupBy('table_name');
$checks = [];
foreach (DB::select("SELECT conrelid::regclass::text AS name, pg_get_constraintdef(oid) AS rule FROM pg_constraint WHERE contype = 'c' AND connamespace = 'public'::regnamespace") as $check) {
    preg_match('/\(\(\((\w+)\)::text/', $check->rule, $column);
    preg_match_all("/'([^']*)'::character varying/", $check->rule, $allowed);
    $checks[$check->name.'.'.$column[1]] = $allowed[1];
}
$single = DB::table('pg_index')->selectRaw("indrelid::regclass::text || '.' || (SELECT attname FROM pg_attribute WHERE attrelid = indrelid AND attnum = indkey[0]) AS name")
    ->whereRaw('indisunique AND indnatts = 1 AND indexprs IS NULL')->pluck('name')->flip()->all();
$foreign = collect(DB::select("SELECT conrelid::regclass::text || '.' || (SELECT attname FROM pg_attribute WHERE attrelid = conrelid AND attnum = conkey[1]) AS name, confrelid::regclass::text AS target FROM pg_constraint WHERE contype = 'f'"))
    ->pluck('target', 'name')->all();
$withRoot = ['teams', 'users', 'servers', 'private_keys', 'standalone_dockers', 'github_apps', 'standalone_postgresqls'];

DB::statement('SET session_replication_role = replica');
DB::beginTransaction();
$counts = [];
foreach ($tables as $table) {
    // No release with this old form of the table used it: a later migration adds a column that cannot be null.
    if (($table === 'services' && ! $columns[$table]->contains('column_name', 'docker_compose_raw'))
        || ($table === 'swarm_dockers' && ! $columns[$table]->contains('column_name', 'network'))) {
        continue;
    }
    $hasId = $columns[$table]->contains(fn ($column) => $column->column_name === 'id' && $column->data_type === 'bigint');
    $ids = $table === 'instance_settings' ? [0] : range(in_array($table, $withRoot, true) && $hasId ? 0 : 1, $table === 'server_settings' ? $rows + 1 : $rows);
    $have = DB::table($table)->count();
    if ($have > 0 && $table !== 'image_scan_policies') {
        throw new RuntimeException("{$table} is not empty");
    }
    foreach ($ids as $n) {
        for ($attempt = 0; $attempt < 30; $attempt++) {
            $row = [];
            foreach ($columns[$table] as $column) {
                $name = $column->column_name;
                $path = "{$table}.{$name}";
                $isUnique = isset($single[$path]);
                $value = null;
                if ($name === 'id') {
                    $row[$name] = in_array($column->data_type, ['bigint', 'integer'], true) ? $n : ($column->data_type === 'uuid' ? sprintf('00000000-0000-4000-8000-%012d', $n) : "id{$n}");

                    continue;
                }
                if (isset($checks[$path])) {
                    $row[$name] = $pick($checks[$path]);

                    continue;
                }
                $pool = null;
                foreach ($pools as $pattern => $candidate) {
                    if (preg_match($pattern, $path)) {
                        $pool = $candidate;
                        break;
                    }
                }
                if ($pool !== null && $column->data_type !== 'uuid') {
                    $value = is_array($pool) ? $pick($pool) : $pool($n, $table);
                    if ($value === null && $column->is_nullable === 'NO') {
                        $value = 'x';
                    }
                    if ($value === 'x' && str_starts_with($column->data_type, 'timestamp')) {
                        $value = '2024-01-01 00:00:00';
                    }
                } elseif (str_ends_with($name, '_type') && $columns[$table]->contains('column_name', substr($name, 0, -5).'_id')) {
                    foreach ($morphs as $pattern => $classes) {
                        if (preg_match($pattern, $name)) {
                            $value = $class($pick($classes));
                            break;
                        }
                    }
                } elseif (str_ends_with($name, '_id') && in_array($column->data_type, ['bigint', 'integer'], true)) {
                    $target = $foreign[$path] ?? null;
                    $value = $isUnique ? $n : mt_rand(1, $rows);
                    $value = ! $isUnique && in_array($target ?? substr($name, 0, -3).'s', $withRoot, true) && $chance(5) ? 0 : $value;
                    $value = $target === null && ! $isUnique && ! in_array($path, $present, true) && ! str_ends_with($name, 'team_id') && $chance(4) ? $rows + 50 : $value;
                } else {
                    $value = match (true) {
                        $column->data_type === 'boolean' => $chance(50),
                        in_array($column->data_type, ['bigint', 'integer', 'smallint', 'numeric'], true) => isset($foreign[$path]) ? mt_rand(1, $rows) : mt_rand(0, 20),
                        str_starts_with($column->data_type, 'timestamp') => $name === 'deleted_at' && $chance(85) ? null : date('Y-m-d H:i:s', mt_rand(1700000000, 1750000000)),
                        $column->data_type === 'date' => '2026-01-02',
                        in_array($column->data_type, ['json', 'jsonb'], true) => '{"a":1}',
                        $column->data_type === 'uuid' => sprintf('00000000-0000-4000-8000-%012d', $n),
                        default => substr($name, 0, 6).$n,
                    };
                }
                if ($column->is_nullable === 'YES' && $pool === null && ! in_array($path, $present, true) && ! str_ends_with($name, '_type') && ! str_ends_with($name, 'able_id') && $chance(15)) {
                    $value = null;
                }
                if (is_string($value) && $column->character_maximum_length !== null) {
                    $value = str_starts_with($value, 'eyJ') && strlen($value) > $column->character_maximum_length ? 'plain' : mb_substr($value, 0, $column->character_maximum_length);
                }
                $row[$name] = $value;
            }
            // Before resourceable_id, a variable had one column for each kind of resource, and only one of them had a value.
            if ($table === 'environment_variables' && $columns[$table]->contains('column_name', 'application_id')) {
                $owners = array_values(preg_grep('/^(application|service|standalone_\w+)_id$/', array_keys($row)));
                foreach ($owners as $i => $owner) {
                    $row[$owner] = $n % 20 !== 0 && $i === $n % count($owners) ? mt_rand(1, $rows) : null;
                }
            }
            // Go does not import the domains of a service with a variable that the key cannot read. README.md of the schema.
            if ($table === 'environment_variables' && ($row['value'] ?? null) === 'plain' && (isset($row['service_id']) || ($row['resourceable_type'] ?? null) === $class('Service'))) {
                $row['value'] = null;
            }
            // An early mistake that 2025_01_22_101105 cleans up.
            if ($table === 'environment_variables' && isset($row['resourceable_id']) && $n % 25 === 0 && ! $hasCleanVariables) {
                $row['resourceable_id'] = null;
            }
            if (isset($row['fs_path_hash'])) {
                $row['fs_path_hash'] = hash('sha256', (string) $row['fs_path']);
            }
            // insertOrIgnore, because a unique index of several columns can refuse the row.
            try {
                if (DB::table($table)->insertOrIgnore($row) === 1) {
                    break;
                }
            } catch (QueryException $e) {
                exit("Cannot fill {$table}: {$e->getPrevious()->getMessage()}\n");
            }
        }
    }
    $counts[$table] = DB::table($table)->count();
    if ($hasId && $counts[$table] > 0) {
        DB::select('SELECT setval(pg_get_serial_sequence(?, ?), (SELECT max(id) FROM '.$table.') + 1)', [$table, 'id']);
    }
}
// A service is on the server of its destination.
if (isset($counts['services']) && $columns['services']->contains('column_name', 'server_id')) {
    foreach (['StandaloneDocker' => 'standalone_dockers', 'SwarmDocker' => 'swarm_dockers'] as $name => $table) {
        DB::update("UPDATE services SET server_id = d.server_id FROM {$table} d WHERE d.id = services.destination_id AND services.destination_type = ?", [$class($name)]);
    }
}
DB::commit();
echo count($counts).' tables, '.array_sum($counts).' rows'.PHP_EOL;
foreach (array_filter($counts, fn (int $count): bool => $count < $rows / 2) as $table => $count) {
    echo "  {$table} has only {$count}".PHP_EOL;
}
