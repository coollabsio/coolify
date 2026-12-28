<?php

use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

const DATA_VOLUME_PAGES = ['application' => DATA_PATHS['application'].'/backups', 'service' => DATA_PATHS['service'].'/storage-backups'];

/** The generated values and the values that follow the clock. */
const DATA_CLOCK = ['runningFor', 'lastRunAt'];

/**
 * A volume with four runs, a directory without a run, and a database with a run. The application is a Compose application.
 */
function dataVolumes(string $type, array $schedule = []): void
{
    dataRunning();
    [$one, $two, $foreign] = [dataStorage('one', ['name' => 'b <one>']), dataStorage('two', ['name' => 'A two', 'is_usable' => false, 'type' => 'sftp']), dataStorage('three', ['team_id' => 0])];
    DB::table('applications')->where('uuid', 'app-shop')->update(['build_pack' => 'dockercompose']);
    $database = DB::table('service_databases')->where('uuid', 'part-db')->value('id');
    DB::table('service_databases')->where('id', $database)->update(['image' => 'postgres:16', 'human_name' => 'Orders', ...($type === 'application' ? ['service_id' => null, 'application_id' => dataId('application')] : [])]);
    [$class, $id] = $type === 'application' ? [DATA_MODELS[$type][2], dataId($type)] : [ServiceApplication::class, DB::table('service_applications')->where('uuid', 'part-web')->value('id')];
    $volume = DB::table('local_persistent_volumes')->insertGetId(['uuid' => 'volume-shop', 'name' => 'service-shop_data', 'mount_path' => '/data', 'resource_type' => $class, 'resource_id' => $id, ...DATA_STAMPS]);
    DB::table('local_persistent_volumes')->insert(['uuid' => 'volume-free', 'name' => 'a-free', 'mount_path' => '/free', 'resource_type' => $class, 'resource_id' => $id, ...DATA_STAMPS]);
    foreach ([['directory-shop', '/srv/<shop>', true, false], ['file-shop', '/srv/shop.conf', false, false], ['host-shop', '/etc', true, true]] as $i => [$uuid, $path, $directory, $host]) {
        $directories[] = DB::table('local_file_volumes')->insertGetId(['uuid' => $uuid, 'fs_path' => $path, 'fs_path_hash' => hash('sha256', $path), 'mount_path' => "/mount$i", 'is_directory' => $directory, 'is_host_file' => $host, 'resource_type' => $class, 'resource_id' => $id, ...DATA_STAMPS]);
    }
    $backup = DB::table('scheduled_volume_backups')->insertGetId(['uuid' => 'volume-nightly', 'enabled' => true, 'frequency' => '0 3 * * *', 'backupable_type' => LocalPersistentVolume::class, 'backupable_id' => $volume, 'team_id' => dataTeam(),
        'save_s3' => true, 's3_storage_id' => $two, 'timeout' => 3600, 'retention_max_storage_s3' => 1.5, ...DATA_STAMPS, ...$schedule]);
    foreach ([$one, $two] as $storage) {
        DB::table('scheduled_volume_backup_s3_storage')->insert(['scheduled_volume_backup_id' => $backup, 's3_storage_id' => $storage, ...DATA_STAMPS]);
    }
    DB::table('scheduled_volume_backups')->insert(['uuid' => 'volume-off', 'enabled' => false, 'frequency' => 'weekly', 'backupable_type' => LocalFileVolume::class, 'backupable_id' => $directories[0], 'team_id' => dataTeam(), 'created_at' => '2026-01-02', 'updated_at' => '2026-01-02']);
    DB::table('scheduled_volume_backups')->insert(['uuid' => 'volume-other', 'enabled' => true, 'frequency' => 'weekly', 'backupable_type' => LocalPersistentVolume::class, 'backupable_id' => 999, 'team_id' => dataTeam(), ...DATA_STAMPS]);
    $runs = [
        ['success', 1536, true, false, ['s3_uploaded' => true, 'finished_at' => '2026-01-03 23:10:30']],
        ['success', 0, false, true, ['s3_uploaded' => false]],
        ['failed', null, null, false, ['message' => 'No <space> left', 'filename' => null, 'recovery_error' => 's3_auth', 'stop_recovery_pending' => true, 'recovery_needs_attention' => true]],
        ['running', null, null, false, ['filename' => null]],
        ['failed', null, null, true, ['message' => '0', 's3_uploaded' => true, 's3_storage_deleted' => true, 'recovery_error' => 'odd']],
    ];
    foreach ($runs as $i => [$status, $size, $copy, $gone, $more]) {
        $run = DB::table('scheduled_volume_backup_executions')->insertGetId(['uuid' => "volume-run-$i", 'status' => $status, 'size' => $size ?? 0, 'filename' => "/data/coolify/backups/volumes/it's $i.tar.gz", 'local_storage_deleted' => $gone, 'scheduled_volume_backup_id' => $backup,
            'created_at' => '2026-01-0'.($i + 2).' 23:00:00', 'updated_at' => '2026-01-0'.($i + 3).' 01:00:00', ...$more]);
        if ($copy !== null) {
            foreach ([$one, $foreign] as $storage) {
                DB::table('volume_backup_s3_replicas')->insert(['execution_id' => $run, 's3_storage_id' => $storage, 's3_uploaded' => $copy, 's3_storage_deleted' => false, 'message' => "copy <$i>", ...DATA_STAMPS]);
            }
        }
    }
    $nightly = DB::table('scheduled_database_backups')->insertGetId(['uuid' => 'part-nightly', 'enabled' => true, 'frequency' => 'daily', 'database_type' => ServiceDatabase::class, 'database_id' => $database, 'team_id' => dataTeam(), 'save_s3' => true, 's3_storage_id' => $one, ...DATA_STAMPS]);
    DB::table('scheduled_database_backup_executions')->insert(['uuid' => 'part-run', 'status' => 'success', 'size' => '2048', 'filename' => '/data/coolify/backups/part.dmp', 'message' => 'dumped <all>', 'scheduled_database_backup_id' => $nightly, 'created_at' => '2026-01-03 12:00:00', 'updated_at' => '2026-01-03 12:01:00']);
    dataInOrder();
}

