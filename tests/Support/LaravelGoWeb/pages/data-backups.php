<?php

use App\Models\StandalonePostgresql;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

const DATA_BACKUPS = '/resources/backups/database/postgres-shop';
const DATA_BACKUP_PAGE = '/project/project-shop/environment/env-staging/database/postgres-shop/backups';
const DATA_SCHEDULE = DATA_BACKUPS.'/schedules/schedule-nightly';

/** Two schedules with runs of every state, copies in storages, and a schedule of another database. */
function dataSchedules(): void
{
    dataRunning();
    DB::table('server_settings')->update(['server_timezone' => 'Europe/Budapest']);
    [$one, $two, $foreign] = [dataStorage('one', ['name' => 'b <one>']), dataStorage('two', ['name' => 'A two', 'is_usable' => false, 'type' => 'sftp']), dataStorage('three', ['team_id' => 0])];
    dataDatabaseBackup(['size' => '1536', 'message' => "dump of text with password=secret-value\n", 'created_at' => '2026-02-01 10:00:00', 'finished_at' => '2026-02-01 10:01:30'],
        ['save_s3' => true, 's3_storage_id' => $two, 'frequency' => '0 3 * * *', 'timeout' => 3600, 'database_backup_retention_max_storage_s3' => 1.5], [$one, $foreign]);
    $first = DB::table('scheduled_database_backups')->where('uuid', 'schedule-nightly')->value('id');
    foreach ([$one, $two] as $storage) {
        DB::table('scheduled_database_backup_s3_storage')->insert(['scheduled_database_backup_id' => $first, 's3_storage_id' => $storage, ...DATA_STAMPS]);
    }
    $second = DB::table('scheduled_database_backups')->insertGetId(['uuid' => 'schedule-off', 'enabled' => false, 'frequency' => 'weekly', 'database_type' => StandalonePostgresql::class, 'database_id' => dataId('database'), 'team_id' => dataTeam(), 'databases_to_backup' => 'a,b', ...DATA_STAMPS]);
    DB::table('scheduled_database_backups')->insert(['uuid' => 'schedule-other', 'enabled' => true, 'frequency' => 'weekly', 'database_type' => StandalonePostgresql::class, 'database_id' => 999, 'team_id' => dataTeam(), ...DATA_STAMPS]);
    foreach ([['failed', null, null, false], ['running', '20', 'two.dmp', false], ['success', null, 'three.dmp', true], ['success', '0', ' ', false]] as $i => [$status, $size, $file, $gone]) {
        DB::table('scheduled_database_backup_executions')->insert(['uuid' => "run-$i", 'status' => $status, 'size' => $size, 'filename' => $file, 'local_storage_deleted' => $gone, 'message' => $i === 0 ? 'failed <b>' : null,
            'scheduled_database_backup_id' => $second, 'created_at' => "2026-01-0$i 23:00:00" === '2026-01-00 23:00:00' ? '2025-12-31 23:00:00' : "2026-01-0$i 23:00:00", 'updated_at' => '2026-01-09 01:00:00']);
    }
    dataInOrder();
}

/** The form of the schedule dialog. */
function dataForm(array $changes = []): array
{
    return [...['enabled' => true, 'frequency' => 'daily', 'database_backup_retention_amount_locally' => 7, 'database_backup_retention_days_locally' => 0, 'database_backup_retention_max_storage_locally' => 0.5,
        'database_backup_retention_amount_s3' => 7, 'database_backup_retention_days_s3' => 0, 'database_backup_retention_max_storage_s3' => 0, 'save_s3' => false, 'disable_local_backup' => true,
        's3_storage_ids' => [], 'databases_to_backup' => 'shop,blog', 'dump_all' => false, 'timeout' => 600, 'missing_backup_notification_days' => 2], ...$changes];
}

/** Sends the form of the dialog as an Inertia visit. */
function dataSchedulePost(LaravelGoWebBrowser $browser, string $path, array $form = [], string $referer = DATA_BACKUP_PAGE.'?schedule=schedule-nightly'): LaravelGoWebReply
{
    return $browser->post($path, $form, ['X-Inertia' => 'true', 'X-Requested-With' => 'XMLHttpRequest', 'Content-Type' => 'application/json', 'Accept' => 'text/html, application/xhtml+xml',
        'X-Inertia-Version' => hash_file('xxh128', getenv('LARAVEL_GO_WEB_DIR').'/public/build/manifest.json'), 'Referer' => 'http://'.LaravelGoWebLab::HOST.$referer]);
}

