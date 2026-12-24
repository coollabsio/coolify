<?php

use App\Jobs\DatabaseBackupJob;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ScheduledJobDelivery;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceDatabase;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDocker;
use App\Models\StandaloneInfluxdb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\StandaloneSqlite;
use App\Models\Team;
use App\Models\User;
use App\Notifications\Database\BackupFailed;
use App\Notifications\Database\BackupSuccessWithS3Warning;
use App\Support\DatabaseOperationReservation;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

$run = fn (int $id, ?string $occurrence = null): array => ['backup' => ['model' => 'ScheduledDatabaseBackup', 'id' => $id], 'occurrenceUuid' => $occurrence];
$set = fn (int $id, array $values): Closure => fn () => DB::table('scheduled_database_backups')->where('id', $id)->update($values);
$all = fn (Closure ...$steps): Closure => function () use ($steps) {
    array_walk($steps, fn (Closure $step) => $step());
};
$nonRoot = fn () => DB::table('servers')->where('id', 0)->update(['user' => 'deploy']);
$occurrence = fn (int $backup, string $status = 'enqueued'): Closure => fn () => ScheduledJobDelivery::create(['uuid' => 'occurrence-1', 'schedule_key' => "database-backup:$backup",
    'scheduled_for' => now()->startOfMinute(), 'job_type' => 'database-backup', 'resource_id' => $backup, 'payload' => [], 'status' => $status]);
$throttled = fn (string $class): Closure => fn () => DB::table('notification_throttles')->insert(
    ['notifiable_type' => ScheduledDatabaseBackup::class, 'notifiable_id' => 1, 'notification' => $class, 'sent_at' => '2026-03-04 01:00:00']);

$size = ['match' => 'du -b', 'stdout' => "4096\t/data\n"];
$bucket = ['match' => 'list-type=2', 'headers' => ['Content-Type' => 'application/xml'], 'body' => '<?xml version="1.0" encoding="UTF-8"?><ListBucketResult><Name>bucket</Name><KeyCount>0</KeyCount><IsTruncated>false</IsTruncated></ListBucketResult>'];
$deleted = ['match' => 'DELETE ', 'status' => 204];
$copies = fn (int ...$storages): Closure => function () use ($storages) {
    DB::table('scheduled_database_backups')->where('id', 1)->update(['save_s3' => true, 's3_storage_id' => $storages[0]]);
    DB::table('scheduled_database_backup_s3_storage')->insert(array_map(fn (int $id): array => ['scheduled_database_backup_id' => 1, 's3_storage_id' => $id], $storages));
};
// Older backups of schedule 1, one for each day before the test time. A key is the number of days, and a value has more columns.
$history = fn (array $days): Closure => function () use ($days) {
    foreach ($days as $day => $values) {
        $copies = $values['copies'] ?? [];
        unset($values['copies']);
        $id = 100 + $day;
        ScheduledDatabaseBackupExecution::forceCreate(['id' => $id, 'uuid' => "execution-$day", 'scheduled_database_backup_id' => 1, 'status' => 'success', 'database_name' => 'shop', 'size' => 1024,
            'filename' => "/data/coolify/backups/databases/old/day-$day.dmp", 'local_storage_deleted' => false, 'created_at' => now()->subDays($day), ...$values]);
        foreach ($copies as $storage) {
            DB::table('database_backup_s3_replicas')->insert(['execution_id' => $id, 's3_storage_id' => $storage, 's3_uploaded' => true, 's3_storage_deleted' => false, 'created_at' => now()->subDays($day)]);
        }
    }
};
// Go signs the same request without the additional headers of the AWS SDK. TestPresignURL and the S3 tests compare the signatures.
$unsigned = function (array $result): array {
    foreach ($result['outside']['http'] as &$request) {
        $request['headers'] = array_diff_key($request['headers'] ?? [], array_flip(['amz-sdk-invocation-id', 'amz-sdk-request', 'authorization', 'user-agent', 'x-amz-date', 'x-amz-user-agent']));
    }

    return json_decode(preg_replace('/X-Amz-(Date|Signature|Credential|Expires)=[^&"\\\\]+/', 'X-Amz-$1=X', json_encode($result)), true);
};
$added = fn (array $result): array => array_values($result['rows']['scheduled_database_backup_executions']['added'] ?? []);
$ssh = fn (array $result): string => json_encode($result['outside']['ssh'], JSON_UNESCAPED_SLASHES);
$queued = fn (array $result): string => json_encode($result['queued']);
$saved = fn (array $result) => expect($added($result)[0])->toMatchArray(['status' => 'success', 'size' => 4096])->and($queued($result))->toContain('BackupSuccess');
$backup = fn (int $id, array $more = []): array => ['job' => DatabaseBackupJob::class, 'args' => $run($id), 'ssh' => [$size], 'outcome' => 'done', 'check' => $saved, ...$more];
$closed = ['match' => 'list-type=2', 'status' => 403, 'headers' => ['Content-Type' => 'application/xml'], 'body' => '<?xml version="1.0"?><Error><Code>AccessDenied</Code><Message>Access Denied.</Message></Error>'];
$admins = function (): void {
    putenv('RESEND_BASE_URL=http://api.resend.com');
    InstanceSettings::find(0)->update(['resend_enabled' => true, 'resend_api_key' => 'resend-key', 'smtp_from_address' => 'coolify@example.com', 'smtp_from_name' => 'Coolify']);
    foreach (['owner', 'admin', 'member'] as $role) {
        User::factory()->create(['email' => "$role@example.com"])->teams()->attach(0, ['role' => $role]);
    }
};
$upload = fn (array $ssh = [], array $more = []): array => $backup(1, ['before' => $copies(1), 'ssh' => [...$ssh, $size], 'http' => [$bucket], 'normalize' => $unsigned, ...$more]);
$warned = fn (string $text): Closure => fn (array $result) => expect($added($result)[0])->toMatchArray(['status' => 'success', 'local_storage_deleted' => false])
    ->and($added($result)[0]['message'])->toContain('Warning: Storage upload failed', $text)
    ->and($queued($result))->toContain('BackupSuccessWithS3Warning');

