<?php

use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

const BACKUP_STAMPS = ['created_at' => '2026-02-01 10:00:00', 'updated_at' => '2026-02-01 10:01:30'];

const BACKUP_FORM = ['enabled' => true, 'frequency' => 'daily', 'database_backup_retention_amount_locally' => 7, 'database_backup_retention_days_locally' => 0, 'database_backup_retention_max_storage_locally' => 0.5,
    'database_backup_retention_amount_s3' => 7, 'database_backup_retention_days_s3' => 0, 'database_backup_retention_max_storage_s3' => 0, 'save_s3' => false, 'disable_local_backup' => true,
    's3_storage_ids' => [], 'databases_to_backup' => 'coolify', 'dump_all' => false, 'timeout' => 600, 'missing_backup_notification_days' => 2];

/** coolify-db on the instance server, with a schedule, two storages and one run of each kind. */
function instanceBackupRows(array $server = [], array $schedule = [], bool $runs = true): void
{
    settingsLocalhost(settings: ['server_timezone' => 'Europe/Budapest', ...$server]);
    $docker = DB::table('standalone_dockers')->first();
    DB::table('standalone_dockers')->insert([...(array) $docker, 'id' => 0, 'uuid' => 'docker-local', 'server_id' => 0, 'name' => 'coolify', 'network' => 'coolify']);
    $database = (array) DB::table('standalone_postgresqls')->where('uuid', 'postgres-shop')->first();
    DB::table('standalone_postgresqls')->insert([...$database, 'id' => 0, 'uuid' => 'coolify-db', 'name' => 'coolify-db', 'description' => 'Coolify & database', 'postgres_user' => 'coolify', 'status' => 'exited:unhealthy',
        'environment_id' => null, 'destination_id' => 0, 'destination_type' => StandaloneDocker::class]);
    foreach ([7 => ['One <b>', 0, true], 8 => ['Broken', 0, false], 9 => ['Foreign', webTeam(), true]] as $id => [$name, $team, $usable]) {
        DB::table('s3_storages')->insert([...BACKUP_STAMPS, 'id' => $id, 'uuid' => "storage-$id", 'name' => $name, 'type' => 's3', 'region' => 'eu-1', 'key' => Crypt::encryptString('AKID'), 'secret' => Crypt::encryptString('secret'),
            'bucket' => "bucket-$id", 'endpoint' => 'http://s3.example.com', 'is_usable' => $usable, 'team_id' => $team]);
    }
    $backup = DB::table('scheduled_database_backups')->insertGetId([...BACKUP_STAMPS, 'uuid' => 'instance-schedule', 'enabled' => true, 'frequency' => '0 0 * * *', 'save_s3' => true, 's3_storage_id' => 7, 'database_type' => StandalonePostgresql::class,
        'database_id' => 0, 'team_id' => 0, ...$schedule]);
    foreach ([7, 8] as $storage) {
        DB::table('scheduled_database_backup_s3_storage')->insert([...BACKUP_STAMPS, 'scheduled_database_backup_id' => $backup, 's3_storage_id' => $storage]);
    }
    foreach ($runs ? [
        ['status' => 'success', 'filename' => "/data/coolify/backups/it's $(id).dmp", 'size' => '1536', 's3_uploaded' => true, 'message' => 'password=secret-value', 'finished_at' => '2026-02-01 10:01:30', 'database_name' => 'coolify'],
        ['status' => 'success', 'filename' => '/data/two.dmp', 'size' => '5', 's3_uploaded' => false, 'local_storage_deleted' => true, 'finished_at' => '2026-02-01 12:01:30'],
        ['status' => 'running'], ['status' => 'failed', 'message' => 'failed <b>', 'finished_at' => '2026-02-03 10:01:30', 'size' => '0', 'filename' => ' '],
        ['status' => 'success', 's3_uploaded' => true, 's3_storage_deleted' => true, 'local_storage_deleted' => true, 'finished_at' => '2026-02-01 10:01:30'],
        ['status' => 'success', 's3_uploaded' => true, 'finished_at' => '2026-02-01 10:01:30'], ...array_fill(0, 7, ['status' => 'success', 'size' => '1073741824', 'finished_at' => '2026-02-01 10:01:30']),
    ] : [] as $i => $run) {
        $id = DB::table('scheduled_database_backup_executions')->insertGetId([...BACKUP_STAMPS, 'created_at' => sprintf('2026-01-%02d 23:00:00', 28 - $i), 'uuid' => "run-$i", 'scheduled_database_backup_id' => $backup, 'local_storage_deleted' => false, ...$run]);
        foreach ([[[7, true, false], [8, false, false]], [[7, true, true], [999, null, false]], [[7, null, false]]][$i] ?? [] as [$storage, $uploaded, $deleted]) {
            $storage === 999 || DB::table('database_backup_s3_replicas')->insert([...BACKUP_STAMPS, 'execution_id' => $id, 's3_storage_id' => $storage, 's3_uploaded' => $uploaded, 's3_storage_deleted' => $deleted, 'message' => $uploaded === false ? 'No <space>' : null]);
        }
    }
}