describe('database backups', function () {
    it('have the same page for each access', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $browser->random(['runningFor']);
            dataSchedules();
            if ($user !== 'guest') {
                $browser->login($user);
            }
            foreach (['', '?schedule=schedule-nightly', '?schedule=schedule-off', '?schedule=schedule-other', '?schedule[]=x'] as $query) {
                $browser->visit(DATA_BACKUP_PAGE.$query);
            }
            $browser->visit(str_replace('env-staging', 'env-production', DATA_BACKUP_PAGE));
            $browser->visit(str_replace('env-staging', 'env-none', DATA_BACKUP_PAGE));
            $browser->visit(str_replace('project-shop', 'project-none', DATA_BACKUP_PAGE));
            $browser->visit(str_replace('postgres-shop', 'none', DATA_BACKUP_PAGE));
        });
    })->with(['guest', 'root', 'owner', 'member', 'granted', 'undecided']);

    it('list the runs in pages', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $browser->random(['runningFor']);
            dataSchedules();
            if ($user !== 'guest') {
                $browser->login($user);
            }
            foreach (['', '?perPage=2&page=2', '?perPage=2&page=9', '?perPage=-1', '?perPage=500&sort=size_asc', '?sort=size_desc', '?sort=schedule_asc', '?sort=schedule_desc', '?sort=status_asc', '?sort=status_desc', '?sort=started_asc', '?sort=x&page=x&perPage=0'] as $query) {
                $browser->get(DATA_BACKUPS.'/executions'.$query, DATA_JSON);
            }
            $browser->get('/resources/backups/database/none/executions', DATA_JSON);
        });
    })->with(['guest', 'owner', 'member', 'granted', 'undecided']);

    it('follow the team of the database', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->random(['runningFor']);
            dataSchedules();
            // PHP lists the teams of a user in the order of the rows.
            $owner = DB::table('users')->where('email', 'owner@coolify.test')->value('id');
            $teams = DB::table('team_user')->where('user_id', $owner)->where('team_id', '!=', 0)->orderBy('team_id')->get()->map(fn (object $row): array => Arr::except((array) $row, 'id'))->all();
            DB::table('team_user')->where('user_id', $owner)->delete();
            DB::table('team_user')->insert(['team_id' => 0, 'user_id' => $owner, 'role' => 'member']);
            DB::table('team_user')->insert($teams);
            $browser->login('owner');
            DB::table('projects')->where('uuid', 'project-shop')->update(['team_id' => 0]);
            $browser->get(DATA_BACKUPS.'/executions', DATA_JSON);
            dataPost($browser, DATA_SCHEDULE.'/now');
            dataSchedulePost($browser, DATA_SCHEDULE.'/toggle');
        });
    });

    it('create a schedule', function (string $user, mixed $frequency) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $frequency) {
            $browser->random(['uuid', 'backup_uuid', 'redirect']);
            $browser->login($user);
            dataPost($browser, DATA_BACKUPS.'/schedules', ['frequency' => $frequency]);
        });
    })->with([['owner', 'daily'], ['owner', '*/5 * * * *'], ['owner', 'sometimes'], ['owner', ' '], ['owner', null], ['owner', ['daily']], ['member', 'daily'], ['granted', 'daily'], ['undecided', 'daily']]);

    it('save the dialog', function (array $form, string $user = 'owner', string $path = '/save') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $user, $path) {
            $browser->random(['runningFor']);
            dataSchedules();
            // PHP lists the schedules without an order, so a second one can change its place after an update.
            DB::table('scheduled_database_backups')->where('uuid', 'schedule-off')->update(['database_id' => 999]);
            $ids = DB::table('s3_storages')->pluck('id', 'uuid');
            foreach ($form['s3_storage_ids'] ?? [] as $i => $id) {
                $form['s3_storage_ids'][$i] = is_string($id) ? $ids[$id] ?? $id : $id;
            }
            $browser->login($user);
            dataSchedulePost($browser, DATA_SCHEDULE.$path, dataForm($form));
            dataSchedulePost($browser, DATA_SCHEDULE.$path, dataForm($form), '/projects?a=1');
        });
    })->with([
        'local' => [[]], 'member' => [[], 'member'], 'granted' => [[], 'granted'], 'undecided' => [[], 'undecided'],
        'storage' => [['save_s3' => true, 's3_storage_ids' => ['one']]], 'text' => [['save_s3' => 'yes', 's3_storage_ids' => ['two'], 'enabled' => '0', 'timeout' => '900']], 'storages of text' => [['s3_storage_ids' => ['two', 'x', '1a', ['one']]]],
        'no storage' => [['save_s3' => true]], 'foreign storage' => [['save_s3' => true, 's3_storage_ids' => ['three']]], 'grant with a storage' => [['save_s3' => true, 's3_storage_ids' => ['one']], 'granted'],
        'cron' => [['frequency' => 'sometimes']], 'no cron' => [['frequency' => '']], 'cron list' => [['frequency' => ['daily']]], 'names' => [['databases_to_backup' => 'a;id']], 'no names' => [['databases_to_backup' => null]],
        'one error' => [['timeout' => 5]], 'two errors' => [['timeout' => 5, 'enabled' => 'maybe']], 'errors' => [['timeout' => 'x', 'enabled' => 'maybe', 'missing_backup_notification_days' => 900, 'database_backup_retention_max_storage_s3' => -1]],
        'nothing' => [array_fill_keys(array_keys(dataForm()), null)],
        'storage off' => [['save_s3' => true, 's3_storage_ids' => ['one']], 'owner', '/toggle-s3'], 'storage on' => [['s3_storage_ids' => ['two']], 'owner', '/toggle-s3'], 'storage on without one' => [[], 'owner', '/toggle-s3'],
        'switch' => [[], 'owner', '/toggle'], 'switch of a member' => [[], 'member', '/toggle'], 'switch with a grant' => [[], 'granted', '/toggle'],
        'other schedule' => [[], 'owner', '/../schedule-other/save'],
    ]);

    it('refuse a storage that the schedule cannot use', function (string|int $refused) {
        // An intended difference: PHP leaves the storage out and reports a successful save.
        inGo(function (LaravelGoWebBrowser $browser) use ($refused) {
            dataSchedules();
            $ids = DB::table('s3_storages')->pluck('id', 'uuid');
            $stored = fn (): array => [DB::table('scheduled_database_backups')->where('uuid', 'schedule-nightly')->value('frequency'), DB::table('scheduled_database_backup_s3_storage')->orderBy('s3_storage_id')->pluck('s3_storage_id')->all()];
            $before = $stored();
            $browser->login();
            $form = dataForm(['save_s3' => true, 's3_storage_ids' => [$ids['one'], $ids[$refused] ?? $refused]]);
            $page = dataSchedulePost($browser, DATA_SCHEDULE.'/save', $form)->page();
            expect($page->props->errors->s3_storage_ids)->toBe('Select a usable S3 storage owned by your team.')->and($stored())->toBe($before);

            // A selected storage stays, also when it is not usable now. Without S3 the form can be saved.
            dataSchedulePost($browser, DATA_SCHEDULE.'/save', ['s3_storage_ids' => [$ids['one'], $ids['two']]] + $form);
            expect($stored())->toBe(['daily', $before[1]]);
            dataSchedulePost($browser, DATA_SCHEDULE.'/save', ['save_s3' => false, 'frequency' => 'weekly'] + $form);
            expect($stored())->toBe(['weekly', [$ids['one']]]);
        });
    })->with(['foreign' => 'three', 'missing' => 999, 'text' => 'x']);

    it('start now', function (string $user, string $status, bool $visit) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $status, $visit) {
            $browser->random(['runningFor']);
            dataSchedules();
            DB::table('standalone_postgresqls')->where('uuid', 'postgres-shop')->update(['status' => $status]);
            $browser->login($user);
            $visit ? dataSchedulePost($browser, DATA_SCHEDULE.'/now') : dataPost($browser, DATA_SCHEDULE.'/now');
        });
    })->with(['owner', 'member', 'granted'])->with(['running:healthy', 'exited'])->with([true, false]);

    it('are deleted with their files', function (array $form, string $user = 'owner', array $rules = [], string $host = 'root', array $http = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $user, $rules, $host, $http) {
            dataSchedules();
            DB::table('servers')->update(['user' => $host]);
            $browser->login($user);
            DB::table('s3_storages')->update(['endpoint' => 'http://s3.example.com']);
            $browser->outside($rules, $http);
            dataPost($browser, DATA_BACKUPS.'/executions/delete', ['executionUuid' => 'execution-1', 'password' => LARAVEL_GO_WEB_PASSWORD, ...$form]);
            dataPost($browser, DATA_SCHEDULE.'/delete', ['password' => LARAVEL_GO_WEB_PASSWORD, ...$form]);
        });
    })->with([
        'records' => [[]], 'local files' => [['selectedActions' => ['delete_associated_backups_locally']]], 'non-root' => [['selectedActions' => ['delete_associated_backups_locally']], 'owner', [], 'deploy'],
        'copies' => [['selectedActions' => ['delete_backup_s3', 'delete_associated_backups_s3']], 'owner', [], 'root', [['match' => 'DELETE ', 'status' => 204]]], 'refused copies' => [['selectedActions' => ['delete_backup_s3', 'delete_associated_backups_s3']], 'owner', [], 'root', [['match' => 'DELETE ', 'status' => 403]]],
        'wrong password' => [['password' => 'x']], 'no password' => [['password' => null]], 'text' => [['selectedActions' => 'x']], 'failure' => [['selectedActions' => ['delete_associated_backups_locally']], 'owner', [['match' => 'rm ', 'exit_code' => 1, 'stderr' => 'no <space>']]],
        'member' => [[], 'member'], 'granted' => [[], 'granted'], 'undecided' => [[], 'undecided'], 'other run' => [['executionUuid' => 'none']], 'no run' => [['executionUuid' => null]],
    ]);

    it('are deleted on a server that is gone', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            dataSchedules();
            $browser->login('owner');
            DB::table('servers')->update(['deleted_at' => '2026-01-01']);
            dataPost($browser, DATA_BACKUPS.'/executions/delete', ['executionUuid' => 'execution-1', 'password' => LARAVEL_GO_WEB_PASSWORD]);
            dataPost($browser, DATA_SCHEDULE.'/delete', ['password' => LARAVEL_GO_WEB_PASSWORD, 'selectedActions' => ['delete_associated_backups_locally']]);
        });
    });

    it('clean the history', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $browser->random(['runningFor']);
            dataSchedules();
            $browser->login($user);
            foreach (['failed', 'deleted', 'deleted'] as $kind) {
                dataPost($browser, DATA_BACKUPS."/executions/cleanup-$kind");
            }
        });
    })->with(['owner', 'member', 'granted', 'undecided']);

    it('are downloaded through a link or the storage for downloads', function (string $user, ?string $size, bool $storage) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $size, $storage) {
            $browser->random(['downloadId']);
            dataSchedules();
            if ($storage) {
                DB::table('instance_settings')->update(['file_download_s3_storage_id' => DB::table('s3_storages')->where('uuid', 'three')->value('id')]);
            }
            DB::table('scheduled_database_backup_executions')->where('uuid', 'execution-1')->update(['filename' => '/data/backups/shop.dmp']);
            $browser->login($user);
            $browser->outside([['match' => 'stat -L', 'stdout' => $size ?? '', 'exit_code' => $size === null ? 1 : 0, 'optional' => true]]);
            foreach (['execution-1', 'run-2', 'none'] as $uuid) {
                dataPost($browser, DATA_BACKUPS.'/executions/download', ['executionUuid' => $uuid]);
            }
        });
    })->with(['owner', 'member', 'granted'])->with(['12', 'x', '9999999999', null])->with([true, false]);

    it('give the result of a download once', function (array $result) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($result) {
            dataSchedules();
            $id = '0b0c1b1e-2f8e-4e0a-9a43-3d6c1f4d1111';
            $user = DB::table('users')->where('email', 'owner@coolify.test')->value('id');
            $browser->login('owner');
            Cache::store('redis')->put("file-browser-s3-download:$id", ['user_id' => ($result['foreign'] ?? false) ? 0 : $user, ...$result], 600);
            foreach (["?id=$id", "?id=$id", '?id=x', ''] as $query) {
                $browser->get(DATA_BACKUPS."/executions/download-status$query", DATA_JSON);
            }
        });
    })->with(['ready' => [['status' => 'ready', 'url' => 'https://s3.example/x']], 'failed' => [['status' => 'failed', 'message' => 'No <space>']], 'other user' => [['status' => 'ready', 'url' => 'x', 'foreign' => true]]]);

    it('need a token', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            dataSchedules();
            $browser->login('owner');
            $browser->cookies['XSRF-TOKEN-HTTP'] = 'x';
            foreach (['/schedules/schedule-nightly/toggle', '/schedules/schedule-nightly/delete', '/executions/delete', '/executions/cleanup-failed'] as $path) {
                dataPost($browser, DATA_BACKUPS.$path);
            }
        });
    });
});