$engines = [];
foreach (['postgresql' => 1, 'mysql' => 2, 'mariadb' => 3, 'mongodb' => 4, 'clickhouse' => 5, 'influxdb' => 6, 'sqlite' => 7] as $engine => $id) {
    $engines["backs up $engine"] = $backup($id);
    $engines["backs up $engine with sudo"] = $backup($id, ['before' => $nonRoot, 'check' => fn (array $result) => expect($ssh($result))->toContain('sudo ')]);
    if ($id < 4) {
        $engines["backs up all databases of $engine"] = $backup($id, ['before' => $all($nonRoot, $set($id, ['dump_all' => true])), 'check' => fn (array $result) => expect($ssh($result))->toContain('compressor=')]);
    }
}

$environment = fn (string $text): array => ['match' => ' env', 'stdout' => $text];

return [
    // These jobs must change nothing.
    'idle' => [
        'does not run an occurrence twice',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.example.com']);
        $team = Team::factory()->create(['id' => 0, 'name' => 'Root Team']);
        $team->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/root', 'backup_success_webhook_notifications' => true, 'backup_failure_webhook_notifications' => true]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => 0])->id]);
        foreach ([0 => 'root', 1 => 'deploy'] as $id => $user) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'team_id' => 0, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
        $docker = fn (int $server): int => StandaloneDocker::where('server_id', $server)->value('id') ?? StandaloneDocker::factory()->create(['server_id' => $server])->id;
        $shared = ['environment_id' => $environment->id, 'destination_id' => $docker(0), 'destination_type' => StandaloneDocker::class, 'status' => 'running:healthy'];

        foreach ([
            [StandalonePostgresql::class, 1, ['postgres_user' => 'shop', 'postgres_password' => "pg'secret", 'postgres_db' => 'shop']],
            [StandaloneMysql::class, 2, ['mysql_root_password' => 'mysql-root-secret', 'mysql_password' => 'mysql-secret', 'mysql_database' => 'shop']],
            [StandaloneMariadb::class, 3, ['mariadb_root_password' => 'mariadb-root-secret', 'mariadb_password' => 'mariadb-secret', 'mariadb_database' => 'shop']],
            [StandaloneMongodb::class, 4, ['mongo_initdb_root_username' => 'root', 'mongo_initdb_root_password' => 'mongo secret/+']],
            [StandaloneClickhouse::class, 5, ['clickhouse_admin_password' => 'clickhouse-secret', 'clickhouse_db' => 'shop']],
            [StandaloneInfluxdb::class, 6, ['influxdb_admin_password' => 'influx-secret', 'influxdb_admin_token' => 'influx-token', 'influxdb_bucket' => 'shop']],
            [StandaloneSqlite::class, 7, ['image' => 'keinos/sqlite3:3.50.4', 'sqlite_databases' => 'shop.db,users.db']],
            [StandaloneRedis::class, 8, []],
        ] as [$class, $id, $values]) {
            $class::forceCreate(['id' => $id, 'uuid' => "database-$id", 'name' => "Shop DB $id", ...$shared, ...$values]);
            ScheduledDatabaseBackup::forceCreate(['id' => $id, 'uuid' => "backup-$id", 'team_id' => 0, 'enabled' => true, 'save_s3' => false, 'frequency' => 'daily', 'database_type' => $class, 'database_id' => $id]);
        }
        StandalonePostgresql::forceCreate(['id' => 0, 'uuid' => 'coolify-db-row', 'name' => 'coolify-db', ...$shared, 'status' => 'exited', 'destination_id' => $docker(1), 'postgres_user' => 'coolify', 'postgres_password' => 'coolify-secret', 'postgres_db' => 'coolify']);
        // Schedules of old installations can have the id 0.
        ScheduledDatabaseBackup::forceCreate(['id' => 0, 'uuid' => 'backup-0', 'team_id' => 0, 'enabled' => true, 'save_s3' => false, 'frequency' => 'daily', 'database_type' => StandalonePostgresql::class, 'database_id' => 0]);

        Service::factory()->create(['id' => 1, 'uuid' => 'service-1', 'name' => 'My Service', 'server_id' => 1, 'environment_id' => $environment->id, 'destination_id' => $docker(1)]);
        Application::factory()->create(['id' => 1, 'uuid' => 'application-1', 'name' => 'Compose App', 'build_pack' => 'dockercompose', 'environment_id' => $environment->id, 'destination_id' => $docker(1)]);
        foreach ([
            20 => ['service_id' => 1, 'image' => 'supabase/postgres:15.1'],
            21 => ['service_id' => 1, 'image' => 'mysql:8'],
            22 => ['service_id' => 1, 'image' => 'linuxserver/mariadb:11'],
            23 => ['service_id' => 1, 'image' => 'mongo:7'],
            24 => ['service_id' => 1, 'image' => 'cassandra:5'],
            25 => ['service_id' => 1, 'image' => 'redis:7'],
            26 => ['application_id' => 1, 'image' => 'postgres:16'],
        ] as $id => $values) {
            ServiceDatabase::forceCreate(['id' => $id, 'uuid' => "part-$id", 'name' => "db-$id", 'status' => 'running:healthy', ...$values]);
            ScheduledDatabaseBackup::forceCreate(['id' => $id, 'uuid' => "backup-$id", 'team_id' => 0, 'enabled' => true, 'save_s3' => false, 'frequency' => 'daily', 'database_type' => ServiceDatabase::class, 'database_id' => $id]);
        }

        foreach ([1 => [], 2 => ['endpoint' => 'http://s3-two.example.com:9000', 'use_path_style_endpoint' => false], 3 => ['endpoint' => 'http://s3-three.example.com/storage/v1/s3', 'skip_tls_verification' => true]] as $id => $values) {
            S3Storage::forceCreate(['id' => $id, 'uuid' => "s3-$id", 'name' => "Storage $id", 'region' => 'eu-central-1', 'key' => "s3-key-$id", 'secret' => "s3-secret-$id", 'bucket' => 'bucket', 'endpoint' => 'http://s3.example.com', 'team_id' => 0, 'is_usable' => true, ...$values]);
        }
    },

    'cases' => [
        ...$engines,

        // The databases of a schedule.
        'backs up each selected database' => $backup(1, ['before' => $set(1, ['databases_to_backup' => 'shop, users,odd name']), 'check' => fn (array $result) => expect(array_column($added($result), 'status'))->toBe(['success', 'success', 'success'])]),
        'continues after a dump that fails' => $backup(1, [
            'before' => $set(1, ['databases_to_backup' => 'shop,users']),
            'ssh' => [['match' => "'\\''shop'\\'' >", 'stderr' => "pg_dump: error: password pg'secret is wrong", 'exit_code' => 1], $size],
            'check' => fn (array $result) => expect(array_column($added($result), 'status'))->toBe(['failed', 'success'])->and($added($result)[0])->toMatchArray(['filename' => null, 'message' => 'pg_dump: error: password <REDACTED> is wrong'])
                ->and($queued($result))->toContain('BackupFailed', 'BackupSuccess'),
        ]),
        'refuses an unsafe database name' => $backup(1, ['before' => $set(1, ['databases_to_backup' => 'shop;id']), 'check' => fn (array $result) => expect($added($result)[0]['status'])->toBe('failed')->and($ssh($result))->not->toContain('pg_dump')]),
        'backs up MongoDB without some collections' => $backup(4, ['before' => $set(4, ['databases_to_backup' => 'shop:logs, sessions|users'])]),
        'backs up MongoDB 4 with TLS' => $backup(4, ['before' => $all($set(4, ['databases_to_backup' => 'shop:logs|users|*']), fn () => DB::table('standalone_mongodbs')->update(['image' => 'mongo:4.4', 'enable_ssl' => true, 'ssl_mode' => 'verify-full']))]),
        'refuses an unsafe SQLite file' => $backup(7, ['before' => $set(7, ['databases_to_backup' => '../etc/passwd']), 'check' => fn (array $result) => expect($added($result)[0]['status'])->toBe('failed')]),
        'does not back up Redis' => $backup(8, ['outcome' => 'failed', 'check' => fn (array $result) => expect($added($result))->toBe([])]),
        'does not back up Redis with selected databases' => $backup(8, ['outcome' => 'failed', 'before' => $set(8, ['databases_to_backup' => '1,2']), 'check' => fn (array $result) => expect($added($result))->toBe([])]),

        // The database of Coolify.
        'backs up the instance database on the Coolify host' => $backup(0, ['check' => fn (array $result) => expect($added($result)[0]['filename'])->toStartWith('/data/coolify/backups/coolify/coolify-db-192021')]),
        'backs up all databases of the instance' => $backup(0, ['before' => $all($nonRoot, $set(0, ['dump_all' => true]))]),

        // Databases of services and Compose applications.
        'backs up a PostgreSQL service' => $backup(20, ['ssh' => [$environment("POSTGRES_USER=admin\nPOSTGRES_PASSWORD=service'secret\nPOSTGRES_DB=app\n"), $size], 'check' => fn (array $result) => expect($ssh($result))->toContain('PGHOST', 'PGPASSWORD')]),
        'backs up the selected databases of a PostgreSQL service' => $backup(20, ['before' => $set(20, ['databases_to_backup' => 'one,two']), 'ssh' => [$environment("PGUSER=pg\n"), $size]]),
        'backs up the database of the PostgreSQL user' => $backup(20, ['ssh' => [$environment("PGUSER=pg\n"), $size], 'check' => fn (array $result) => expect($added($result)[0]['database_name'])->toBe('pg')]),
        'fails for an empty name in a PostgreSQL service' => $backup(20, ['normalize' => fn (array $result): array => json_decode(preg_replace('/, called in .*? on line \d+/', '', json_encode($result)), true), 'ssh' => [$environment("POSTGRES_DB=\n"), $size], 'check' => null]),
        'backs up all databases of a PostgreSQL service' => $backup(20, ['before' => $set(20, ['dump_all' => true]), 'ssh' => [$environment("POSTGRES_PASSWORD=secret-1\n"), $size]]),
        'backs up a MySQL service with the first login that works' => $backup(21, [
            'ssh' => [$environment("MYSQL_ROOT_PASSWORD=root-secret\nMYSQL_USER=app user\nMYSQL_PASSWORD=app-secret\nMYSQL_DATABASE=app\n"), ['match' => 'app user', 'stdout' => 'ok'], $size],
            'check' => fn (array $result) => expect($ssh($result))->toContain('--no-tablespaces'),
        ]),
        'backs up a MariaDB service with the login of root' => $backup(22, ['before' => $set(22, ['dump_all' => true]), 'ssh' => [$environment("MYSQL_ROOT_PASSWORD=root-secret\nMARIADB_DATABASE=app\n"), $size], 'check' => fn (array $result) => expect($ssh($result))->toContain('--all-databases')]),
        'reports a MySQL service without a database' => $backup(21, ['ssh' => [$environment("MYSQL_ROOT_PASSWORD=root-secret\n")], 'check' => fn (array $result) => expect($added($result)[0]['message'])->toContain('does not set MYSQL_DATABASE')->and($queued($result))->toContain('BackupFailed')]),
        'reports a MariaDB service without a database' => $backup(22, ['ssh' => [$environment("X=1\n")], 'check' => fn (array $result) => expect($added($result)[0]['message'])->toContain('MARIADB_DATABASE or MYSQL_DATABASE')]),
        'backs up a MongoDB service' => $backup(23, ['ssh' => [$environment("MONGO_INITDB_ROOT_USERNAME=root\nMONGO_INITDB_ROOT_PASSWORD=p@ss word\n"), $size]]),
        'fails for a MongoDB service without a login' => $backup(23, ['ssh' => [['match' => ' env', 'exit_code' => 1]], 'check' => fn (array $result) => expect($added($result)[0]['message'])->toContain('MongoDB credentials not found')]),
        'backs up a Cassandra service' => $backup(24),
        'backs up keyspaces of a Cassandra service' => $backup(24, ['before' => $set(24, ['databases_to_backup' => 'shop,bad-name']), 'check' => fn (array $result) => expect(array_column($added($result), 'status'))->toBe(['success', 'failed'])]),
        'backs up the keyspace all of a Cassandra service' => $backup(24, ['before' => $set(24, ['dump_all' => true])]),
        'does not back up a Redis service' => $backup(25, ['check' => fn (array $result) => expect($added($result))->toBe([])]),
        'backs up a database with a custom type' => $backup(25, ['before' => fn () => DB::table('service_databases')->where('id', 25)->update(['custom_type' => 'postgresql']), 'ssh' => [$environment("POSTGRES_DB=app\n"), $size]]),
        'backs up a database of a Compose application' => $backup(26, ['ssh' => [['match' => 'docker ps', 'stdout' => "db-26-b\ndb-26-a\n"], $environment("POSTGRES_DB=app\n"), $size], 'check' => fn (array $result) => expect($ssh($result))->toContain('db-26-a')->not->toContain("'db-26-b'")]),
        'fails without a container of the Compose application' => $backup(26, ['outcome' => 'failed', 'check' => fn (array $result) => expect($added($result))->toBe([])->and($queued($result))->toContain('BackupFailed')]),
        'fails when the environment cannot be read' => $backup(20, ['ssh' => [['match' => ' env', 'stderr' => 'No such container', 'exit_code' => 1]], 'outcome' => 'failed', 'check' => null]),

        // Dumps that fail.
        ...array_map(fn (array $reply): array => $backup(1, ['ssh' => [['match' => 'pg_dump', ...$reply], $size], 'check' => fn (array $result) => expect($added($result)[0])->toMatchArray(['status' => 'failed', 'filename' => null])->and($ssh($result))->toContain('rm -f')]), [
            'fails when the dump is killed' => ['stderr' => 'dumping', 'exit_code' => 137],
            'fails when the database stops' => ['stderr' => 'dumping', 'exit_code' => 143],
            'fails when the connection closes' => ['stderr' => 'Connection reset', 'exit_code' => 255],
            'fails when the dump takes too long' => ['exit_code' => 124],
        ]),
        'fails with an empty file' => $backup(1, ['ssh' => [['match' => 'du -b', 'stdout' => "0\t/data\n"]], 'check' => fn (array $result) => expect($added($result)[0]['message'])->toBe('Local backup file is empty or was not created')]),
        'fails with an empty file and the output of the dump' => $backup(1, ['ssh' => [['match' => 'pg_dump', 'stdout' => 'nothing to dump']], 'check' => fn (array $result) => expect($added($result)[0]['message'])->toBe('nothing to dump')]),
        'removes the files of a failed ClickHouse dump' => $backup(5, ['ssh' => [['match' => 'BACKUP DATABASE', 'stderr' => 'No disk space', 'exit_code' => 1]], 'check' => fn (array $result) => expect($added($result)[0]['status'])->toBe('failed')->and($ssh($result))->toContain('rm -f')]),
        'keeps older backups when every dump fails' => $backup(1, ['before' => $all($set(1, ['database_backup_retention_amount_locally' => 1]), $history([1 => [], 2 => [], 3 => []])), 'ssh' => [['match' => 'pg_dump', 'exit_code' => 1]], 'check' => fn (array $result) => expect($result['rows']['scheduled_database_backup_executions'])->not->toHaveKey('changed')->not->toHaveKey('removed')]),
        'does not repeat the failure notification' => $backup(1, ['before' => $throttled(BackupFailed::class), 'ssh' => [['match' => 'pg_dump', 'exit_code' => 1]], 'check' => fn (array $result) => expect($added($result)[0]['status'])->toBe('failed')]),

        // Uploads.
        'uploads a backup' => $upload(more: ['check' => fn (array $result) => expect($added($result)[0])->toMatchArray(['s3_uploaded' => true, 'local_storage_deleted' => false])->and($ssh($result))->toContain('mc cp')->not->toContain('"s3-secret-1')]),
        'uploads a backup and removes the local file' => $upload(more: ['before' => $all($nonRoot, $copies(1), $set(1, ['disable_local_backup' => true])), 'check' => fn (array $result) => expect($added($result)[0])->toMatchArray(['s3_uploaded' => true, 'local_storage_deleted' => true])]),
        'uploads a backup to two storages' => $upload(more: ['before' => $copies(1, 2), 'check' => fn (array $result) => expect($result['rows']['database_backup_s3_replicas']['added'])->toHaveCount(2)]),
        'uploads a backup of a service' => $backup(23, ['before' => $all($copies(1), $set(23, ['save_s3' => true, 's3_storage_id' => 1])), 'ssh' => [$environment("MONGO_INITDB_ROOT_USERNAME=root\nMONGO_INITDB_ROOT_PASSWORD=secret-1\n"), $size], 'http' => [$bucket], 'normalize' => $unsigned]),
        'uploads with a checksum when the bucket needs it' => $upload([['match' => 'checksum=MD5'], ['match' => 'mc cp', 'stderr' => 'Missing required header: Content-MD5 OR x-amz-checksum', 'exit_code' => 1]], ['check' => fn (array $result) => expect($added($result)[0]['s3_uploaded'])->toBeTrue()]),
        'accepts an upload that fails after the object is complete' => $upload([['match' => 'mc cp', 'exit_code' => 1], ['match' => 'mc stat', 'stdout' => '{"status":"success","type":"file","size":4096}']], ['check' => fn (array $result) => expect($added($result)[0]['s3_uploaded'])->toBeTrue()]),
        'uploads with curl when the endpoint has a path' => $upload(more: ['before' => $copies(3), 'check' => fn (array $result) => expect($ssh($result))->toContain('curl --config')]),
        'keeps the local file when an upload fails' => $upload([['match' => 'mc cp', 'stderr' => 'Access Denied for s3-key-1', 'exit_code' => 124]], ['before' => $all($copies(1), $set(1, ['disable_local_backup' => true])), 'check' => $warned('The backup timeout of 3600 seconds has passed.')]),
        'keeps the local file when one of two uploads fails' => $upload([['match' => 's3-two', 'stderr' => 'Bad login s3-key-2', 'exit_code' => 1]], ['before' => $all($copies(1, 2), $set(1, ['disable_local_backup' => true])), 'check' => $warned('Storage 2: Bad login <REDACTED>')]),
        'keeps the local file when the bucket is closed' => $upload(more: ['before' => $all($copies(1), $set(1, ['disable_local_backup' => true])), 'http' => [$closed], 'check' => $warned('Storage 1')]),
        'keeps the local file when the helper does not start' => $upload([['match' => 'docker run -d', 'stderr' => 'no such image', 'exit_code' => 125]], ['before' => $all($copies(1), $set(1, ['disable_local_backup' => true])), 'check' => $warned('no such image')]),
        'sends one email about a storage that does not work' => $upload(more: ['before' => $all($copies(1), function () {
            DB::table('s3_storages')->where('id', 1)->update(['endpoint' => 'http://10.0.0.1:9000', 'name' => 'Storage *1*']);
        }, $admins), 'http' => [['match' => 'api.resend.com', 'body' => ['id' => 'email-1']]], 'env' => ['RESEND_BASE_URL' => 'http://api.resend.com'],
            'check' => fn (array $result) => expect($result['rows']['s3_storages']['changed'][1])->toMatchArray(['is_usable' => [true, false], 'unusable_email_sent' => [false, true]])
                ->and(json_encode($result['outside']['http']))->toContain('owner@example.com', 'admin@example.com')->not->toContain('member@example.com')]),
        'sends the answer of the storage in the email' => $upload(more: ['before' => $all($copies(1), $admins), 'http' => [['match' => 'api.resend.com', 'body' => ['id' => 'email-1']], ['body' => '<?xml version="1.0"?><Error><Code>AccessDenied</Code><Message>The session timeout has passed.</Message></Error>'] + $closed], 'env' => ['RESEND_BASE_URL' => 'http://api.resend.com'],
            'check' => fn (array $result) => expect(json_encode($result['outside']['http']))->toContain('Unable to list contents for', 'The session timeout has passed.')]),
        'does not repeat the email about a storage' => $upload(more: ['before' => $all($copies(1), fn () => DB::table('s3_storages')->where('id', 1)->update(['endpoint' => 'http://10.0.0.1:9000', 'unusable_email_sent' => true]),
            fn () => InstanceSettings::find(0)->update(['resend_enabled' => true, 'resend_api_key' => 'resend-key'])), 'check' => fn (array $result) => expect($result['outside']['http'])->toBe([])]),
        'stops uploads when every storage is gone' => $upload(more: ['before' => $all($copies(1), $set(1, ['disable_local_backup' => true]), fn () => DB::table('s3_storages')->where('id', 1)->delete()), 'check' => $warned('Backup storage configuration is missing')]),

        // Retention.
        'keeps an amount of local backups' => $backup(1, ['before' => $all($set(1, ['database_backup_retention_amount_locally' => 2]), $history([1 => [], 2 => [], 3 => [], 4 => ['database_name' => 'old-db'], 5 => ['status' => 'failed', 'filename' => null]])),
            'check' => fn (array $result) => expect($result['rows']['scheduled_database_backup_executions']['removed'])->toEqualCanonicalizing([102, 103, 104])]),
        'keeps days of local backups' => $backup(1, ['before' => $all($nonRoot, $set(1, ['database_backup_retention_days_locally' => 2]), $history([1 => [], 2 => [], 3 => [], 4 => []])), 'check' => fn (array $result) => expect($result['rows']['scheduled_database_backup_executions']['removed'])->toEqualCanonicalizing([103, 104])]),
        'keeps a size of local backups' => $backup(1, ['before' => $all($set(1, ['database_backup_retention_max_storage_locally' => 1.5]), $history([1 => ['size' => 1 << 30], 2 => ['size' => 1 << 30], 3 => []])), 'check' => fn (array $result) => expect($result['rows']['scheduled_database_backup_executions']['removed'])->toEqualCanonicalizing([102, 103])]),
        'keeps the records of files that the server cannot delete' => $backup(1, ['before' => $all($set(1, ['database_backup_retention_amount_locally' => 1]), $history([1 => [], 2 => []])), 'ssh' => [['match' => 'day-1.dmp', 'stderr' => 'Read-only file system', 'exit_code' => 1], $size], 'check' => fn (array $result) => expect($result['rows']['scheduled_database_backup_executions'])->not->toHaveKey('removed')->not->toHaveKey('changed')]),
        'keeps the local file until a storage has a copy' => $upload(more: ['before' => $all($copies(1), $set(1, ['database_backup_retention_amount_locally' => 1, 'disable_local_backup' => true]), $history([1 => ['copies' => [1]], 2 => [], 3 => ['copies' => [1]]])), 'check' => fn (array $result) => expect(array_keys($result['rows']['scheduled_database_backup_executions']['changed'] ?? []))->not->toContain(102)]),
        'keeps an amount of copies in each storage' => $upload(more: ['before' => $all($copies(1, 2), $set(1, ['database_backup_retention_amount_s3' => 2]), $history([1 => ['copies' => [1, 2]], 2 => ['copies' => [1]], 3 => ['copies' => [1, 2], 'local_storage_deleted' => true]])), 'http' => [$bucket, $deleted],
            'check' => fn (array $result) => expect($result['rows']['scheduled_database_backup_executions']['removed'])->toBe([103])]),
        'keeps the record of a copy that the storage does not delete' => $upload(more: ['before' => $all($copies(1), $set(1, ['database_backup_retention_amount_s3' => 1]), $history([1 => ['copies' => [1], 'local_storage_deleted' => true]])), 'http' => [$bucket, ['match' => 'DELETE ', 'status' => 403]],
            'check' => fn (array $result) => expect($result['rows']['scheduled_database_backup_executions'])->not->toHaveKey('removed')]),
        'forgets the copies in a deleted storage' => $upload(more: ['before' => $all($copies(1), $history([1 => ['copies' => [2], 'local_storage_deleted' => true], 2 => ['copies' => [2]]]), fn () => DB::table('s3_storages')->where('id', 2)->delete()), 'check' => null]),

        // Runs that do not start.
        'ends the occurrence of a scheduled backup' => $backup(1, ['args' => $run(1, 'occurrence-1'), 'before' => $occurrence(1), 'check' => fn (array $result) => expect($result['rows']['scheduled_job_deliveries']['removed'])->toHaveCount(1)]),
        'does not run an occurrence twice' => $backup(1, ['args' => $run(1, 'occurrence-1'), 'before' => $occurrence(1, 'failed'), 'check' => fn (array $result) => expect($result['rows'])->toBe([])]),
        'skips the occurrence of a disabled schedule' => $backup(1, ['args' => $run(1, 'occurrence-1'), 'before' => $all($occurrence(1), $set(1, ['enabled' => false])), 'check' => fn (array $result) => expect($added($result))->toBe([])]),
        'runs a disabled schedule on request' => $backup(1, ['before' => $set(1, ['enabled' => false])]),
        'skips a second run' => $backup(1, ['args' => $run(1, 'occurrence-1'), 'before' => $all($occurrence(1), fn () => Cache::lock('laravel-queue-overlap:'.DatabaseBackupJob::class.':database-backup-1', 600)->get()), 'check' => fn (array $result) => expect($added($result))->toBe([])]),
        'skips a stopped database' => $backup(1, ['before' => fn () => DB::table('standalone_postgresqls')->where('id', 1)->update(['status' => 'exited']), 'check' => fn (array $result) => expect($added($result))->toBe([])]),
        'skips a database that starts' => $backup(1, ['before' => fn () => activity()->withProperties(['type_uuid' => 'database-1', 'status' => 'in_progress'])->event('inline')->log('[]'), 'check' => fn (array $result) => expect($added($result)[0]['message'])->toStartWith('Skipped: a start')]),
        'skips a database with a reserved start' => $backup(1, ['before' => fn () => DatabaseOperationReservation::acquire('database-1'), 'check' => fn (array $result) => expect($added($result)[0]['message'])->toStartWith('Skipped: a start')]),
        'skips a database of an application that deploys' => $backup(26, ['before' => fn () => DB::table('application_deployment_queues')->insert(['application_id' => '1', 'deployment_uuid' => 'deployment-1', 'pull_request_id' => 0, 'status' => 'queued']), 'check' => fn (array $result) => expect($added($result)[0]['message'])->toStartWith('Skipped: a deployment')]),
        'ends stale executions' => $backup(1, ['before' => $history([1 => ['status' => 'running', 'filename' => null], 0 => ['status' => 'running', 'created_at' => '2026-03-04 04:00:00']]), 'check' => fn (array $result) => expect($result['rows']['scheduled_database_backup_executions']['changed'][101]['status'])->toBe(['running', 'failed'])]),
        'deletes the schedule of a deleted team' => $backup(1, ['before' => $set(1, ['team_id' => 99]), 'check' => fn (array $result) => expect($result['rows']['scheduled_database_backups']['removed'])->toBe([1])]),
        'fails without a database' => $backup(1, ['before' => fn () => DB::table('standalone_postgresqls')->where('id', 1)->delete(), 'outcome' => 'failed', 'check' => null]),
        'tells the team that a backup works again' => $backup(1, ['before' => $throttled(BackupFailed::class), 'check' => fn (array $result) => expect($queued($result))->toContain('backup_recovered')]),
        'tells the team that uploads work again' => $backup(0, ['before' => fn () => DB::table('notification_throttles')->insert(['notifiable_type' => ScheduledDatabaseBackup::class, 'notifiable_id' => 0, 'notification' => BackupSuccessWithS3Warning::class, 'sent_at' => now()]), 'check' => fn (array $result) => expect($queued($result))->toContain('backup_recovered')]),
        // The worker of Laravel would end the test process at the timeout, which is 120 seconds longer than the one of the backup.
        'reports a worker timeout' => $backup(21, [
            'args' => $run(21, 'occurrence-1'),
            'runtimes' => ['go'],
            'before' => $all($occurrence(21), $set(21, ['timeout' => -118])),
            'ssh' => [['match' => ' env', 'delay_ms' => 20000]],
            'outcome' => 'failed',
            'check' => fn (array $result) => expect($result['rows']['scheduled_job_deliveries']['changed'][1]['status'])->toBe(['enqueued', 'failed'])
                ->and($queued($result))->toContain('BackupFailed', 'App\\\\Jobs\\\\DatabaseBackupJob has timed out.'),
        ]),
    ],
];