/** The form of a schedule. */
function dataVolumeForm(array $changes = []): array
{
    $form = [...['frequency' => 'daily', 'enabled' => true, 'saveToS3' => false, 'disableLocalBackup' => true, 'stopDuringBackup' => true, 's3StorageIds' => [], 'retentionAmountLocally' => 3, 'retentionDaysLocally' => '4', 'retentionMaxStorageLocally' => 0.5,
        'retentionAmountS3' => 7, 'retentionDaysS3' => 0, 'retentionMaxStorageS3' => 0, 'timeout' => 600, 'missingBackupNotificationDays' => 2], ...$changes];
    if (is_array($form['s3StorageIds'])) {
        $ids = DB::table('s3_storages')->pluck('id', 'uuid');
        $form['s3StorageIds'] = array_map(fn (mixed $id): mixed => is_string($id) ? $ids[$id] ?? $id : $id, $form['s3StorageIds']);
    }

    return $form;
}

describe('volume backups', function () {
    it('have the same pages for each access', function (string $user, string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type) {
            $browser->random(DATA_CLOCK);
            dataVolumes($type);
            if ($user !== 'guest') {
                $browser->login($user);
            }
            $page = DATA_VOLUME_PAGES[$type];
            foreach (['?search=a&ui=svelte', '?backup_uuid=volume-nightly', '?backup_uuid=volume-off', '?backup_uuid=part-nightly', '?backup_uuid=none', '/volume-nightly', '/volume-nightly/executions', '/volume-nightly/danger', '/volume-off/executions', '/volume-other', '/none/executions'] as $query) {
                $browser->visit($page.$query);
            }
            $browser->get($page.'/volume-nightly?ui=svelte');
        });
    })->with(['guest', 'root', 'owner', 'member', 'granted', 'undecided'])->with(['application', 'service']);

    it('have a page without a storage or a database', function (string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type) {
            $browser->login('owner');
            $browser->visit(DATA_VOLUME_PAGES[$type]);
            DB::table('applications')->update(['is_archive_source' => true]);
            $browser->visit(DATA_VOLUME_PAGES[$type]);
        });
    })->with(['application', 'service']);

    it('follow the links of the database of a service', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            dataVolumes('service');
            $browser->login($user);
            foreach (['part-db/backups', 'part-db/backups?ui=svelte', 'part-db/backups/part-nightly', 'part-db/backups/part-nightly/executions', 'part-db/backups/part-nightly/danger', 'part-db/backups/none', 'part-sleeping/backups', 'none/backups'] as $path) {
                $browser->visit(DATA_PATHS['service'].'/'.$path);
            }
        });
    })->with(['owner', 'member', 'undecided']);

    it('list the runs in pages', function (string $user, string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type) {
            $browser->random(DATA_CLOCK);
            dataVolumes($type);
            if ($user !== 'guest') {
                $browser->login($user);
            }
            $reads = '/resources/volume-backups/'.$type.'/'.DATA_MODELS[$type][1];
            foreach (['', '?perPage=2&page=2', '?perPage=2&page=9', '?perPage=-1', '?page=x&perPage=500'] as $query) {
                $browser->get("$reads/schedules/volume-nightly/executions$query", DATA_JSON);
                $browser->get("$reads/service-executions$query", DATA_JSON);
            }
            foreach (['target', 'type', 'schedule', 'status', 'started', 'size', 'x'] as $column) {
                $browser->get("$reads/service-executions?sort={$column}_asc", DATA_JSON);
                $browser->get("$reads/service-executions?sort={$column}_desc", DATA_JSON);
            }
            foreach (['/schedules/none/executions', '/schedules/volume-other/executions', '/download-status', '/service-executions?sort='] as $path) {
                $browser->get($reads.$path, DATA_JSON);
            }
            $browser->get("/resources/volume-backups/$type/none/service-executions", DATA_JSON);
        });
    })->with(['guest', 'owner', 'member', 'granted'])->with(['application', 'service']);

    it('follow the team of the resource', function (string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type) {
            $browser->random(DATA_CLOCK);
            dataVolumes($type);
            DB::table('team_user')->insertOrIgnore(['team_id' => 0, 'user_id' => DB::table('users')->where('email', 'owner@coolify.test')->value('id'), 'role' => 'member']);
            $browser->login('owner');
            DB::table('projects')->where('uuid', 'project-shop')->update(['team_id' => 0]);
            $reads = '/resources/volume-backups/'.$type.'/'.DATA_MODELS[$type][1];
            $browser->get("$reads/service-executions", DATA_JSON);
            $browser->get("$reads/schedules/volume-nightly/executions", DATA_JSON);
            dataPost($browser, "$reads/service-executions/download", ['uuid' => 'volume-run-0']);
            dataPost($browser, DATA_VOLUME_PAGES[$type].'/volume-nightly/run');
            dataPost($browser, DATA_BACKUPS_PART.'/schedules/part-nightly/now');
        });
    })->with(['application', 'service']);

    it('create a schedule', function (string $type, string $user, array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type, $user, $form) {
            $browser->random(['uuid', 'backup_uuid', 'redirect']);
            dataVolumes($type);
            $ids = DB::table('local_persistent_volumes')->pluck('id', 'uuid')->all() + DB::table('local_file_volumes')->pluck('id', 'uuid')->all();
            if (is_string($form['targetKey'] ?? null)) {
                $form['targetKey'] = strtr($form['targetKey'], $ids);
            }
            $browser->login($user);
            dataPost($browser, DATA_VOLUME_PAGES[$type], $form);
        });
    })->with(['application', 'service'])->with([
        'volume' => ['owner', ['targetKey' => 'volume:volume-free', 'frequency' => 'daily']], 'existing' => ['owner', ['targetKey' => 'volume:volume-shop', 'frequency' => 'daily']],
        'same' => ['owner', ['targetKey' => 'volume:volume-shop', 'frequency' => '0 3 * * *']], 'directory' => ['owner', ['targetKey' => 'directory:directory-shop', 'frequency' => '*/5 * * * *']],
        'file' => ['owner', ['targetKey' => 'directory:file-shop', 'frequency' => 'daily']], 'host' => ['owner', ['targetKey' => 'directory:host-shop', 'frequency' => 'daily']], 'other' => ['owner', ['targetKey' => 'volume:99999', 'frequency' => 'daily']],
        'cron' => ['owner', ['targetKey' => 'volume:volume-free', 'frequency' => 'x']], 'key' => ['owner', ['targetKey' => 'x:1', 'frequency' => 'daily']], 'nothing' => ['owner', []], 'lists' => ['owner', ['targetKey' => ['x'], 'frequency' => ['x']]],
        'member' => ['member', ['targetKey' => 'volume:volume-free', 'frequency' => 'daily']], 'granted' => ['granted', ['targetKey' => 'volume:volume-free', 'frequency' => 'daily']],
    ]);

    it('save the settings', function (array $form, string $user = 'owner', string $path = 'settings', string $uuid = 'volume-nightly', string $type = 'application') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $user, $path, $uuid, $type) {
            dataVolumes($type);
            $browser->login($user);
            dataPost($browser, DATA_VOLUME_PAGES[$type]."/$uuid/$path", dataVolumeForm($form));
            dataPost($browser, DATA_VOLUME_PAGES[$type]."/$uuid/$path", dataVolumeForm($form));
        });
    })->with([
        'local' => [[]], 'service' => [[], 'owner', 'settings', 'volume-nightly', 'service'], 'member' => [[], 'member'], 'granted' => [[], 'granted'], 'undecided' => [[], 'undecided'], 'message' => [['s3StoragesChanged' => true]],
        'storage' => [['saveToS3' => true, 's3StorageIds' => ['one']]], 'unusable storage' => [['saveToS3' => '1', 's3StorageIds' => ['two']]], 'storages without S3' => [['s3StorageIds' => ['two', 'x', '1a']]], 'foreign storage' => [['saveToS3' => true, 's3StorageIds' => ['three']]],
        'new storage' => [['saveToS3' => true, 's3StorageIds' => ['one'], 'disableLocalBackup' => false], 'owner', 'settings', 'volume-off'], 'grant with a new storage' => [['saveToS3' => true, 's3StorageIds' => ['one']], 'granted', 'settings', 'volume-off'],
        'grant with the storage' => [['saveToS3' => true, 's3StorageIds' => ['one']], 'granted'], 'storages of text' => [['s3StorageIds' => 'x']], 'cron' => [['frequency' => 'x']], 'errors' => [['frequency' => '', 'retentionAmountLocally' => 10001, 'retentionDaysS3' => -1, 'timeout' => 5, 'enabled' => 'maybe', 'retentionMaxStorageS3' => 'x', 'missingBackupNotificationDays' => 900]],
        'nothing' => [array_fill_keys(array_keys(dataVolumeKeys()), null)],
        'storage off' => [['saveToS3' => true, 's3StorageIds' => ['one']], 'owner', 'toggle-s3'], 'storage on' => [['s3StorageIds' => ['one']], 'owner', 'toggle-s3', 'volume-off'], 'storage on without one' => [[], 'owner', 'toggle-s3'], 'storage on with errors' => [['s3StorageIds' => ['one'], 'timeout' => 1], 'owner', 'toggle-s3'],
        'switch' => [[], 'owner', 'toggle'], 'switch of a member' => [[], 'member', 'toggle'], 'run' => [[], 'owner', 'run'], 'run of a service' => [[], 'owner', 'run', 'volume-nightly', 'service'], 'run of a member' => [[], 'member', 'run'],
        'other schedule' => [[], 'owner', 'settings', 'volume-other'],
    ]);

    it('refuse a storage that the schedule cannot use', function (string|int $refused) {
        // An intended difference: PHP leaves the storage out and reports a successful save.
        inGo(function (LaravelGoWebBrowser $browser) use ($refused) {
            dataVolumes('application');
            $stored = fn (): array => DB::table('scheduled_volume_backup_s3_storage')->orderBy('s3_storage_id')->pluck('s3_storage_id')->all();
            $before = $stored();
            $browser->login();
            $reply = dataPost($browser, DATA_VOLUME_PAGES['application'].'/volume-nightly/settings', dataVolumeForm(['saveToS3' => true, 's3StorageIds' => ['one', $refused]]));
            expect($reply->status)->toBe(422)->and($reply->body)->toContain('Select a usable S3 storage owned by your team.')->and($stored())->toBe($before);
        });
    })->with(['foreign' => 'three', 'missing' => 999, 'text' => 'x']);

    it('are deleted with their files', function (string $path, array $form, string $user = 'owner', array $rules = [], string $host = 'root', string $type = 'application', bool $running = false, array $http = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($path, $form, $user, $rules, $host, $type, $running, $http) {
            dataVolumes($type);
            DB::table('servers')->update(['user' => $host]);
            $http === [] ? DB::table('volume_backup_s3_replicas')->update(['s3_storage_id' => null]) : DB::table('volume_backup_s3_replicas')->where('s3_storage_id', '!=', DB::table('s3_storages')->where('uuid', 'one')->value('id'))->delete();
            $running || DB::table('scheduled_volume_backup_executions')->update(['stop_recovery_pending' => false]);
            $running || DB::table('scheduled_volume_backup_executions')->where('status', 'running')->update(['status' => 'failed']);
            $browser->login($user);
            DB::table('s3_storages')->update(['endpoint' => 'http://s3.example.com']);
            $browser->outside($rules, $http);
            if (is_int($form['executionId'] ?? null)) {
                $form['executionId'] = DB::table('scheduled_volume_backup_executions')->where('uuid', 'volume-run-'.$form['executionId'])->value('id');
            }
            dataPost($browser, DATA_VOLUME_PAGES[$type]."/volume-nightly/$path", ['password' => LARAVEL_GO_WEB_PASSWORD, ...$form]);
        });
    })->with([
        'schedule' => ['delete', []], 'schedule of a service' => ['delete', [], 'owner', [], 'root', 'service'], 'schedule with files' => ['delete', ['selectedActions' => ['delete_associated_backups_locally']], 'owner', [], 'deploy'],
        'schedule with copies' => ['delete', ['selectedActions' => ['delete_associated_backups_s3']], 'owner', [], 'root', 'application', false, [['match' => 'DELETE ', 'status' => 204]]], 'schedule with refused copies' => ['delete', ['selectedActions' => ['delete_associated_backups_s3']], 'owner', [], 'root', 'application', false, [['match' => 'DELETE ', 'status' => 403]]],
        'schedule with copies in a storage that is gone' => ['delete', ['selectedActions' => 'delete_associated_backups_s3']], 'failure' => ['delete', ['selectedActions' => ['delete_associated_backups_locally']], 'owner', [['match' => 'rm ', 'exit_code' => 1, 'stderr' => 'no <space>']]],
        'busy schedule' => ['delete', [], 'owner', [], 'root', 'application', true], 'schedule with a wrong password' => ['delete', ['password' => 'x']], 'schedule of a member' => ['delete', [], 'member'], 'schedule of a grant' => ['delete', [], 'granted'],
        'run' => ['executions/delete', ['executionId' => 0]], 'run of a service' => ['executions/delete', ['executionId' => 0], 'owner', [], 'deploy', 'service'], 'run without a file' => ['executions/delete', ['executionId' => 1]],
        'run with copies' => ['executions/delete', ['executionId' => 0, 'selectedActions' => ['delete_backup_s3']], 'owner', [], 'root', 'application', false, [['match' => 'DELETE ', 'status' => 204]]], 'run with copies in a storage that is gone' => ['executions/delete', ['executionId' => 0, 'selectedActions' => ['delete_backup_s3']]], 'busy run' => ['executions/delete', ['executionId' => 3], 'owner', [], 'root', 'application', true], 'recovering run' => ['executions/delete', ['executionId' => 2], 'owner', [], 'root', 'application', true],
        'run with a failure' => ['executions/delete', ['executionId' => 0], 'owner', [['match' => 'rm ', 'exit_code' => 1, 'stderr' => 'no']]], 'other run' => ['executions/delete', ['executionId' => '999999']], 'no run' => ['executions/delete', ['executionId' => 'x', 'selectedActions' => 'x']],
        'run with a wrong password' => ['executions/delete', ['executionId' => 0, 'password' => null]], 'run of a member' => ['executions/delete', ['executionId' => 0], 'member'],
    ]);

    it('clean the history and retry a recovery', function (string $user, string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type) {
            dataVolumes($type);
            $browser->login($user);
            $runs = DB::table('scheduled_volume_backup_executions')->orderBy('id')->pluck('id');
            foreach ([$runs[2], $runs[2], $runs[0], 999999, 'x', null] as $id) {
                dataPost($browser, DATA_VOLUME_PAGES[$type].'/volume-nightly/executions/retry', ['executionId' => $id]);
            }
            foreach (['failed', 'failed', 'deleted', 'deleted'] as $kind) {
                dataPost($browser, DATA_VOLUME_PAGES[$type]."/volume-nightly/executions/cleanup-$kind");
            }
        });
    })->with(['owner', 'member', 'granted'])->with(['application', 'service']);

    it('are downloaded through a link or the storage for downloads', function (string $user, string $type, ?string $size) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $size) {
            $browser->random(['downloadId']);
            dataVolumes($type);
            if ($size !== '') {
                DB::table('instance_settings')->update(['file_download_s3_storage_id' => DB::table('s3_storages')->where('uuid', 'three')->value('id')]);
            }
            DB::table('scheduled_volume_backup_executions')->update(['filename' => '/data/coolify/backups/shop.tar.gz']);
            DB::table('scheduled_database_backup_executions')->update(['filename' => '/data/coolify/backups/shop.tar.gz']);
            $browser->login($user);
            $browser->outside([['match' => 'stat -L', 'stdout' => $size ?? '', 'exit_code' => $size === null ? 1 : 0, 'optional' => true]]);
            $runs = DB::table('scheduled_volume_backup_executions')->orderBy('id')->pluck('id');
            foreach ([$runs[0], $runs[1], 999999] as $id) {
                dataPost($browser, DATA_VOLUME_PAGES[$type].'/volume-nightly/executions/download', ['executionId' => $id]);
            }
            foreach (['volume-run-0', 'part-run', 'none', null] as $uuid) {
                dataPost($browser, '/resources/volume-backups/'.$type.'/'.DATA_MODELS[$type][1].'/service-executions/download', ['uuid' => $uuid]);
            }
        });
    })->with(['owner', 'member', 'granted'])->with(['application', 'service'])->with(['', '12', '9999999999', null]);

    it('give the result of a download once', function (string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type) {
            $id = '0b0c1b1e-2f8e-4e0a-9a43-3d6c1f4d1111';
            $browser->login('owner');
            Cache::store('redis')->put("file-browser-s3-download:$id", ['user_id' => DB::table('users')->where('email', 'owner@coolify.test')->value('id'), 'status' => 'ready', 'url' => 'https://s3.example/x'], 600);
            foreach (["?id=$id", "?id=$id"] as $query) {
                $browser->get('/resources/volume-backups/'.$type.'/'.DATA_MODELS[$type][1]."/download-status$query", DATA_JSON);
            }
        });
    })->with(['application', 'service']);

    it('start from the page of a service', function (string $user, array $form, string $status = 'running') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form, $status) {
            dataVolumes('service');
            DB::table('service_databases')->update(['status' => $status]);
            $browser->login($user);
            dataPost($browser, DATA_VOLUME_PAGES['service'].'/run-now', $form);
        });
    })->with([
        'storage' => ['owner', ['type' => 'storage', 'uuid' => 'volume-nightly']], 'database' => ['owner', ['type' => 'database', 'uuid' => 'part-nightly']], 'stopped database' => ['owner', ['type' => 'database', 'uuid' => 'part-nightly'], 'exited'],
        'other storage' => ['owner', ['type' => 'storage', 'uuid' => 'volume-other']], 'other database' => ['owner', ['type' => 'database', 'uuid' => 'none']], 'wrong' => ['owner', ['type' => 'x']],
        'member' => ['member', ['type' => 'storage', 'uuid' => 'volume-nightly']], 'member with a database' => ['member', ['type' => 'database', 'uuid' => 'part-nightly']], 'granted' => ['granted', ['type' => 'database', 'uuid' => 'part-nightly']],
    ]);

    it('need a token', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            dataVolumes('service');
            $browser->login('owner');
            $browser->cookies['XSRF-TOKEN-HTTP'] = 'x';
            foreach (['', '/run-now', '/volume-nightly/settings', '/volume-nightly/delete', '/volume-nightly/executions/delete'] as $path) {
                dataPost($browser, DATA_VOLUME_PAGES['service'].$path);
            }
        });
    });
});