function instanceRun(string $uuid): ?int
{
    return DB::table('scheduled_database_backup_executions')->where('uuid', $uuid)->value('id');
}

describe('settings backup', function () {
    it('opens for instance admins', function (string $user, array $server = [], string $without = '') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $server, $without) {
            $browser->random(['title', 'runningFor']);
            instanceBackupRows($server);
            match ($without) {
                'schedule' => DB::table('scheduled_database_backups')->delete(),
                'database' => DB::table('standalone_postgresqls')->where('id', 0)->delete(),
                'server' => DB::table('servers')->where('id', 0)->delete(),
                default => null,
            };
            $user === 'guest' || $browser->login($user);
            $browser->visit('/settings/backup');
            $browser->get('/settings/backup/executions?skip=10', ['Accept' => 'application/json']);
            $browser->get('/settings/backup/executions/download-status?id=x', ['Accept' => 'application/json']);
        });
    })->with([['root'], ['owner'], ['member'], ['granted'], ['guest'], ['root', ['is_reachable' => false]], ['root', ['force_disabled' => true]], ['root', [], 'schedule'], ['root', [], 'database'], ['root', [], 'server']]);

    it('refuses the actions of other users', function (string $user, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $path) {
            instanceBackupRows();
            $user === 'guest' || $browser->login($user);
            inertiaForm($browser, "/settings/backup/$path", ['executionId' => instanceRun('run-0'), ...BACKUP_FORM], '/settings/backup');
        });
    })->with(['owner', 'guest'])->with(['configure', 'description', 'before-update', 'schedule', 'toggle', 'toggle-s3', 'now', 'executions/cleanup-failed', 'executions/cleanup-deleted', 'executions/delete', 'executions/download']);

    it('configures the instance database', function (string $missing, array $ssh = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($missing, $ssh) {
            $browser->random(['uuid', 'backup_uuid', 'database_uuid', 'title', 'runningFor']);
            instanceBackupRows(runs: false);
            DB::table('scheduled_database_backup_s3_storage')->delete();
            $missing === 'nothing' || DB::table('scheduled_database_backups')->delete();
            $missing === 'database' && DB::table('standalone_postgresqls')->where('id', 0)->delete();
            $browser->login('root');
            $browser->outside(ssh: $ssh);
            inertiaForm($browser, '/settings/backup/configure', page: '/settings/backup');
        });
    })->with(function () {
        $inspect = fn (array $env): array => [['match' => 'docker inspect coolify-db', 'stdout' => json_encode([['Config' => ['Env' => $env]]])]];

        return [['nothing'], ['schedule'], ['database', $inspect(['POSTGRES_USER=coolify', 'POSTGRES_PASSWORD=a=b', 'POSTGRES_DB=coolify', 'PATH=/bin'])], ['database', $inspect(['POSTGRES_USER=coolify'])],
            ['database', $inspect(['broken'])], ['database', [['match' => 'docker inspect', 'stderr' => 'Error: No such object: coolify-db', 'exit_code' => 1]]]];
    });

    it('saves the settings of the page', function (string $path, array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($path, $form) {
            $browser->random(['title', 'runningFor']);
            instanceBackupRows();
            $browser->login('root');
            inertiaForm($browser, "/settings/backup/$path", $form, '/settings/backup');
        });
    })->with([['description', ['description' => 'New <b>']], ['description', []], ['description', ['description' => ['x']]], ['before-update', ['enabled' => true]], ['before-update', ['enabled' => false]], ['before-update', ['enabled' => 'maybe']], ['before-update', []]]);

    it('saves the schedule', function (string $path, array $form, array $schedule = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($path, $form, $schedule) {
            $browser->random(['title', 'runningFor']);
            instanceBackupRows(schedule: $schedule);
            $browser->login('root');
            inertiaForm($browser, "/settings/backup/$path", $form, '/settings/backup');
        });
    })->with([
        'all' => ['schedule', BACKUP_FORM], 'storage' => ['schedule', [...BACKUP_FORM, 'save_s3' => true, 's3_storage_ids' => [7]]], 'no storage' => ['schedule', [...BACKUP_FORM, 'save_s3' => true]],
        'foreign storage' => ['schedule', [...BACKUP_FORM, 'save_s3' => true, 's3_storage_ids' => [9]]], 'cron' => ['schedule', [...BACKUP_FORM, 'frequency' => 'sometimes']], 'errors' => ['schedule', [...BACKUP_FORM, 'timeout' => 5, 'enabled' => 'maybe']],
        'names' => ['schedule', [...BACKUP_FORM, 'databases_to_backup' => 'a;id']], 'nothing' => ['schedule', []], 'off' => ['toggle', []], 'on' => ['toggle', [], ['enabled' => false]],
        'storage off' => ['toggle-s3', [...BACKUP_FORM, 'save_s3' => true, 's3_storage_ids' => [7]]], 'storage on' => ['toggle-s3', [...BACKUP_FORM, 's3_storage_ids' => [7]]], 'storage on without one' => ['toggle-s3', BACKUP_FORM],
        'now' => ['now', []],
    ]);

    it('cleans the runs', function (string $path, bool $twice) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($path, $twice) {
            instanceBackupRows();
            $browser->login('root');
            foreach (range(1, $twice ? 2 : 1) as $_) {
                jsonForm($browser, "/settings/backup/executions/$path");
            }
        });
    })->with(['cleanup-failed', 'cleanup-deleted'])->with([true, false]);

    it('deletes a run', function (?string $run, array $form, array $ssh = [], array $http = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($run, $form, $ssh, $http) {
            instanceBackupRows();
            $browser->login('root');
            $browser->outside(ssh: $ssh, http: $http);
            jsonForm($browser, '/settings/backup/executions/delete', [...$run === null ? [] : ['executionId' => instanceRun($run) ?? 999], 'password' => LARAVEL_GO_WEB_PASSWORD, ...$form]);
        });
    })->with([
        'file' => ['run-0', []], 'wrong password' => ['run-0', ['password' => 'x']], 'no password' => ['run-0', ['password' => null]], 'none' => ['run-99', []], 'nothing' => [null, []], 'text' => [null, ['executionId' => 'x', 'selectedActions' => 'x']],
        'gone file' => ['run-1', []], 'copies' => ['run-0', ['selectedActions' => ['delete_backup_s3']], [], [['match' => '/bucket-7/', 'status' => 204]]],
        'refused' => ['run-0', [], [['match' => 'rm ', 'stderr' => 'Permission denied', 'exit_code' => 1]]],
    ]);

    it('downloads a run', function (?string $run, bool $storage, array $ssh = [], string $file = '/data/coolify/backups/pg dump.dmp') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($run, $storage, $ssh, $file) {
            $browser->random(['downloadId']);
            instanceBackupRows();
            DB::table('scheduled_database_backup_executions')->where('uuid', 'run-0')->update(['filename' => $file]);
            $storage && instanceSettingsRow(['file_download_s3_storage_id' => 7]);
            $browser->login('root');
            $browser->outside(ssh: $ssh);
            jsonForm($browser, '/settings/backup/executions/download', Arr::whereNotNull(['executionId' => $run === null ? null : instanceRun($run) ?? 999]));
        });
    })->with([['run-0', false], ['run-0', true, [['match' => 'stat -L', 'stdout' => "1536\n"]]], ['run-0', true, [['match' => 'stat -L']]], ['run-0', true, [['match' => 'stat -L', 'stdout' => '6000000000']]], 'unsafe path' => ['run-0', true, [], '/data/it\'s $(id).dmp'], ['run-1', true], ['run-3', true], ['run-99', false], [null, false]]);
});