const DATA_BACKUPS_PART = '/resources/backups/database/part-db';

/** The keys of the form, for a dataset that has no database. */
function dataVolumeKeys(): array
{
    return array_flip(['frequency', 'enabled', 'saveToS3', 'disableLocalBackup', 'stopDuringBackup', 's3StorageIds', 'retentionAmountLocally', 'retentionDaysLocally', 'retentionMaxStorageLocally', 'retentionAmountS3', 'retentionDaysS3', 'retentionMaxStorageS3', 'timeout', 'missingBackupNotificationDays']);
}

describe('database backups of a service', function () {
    it('list the runs', function (string $user, string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type) {
            dataVolumes($type);
            $browser->login($user);
            $browser->get(DATA_BACKUPS_PART.'/executions', DATA_JSON);
        });
    })->with(['owner', 'member', 'granted', 'undecided'])->with(['application', 'service']);

    it('create a schedule', function (string $user, string $type, array $database = [], array $form = ['frequency' => 'daily']) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $database, $form) {
            $browser->random(['uuid', 'backup_uuid', 'redirect']);
            dataVolumes($type);
            $database === [] || DB::table('service_databases')->where('uuid', 'part-db')->update($database);
            DB::table('services')->update(['service_type' => 'odoo']);
            $browser->login($user);
            dataPost($browser, DATA_BACKUPS_PART.'/schedules', $form);
        });
    })->with([
        'service' => ['owner', 'service'], 'application' => ['owner', 'application'], 'member' => ['member', 'service'], 'without backups' => ['owner', 'service', ['image' => 'redis:7']], 'custom type' => ['owner', 'service', ['image' => 'x', 'custom_type' => 'mysql']],
        'removed' => ['owner', 'application', ['is_removed_from_compose' => true]], 'cron' => ['owner', 'service', [], ['frequency' => 'x']],
    ]);

    it('change a schedule', function (string $path, string $type, array $form = [], string $user = 'owner', string $status = 'running', bool $visit = true, string $image = 'postgres:16') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($path, $type, $form, $user, $status, $visit, $image) {
            $browser->random(DATA_CLOCK);
            dataVolumes($type);
            DB::table('service_databases')->update(['status' => $status, 'image' => $image]);
            dataInOrder();
            $browser->login($user);
            $path = DATA_BACKUPS_PART."/schedules/part-nightly/$path";
            $visit ? dataSchedulePost($browser, $path, dataForm($form), DATA_VOLUME_PAGES[$type].'?backup_uuid=part-nightly') : dataPost($browser, $path, ['password' => LARAVEL_GO_WEB_PASSWORD, ...$form]);
        });
    })->with([
        'save' => ['save', 'service'], 'save of an application' => ['save', 'application'], 'save with an error' => ['save', 'service', ['save_s3' => true]], 'save of a member' => ['save', 'service', [], 'member'], 'save of a grant' => ['save', 'application', [], 'granted'],
        'cassandra' => ['save', 'service', [], 'owner', 'running', true, 'cassandra:5'], 'mongo' => ['save', 'service', [], 'owner', 'running', true, 'mongo:7'], 'switch' => ['toggle', 'service'], 'storage' => ['toggle-s3', 'application', ['save_s3' => true, 's3_storage_ids' => ['one']]], 'storage without one' => ['toggle-s3', 'application'],
        'now' => ['now', 'service'], 'now of an application' => ['now', 'application'], 'now when stopped' => ['now', 'service', [], 'owner', 'exited'], 'now of a row' => ['now', 'service', [], 'owner', 'running', false],
        'delete' => ['delete', 'service', [], 'owner', 'running', false], 'delete of an application' => ['delete', 'application', ['selectedActions' => ['delete_associated_backups_locally']], 'owner', 'running', false], 'delete of a member' => ['delete', 'service', [], 'member', 'running', false],
    ]);

    it('change the type of the database', function (string $user, mixed $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type) {
            dataVolumes('service');
            $browser->login($user);
            dataPost($browser, DATA_BACKUPS_PART.'/custom-type', ['custom_type' => $type]);
        });
    })->with([['owner', 'mysql'], ['owner', 'x'], ['member', 'mysql'], ['granted', 'mongodb']]);

    it('delete, clean and download runs', function (string $user, string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type) {
            dataVolumes($type);
            $browser->login($user);
            dataPost($browser, DATA_BACKUPS_PART.'/executions/download', ['executionUuid' => 'part-run']);
            dataPost($browser, DATA_BACKUPS_PART.'/executions/delete', ['executionUuid' => 'part-run', 'password' => LARAVEL_GO_WEB_PASSWORD]);
            dataPost($browser, DATA_BACKUPS_PART.'/executions/cleanup-failed');
            dataPost($browser, DATA_BACKUPS_PART.'/executions/cleanup-deleted');
        });
    })->with(['owner', 'member'])->with(['application', 'service']);
});
