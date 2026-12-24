<?php

use App\Models\Application;
use App\Models\ImageScan;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneMongodb;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\StandaloneSqlite;
use App\Services\ImageScan\SecurityStatus;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

/** @param  list<array<string, mixed>>  $runs */
function backupSchedule(string $class, int|string $of, array $attributes = [], array $runs = []): void
{
    $id = DB::table('scheduled_database_backups')->insertGetId(['uuid' => 'schedule-'.(DB::table('scheduled_database_backups')->max('id') + 1), 'team_id' => 1, 'database_type' => $class, 'database_id' => $of,
        'enabled' => true, 'save_s3' => true, 'frequency' => 'daily', 'created_at' => '2026-01-01', 'updated_at' => fixtureNow(), ...$attributes]);
    foreach ($runs as $i => $run) {
        DB::table('scheduled_database_backup_executions')->insert(['uuid' => "run-$id-$i", 'scheduled_database_backup_id' => $id, 'status' => 'success', 'database_name' => 'shop', 'created_at' => fixtureNow()->subHours(1), 'updated_at' => fixtureNow(), ...$run]);
    }
}

/** Databases in every backup state, with storages that have a schedule. */
function backUpShop(): void
{
    $place = stockShop();
    $postgres = StandalonePostgresql::where('uuid', 'postgres-shop')->value('id');
    backupSchedule(StandalonePostgresql::class, $postgres, [], [['s3_uploaded' => true], ['database_name' => 'old', 'status' => 'failed', 'created_at' => fixtureNow()->subDays(3)]]);
    $rows = [
        'failing' => [['frequency' => 'hourly', 'databases_to_backup' => 'shop,crm'], [['s3_uploaded' => true], ['database_name' => 'crm', 'status' => 'failed', 'created_at' => fixtureNow()->subHours(2)]]],
        'stale' => [['frequency' => '0 * * * *'], [['created_at' => fixtureNow()->subDays(4)]]],
        'stale by days' => [['missing_backup_notification_days' => 2, 'frequency' => 'yearly'], [['created_at' => fixtureNow()->subDays(3)]]],
        'upload failed' => [[], [['s3_uploaded' => false]]],
        'off' => [['enabled' => false], []],
        'local' => [['save_s3' => false], [['created_at' => fixtureNow()->subMinutes(5)]]],
        'new' => [['created_at' => fixtureNow()], [['status' => 'running', 'created_at' => fixtureNow()]]],
        'bad schedule' => [['frequency' => 'sometimes', 'dump_all' => true], [['database_name' => 'all'], ['status' => 'running', 'database_name' => 'all']]],
        'Weekly 10' => [['frequency' => 'weekly', 'databases_to_backup' => ' shop , 0,'], [['s3_uploaded' => true]]],
    ];
    foreach ($rows as $name => [$attributes, $runs]) {
        $id = StandalonePostgresql::create(['uuid' => 'pg-'.str($name)->slug(), 'name' => $name, 'postgres_password' => 'x', 'status' => 'exited', ...$place])->id;
        backupSchedule(StandalonePostgresql::class, $id, $attributes, $runs);
    }
    $mongo = StandaloneMongodb::create(['uuid' => 'mongo-1', 'name' => 'mongo', 'mongo_initdb_root_password' => 'x', ...$place])->id;
    backupSchedule(StandaloneMongodb::class, $mongo, ['databases_to_backup' => 'a:x,y|*|b'], [['database_name' => 'a'], ['database_name' => 'all'], ['database_name' => 'b', 'status' => 'failed']]);
    backupSchedule(StandaloneMongodb::class, $mongo, ['save_s3' => false], [['database_name' => 'all']]);
    $sqlite = StandaloneSqlite::forceCreate(['uuid' => 'sqlite-1', 'name' => 'lite', 'image' => 'x', 'sqlite_databases' => 'one.db,two.db', ...$place])->id;
    backupSchedule(StandaloneSqlite::class, $sqlite, [], [['database_name' => 'one.db']]);
    $service = Service::where('uuid', 'more-service-plausible')->value('id');
    foreach ([['db', 'postgres:16', null, null], ['clicks', 'clickhouse/clickhouse-server:24', null, null], ['named', 'mysql:8', 'My <SQL>', null], ['custom', 'ghcr.io/x/y', null, 'postgresql'], ['odd', 'library/mysql-server:8', null, null], ['supa', 'supabase/postgres:15', null, null]] as [$name, $image, $human, $type]) {
        $id = ServiceDatabase::forceCreate(['uuid' => "sd-$name", 'name' => $name, 'image' => $image, 'human_name' => $human, 'custom_type' => $type, 'service_id' => $service])->id;
        if ($name === 'db') {
            backupSchedule(ServiceDatabase::class, $id, [], [['database_name' => 'plausible', 's3_uploaded' => true]]);
        }
    }
    $part = ServiceApplication::forceCreate(['uuid' => 'sa-1', 'name' => 'web', 'image' => 'x', 'service_id' => $service])->id;
    $volumes = [[LocalPersistentVolume::class, Application::class, Application::where('uuid', 'app-shop')->value('id')], [LocalPersistentVolume::class, ServiceApplication::class, $part],
        [LocalFileVolume::class, StandaloneRedis::class, StandaloneRedis::where('uuid', 'more-redis')->value('id')], [LocalPersistentVolume::class, Application::class, 9999]];
    foreach ($volumes as $i => [$class, $owner, $of]) {
        $volume = $class === LocalFileVolume::class
            ? DB::table('local_file_volumes')->insertGetId(['uuid' => "file-$i", 'fs_path' => '/data/<dir>', 'fs_path_hash' => hash('sha256', '/data/<dir>'), 'mount_path' => '/data', 'is_directory' => true, 'resource_type' => $owner, 'resource_id' => $of])
            : DB::table('local_persistent_volumes')->insertGetId(['uuid' => "volume-$i", 'name' => "volume-$i", 'mount_path' => '/data', 'resource_type' => $owner, 'resource_id' => $of]);
        $id = DB::table('scheduled_volume_backups')->insertGetId(['uuid' => "vs-$i", 'team_id' => 1, 'backupable_type' => $class, 'backupable_id' => $volume, 'frequency' => 'daily', 'save_s3' => $i === 0, 'created_at' => '2026-01-01', 'updated_at' => fixtureNow()]);
        if ($i < 2) {
            DB::table('scheduled_volume_backup_executions')->insert(['uuid' => "ve-$i", 'scheduled_volume_backup_id' => $id, 'status' => $i ? 'failed' : 'success', 's3_uploaded' => true, 'created_at' => fixtureNow()->subHours(1), 'updated_at' => fixtureNow()]);
        }
    }
}

/** Servers in every state, with patch checks, host scans, tokens and stored usage. */
function troubleFleet(): void
{
    $template = Server::where('name', 'Node 10')->first();
    $states = [
        'fine' => [[], []],
        'off' => [['force_disabled' => true], []],
        'gone' => [['is_reachable' => false], []],
        'dead' => [['is_reachable' => false, 'is_usable' => false], []],
        'raw' => [['is_usable' => false], []],
        'empty ip' => [[], ['ip' => '1.2.3.4']],
        'moved' => [[], ['server_metadata' => '{"transfer":{"status":"transferred"}}']],
        'traefik' => [[], ['proxy' => '{"type":"TRAEFIK","status":"running"}', 'detected_traefik_version' => 'v3.1.0', 'traefik_outdated_info' => '{"current":"3.1.0","type":"patch_update"}']],
        'stopped proxy' => [[], ['proxy' => '{"type":"CADDY","status":"exited"}']],
        'patched 2' => [['patch_checked_at' => fixtureNow()->subDays(8), 'patch_check_result' => '{"total_updates":3,"security_updates":0,"reboot_required":true}', 'is_auto_security_updates_enabled' => true, 'is_image_scan_enabled' => true], []],
        'patched 10' => [['patch_checked_at' => fixtureNow()->subHour(), 'patch_check_result' => '{"total_updates":3,"security_updates":1}', 'ssh_host_key_pending' => 'ssh-ed25519 AAAA'], []],
        'check failed' => [['patch_checked_at' => fixtureNow()->subHour(), 'patch_check_error' => str_repeat('No route ', 40), 'is_ssh_host_key_check_disabled' => true], []],
    ];
    foreach ($states as $name => [$settings, $columns]) {
        $server = Server::factory()->create(['uuid' => 'fleet-'.str($name)->slug(), 'name' => $name, 'ip' => '10.0.0.'.(20 + strlen($name)), 'description' => strrev($name), 'team_id' => $template->team_id, 'private_key_id' => $template->private_key_id]);
        DB::table('server_settings')->where('server_id', $server->id)->update(['is_reachable' => true, 'is_usable' => true, 'is_metrics_enabled' => strlen($name) % 2 === 0, 'server_role' => 'both', ...$settings]);
        DB::table('servers')->where('id', $server->id)->update(['sentinel_updated_at' => fixtureNow()->subSeconds(strlen($name) > 5 ? 10 : 9999), ...$columns]);
    }
    $id = fn (string $name): int => DB::table('servers')->where('name', $name)->value('id');
    DB::table('server_host_scans')->insert(['server_id' => $id('fine'), 'scanned_at' => fixtureNow()->subDays(2), 'summary' => '{"running_kernel":"6.8.0-50-generic"}', 'findings' => json_encode(array_map(
        fn (array $finding): array => ['id' => $finding[0], 'package' => $finding[1], 'version' => '1.0', 'severity' => $finding[2], 'fixedIn' => $finding[3], 'type' => 'deb', 'aliases' => []],
        [['CVE-1', 'openssl', 'critical', '1.1'], ['CVE-2', 'linux-modules-6.8.0-39-generic', 'critical', '2'], ['CVE-3', 'curl', 'high', '2'], ['CVE-4', 'curl', 'high', '2'], ['CVE-5', 'bash', 'high', null], ['CVE-6', 'bash', 'low', '2']],
    ))]);
    $usage = function (string $kind, string $name, array $values, int $age = 70) use ($id): void {
        Cache::store('redis')->put("server-usage-$kind:".$id($name), json_encode([...$values, 'at' => fixtureNow()->getTimestamp() - $age]), 86400);
    };
    $summary = ['online' => true, 'cpu' => 5.5, 'memUsed' => 3_000_000_000, 'memTotal' => 4_000_000_000, 'diskUsed' => 1, 'diskTotal' => 2, 'diskPercent' => 96.4, 'load1' => 1.0, 'load15' => 4.257, 'netRx' => 1.0, 'netTx' => 2.0];
    $usage('summary', 'patched 10', ['summary' => $summary]);
    $usage('host', 'patched 10', ['summary' => ['windowSeconds' => 3600, 'cpuCount' => 4, 'cpuAvg' => 91.6, 'cpuMax' => 99.5, 'memAvg' => 95.0, 'memMax' => null]]);
    $usage('summary', 'fine', ['summary' => [...$summary, 'diskPercent' => null, 'load15' => null, 'memTotal' => 0]]);
    $usage('disk', 'fine', ['percent' => 81.0], 75);
    $usage('disk', 'traefik', ['percent' => 99.0], 5000);
    $usage('summary', 'check failed', ['summary' => $summary], 7200);
    DB::table('service_databases')->where('name', 'db')->update(['is_public' => true, 'public_port' => 5433]);
    DB::table('standalone_redis')->where('uuid', 'more-redis')->update(['is_public' => true]);
    foreach ([['root', '["root"]', null, 1], ['old', '["root"]', fixtureNow()->subDay(), 1], ['endless', '["read"]', null, 2], ['short', '["read"]', fixtureNow()->addDay(), 1], ['root soon', '["root"]', fixtureNow()->addDay(), 1], ['orphan', '["*"]', null, 99]] as $i => [$name, $abilities, $expires, $user]) {
        DB::table('personal_access_tokens')->insert(['name' => $name, 'token' => hash('sha256', $name), 'abilities' => $abilities, 'expires_at' => $expires, 'tokenable_type' => 'App\Models\User', 'tokenable_id' => $user, 'team_id' => 1, 'paused_at' => $i % 2 ? null : fixtureNow()]);
    }
}

describe('dashboard', function () {
    it('has the same props for each access', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            backUpShop();
            deployShop();
            troubleFleet();
            $id = $browser->lab->ids['users'][$user];
            foreach ([[Server::class, 'servers', 'fleet-fine', 2], [Application::class, 'applications', 'app-shop', 3], [Service::class, 'services', 'service-shop', 1], [StandaloneRedis::class, 'standalone_redis', 'more-redis', 1],
                [Server::class, 'servers', Server::where('name', 'Foreign')->value('uuid'), 0]] as [$class, $table, $uuid, $position]) {
                DB::table('stars')->insert(['user_id' => $id, 'starrable_type' => $class, 'starrable_id' => DB::table($table)->where('uuid', $uuid)->value('id'), 'position' => $position]);
            }
            foreach (['garage' => 1, 'bakery' => 2] as $team => $days) {
                DB::table('team_invitations')->insert(['uuid' => "invite-$team", 'team_id' => $browser->lab->ids['teams'][$team], 'email' => DB::table('users')->where('id', $id)->value('email'), 'role' => 'admin', 'link' => 'x', 'created_at' => fixtureNow()->subDays($days)]);
            }
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->visit('/');
            $browser->visit('/', ['X-Inertia-Partial-Component' => 'Dashboard/Index', 'X-Inertia-Partial-Data' => 'deployments']);
            $browser->visit('/?view=grid');
            $browser->visit('/dashboard/canvas');
            $browser->visit('/');
        });
    })->with(['owner', 'member', 'granted', 'root']);

    it('is empty for a new team', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            foreach (['applications', 'services', 'standalone_postgresqls', 'application_deployment_queues'] as $table) {
                DB::table($table)->update(['created_at' => fixtureNow()]);
            }
            $browser->login();
            $browser->visit('/');
        });
    });

    it('shows the error of a failed project', function (string $user, array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form) {
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->post('/projects', $form, ['X-Inertia' => 'true', 'Referer' => 'http://coolify.test/?ui=svelte']);
        });
    })->with([['owner', ['name' => '']], ['member', ['name' => 'New']]]);

    it('changes the stars of the user only', function (string $method, string $path, mixed $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($method, $path, $form) {
            foreach ([1, 1, 1, 2] as $i => $user) {
                DB::table('stars')->insert(['user_id' => $user, 'starrable_type' => Service::class, 'starrable_id' => $i + 1, 'position' => $i, 'updated_at' => '2026-01-01']);
            }
            $browser->login();
            $browser->visit('/projects');
            $browser->send($method, $path, $form, ['X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP']), 'Accept' => 'application/json', 'Content-Type' => 'application/json']);
            expect(DB::table('stars')->orderBy('id')->get()->all())->toBeArray();
        });
    })->with([
        ['DELETE', '/dashboard/stars/2', []], ['DELETE', '/dashboard/stars/4', []],
        ['POST', '/dashboard/stars/order', ['starIds' => [3, 1, 4, '2']]], ['POST', '/dashboard/stars/order', ['starIds' => []]], ['POST', '/dashboard/stars/order', []],
        ['POST', '/dashboard/stars/order', ['starIds' => 'x']], ['POST', '/dashboard/stars/order', ['starIds' => [1, 'x', 'y']]], ['POST', '/dashboard/stars/order', ['starIds' => range(1, 1001)]],
    ]);
});

describe('backups page', function () {
    it('has the same rows', function (string $user, string $query) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $query) {
            backUpShop();
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->visit("/dashboard/backups$query");
            $browser->get("/dashboard/backups/data$query", ['Accept' => 'application/json']);
        });
    })->with([
        ['owner', ''], ['member', '?perPage=10&page=2'], ['granted', ''], ['root', ''], ['owner', '?statuses[]=failing&statuses[]=x&statuses[]=not_covered'], ['owner', '?search=+PLAUSIBLE+&page=9'],
        ['owner', '?projects[]=project-shop&servers[]=nothing&perPage=0'], ['owner', '?statuses=failing&search[]=x&page=-1&perPage=999'], ['owner', '?search=volume'],
    ]);
});

describe('security page', function () {
    it('has the same findings', function (string $user, string $query) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $query) {
            backUpShop();
            troubleFleet();
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->visit("/dashboard/security$query");
            $browser->get("/dashboard/security/data$query", ['Accept' => 'application/json']);
        });
    })->with([
        ['owner', '?perPage=100'], ['owner', ''], ['member', ''], ['granted', ''], ['root', ''], ['owner', '?severities[]=critical&severities[]=medium&categories[]=server&categories[]=x'], ['owner', '?search=API&page=2'],
    ]);
});

describe('usage page', function () {
    it('has the same rows', function (string $user, string $query) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $query) {
            troubleFleet();
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->visit("/dashboard/usage$query");
        });
    })->with([['owner', '?search=+x&statuses[]=healthy&statuses[]=y'], ['member', ''], ['granted', ''], ['root', '']]);

    it('reads the usage of the servers now', function (string $answer) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($answer) {
            $browser->groupServers = true;
            troubleFleet();
            serverOpsKey();
            DB::table('server_settings')->update(['sentinel_token' => encrypt('fleet-token', false)]);
            $browser->login();
            $browser->visit('/projects');
            $browser->outside(ssh: [['match' => 'coolify-sentinel', 'stdout' => $answer]]);
            $browser->get('/dashboard/usage/live', ['Accept' => 'application/json']);
        });
    })->with([
        'values' => [implode("\x1e", ['{"cpu":{"percent":12.5},"memory":{"used":100,"total":300},"disk":[{"mount":"/","used":1,"total":2,"usedPercent":85.55}],"load":{"load1":0.1,"load15":1234.567},"network":{"rxBytesPerSec":1,"txBytesPerSec":2}}',
            '[{"time":1766500000000,"percent":95.2},{"time":1766500010000,"percent":96},{"time":1766500070000,"percent":99.9}]', '[{"time":1766500000000,"usedPercent":10}]'])],
        'errors' => ["{\"error\":\"x\"}\x1e[]\x1enull"], 'short' => ['[]'], 'nothing' => [''],
    ]);
});

describe('metrics page', function () {
    $summary = '{"cpu":{"percent":92.25},"memory":{"used":2147483648,"total":3221225472},"disk":[{"mount":"/","used":85,"total":100,"usedPercent":85.55}],"load":{"load1":0.126,"load15":2},"network":{"rxBytesPerSec":1500.5,"txBytesPerSec":2}}';
    $containers = json_encode([
        ['id' => 'postgres-shop', 'status' => ['state' => 'running'], 'cpu' => ['percent' => 250.4], 'memory' => ['used' => 1048576], 'disk' => ['writableLayer' => 10, 'volumesTotal' => 2048], 'network' => ['rxBytesPerSec' => 5, 'txBytesPerSec' => 6]],
        ['id' => 'app-shop', 'status' => ['state' => 'running'], 'cpu' => ['percent' => 3.35], 'memory' => ['used' => 5368709120]],
        ['id' => 'coolify-proxy', 'status' => ['state' => 'running'], 'disk' => ['writableLayer' => 7]],
        ['id' => 'gone', 'status' => ['state' => 'exited'], 'cpu' => ['percent' => 99]],
        ['id' => 'more-service-plausible', 'status' => ['state' => 'running'], 'cpu' => ['percent' => 3.35], 'network' => ['rxBytesPerSec' => 1e7]],
    ]);
    $history = json_encode(array_map(fn (int $i): array => ['time' => 1766500000000 + $i * 400000, 'percent' => $i * 1.337, 'used' => 1000 + $i, 'usedPercent' => $i / 3, 'load1' => 0.1, 'rxBytesPerSec' => $i, 'txBytesPerSec' => 2.5, 'mount' => $i % 2 ? '/' : '/x'], range(0, 90)));
    $answers = [
        'values' => implode("\x1e", [$summary, $containers, $history, $history, $history, $history, $history]),
        'no summary' => implode("\x1e", ['', $containers, $history, '[]', $history, '{"error":"x"}', $history]),
        'nothing' => '',
    ];

    it('has the same state', function (string $answer, string $query) use ($answers) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($answers, $answer, $query) {
            $browser->groupServers = true;
            troubleFleet();
            serverOpsKey();
            DB::table('server_settings')->update(['sentinel_token' => encrypt('fleet-token', false)]);
            $browser->login();
            $browser->visit('/projects');
            $browser->visit('/metrics');
            $browser->outside(ssh: [['match' => 'coolify-sentinel', 'stdout' => $answers[$answer]]]);
            $browser->get("/metrics/data$query", ['Accept' => 'application/json']);
            $browser->get("/metrics/data$query", ['Accept' => 'application/json']);
        });
    })->with([
        ['values', ''], ['values', '?range=7d&cmetric=memory&poll=1'], ['values', '?range=30d&cmetric=network&server=nope'], ['values', '?range=1h&cmetric=disk'],
        ['no summary', ''], ['nothing', '?poll=true'],
    ]);

    it('checks the filters', function (string $query) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($query) {
            troubleFleet();
            $browser->login();
            $browser->get("/metrics/data$query", ['Accept' => 'application/json']);
        });
    })->with(['?range[]=x', '?range=12345678901', '?server[]=1&cmetric[]=2', '?poll=maybe', '?cmetric=123456789012345678901']);

    it('is open to the same users', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            troubleFleet();
            if ($user !== 'guest') {
                accountLogin($browser, $user);
                $browser->visit('/projects');
            }
            $browser->visit('/metrics');
            $browser->get('/metrics/data?server=x', ['Accept' => 'application/json']);
            $browser->post('/metrics/enable', [], ['Accept' => 'application/json']);
        });
    })->with(['guest', 'owner', 'guarded', 'member', 'granted', 'root']);

    it('enables the metrics', function (string $user, int $off) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $off) {
            troubleFleet();
            DB::table('server_settings')->update(['is_metrics_enabled' => false]);
            DB::table('server_settings')->whereIn('server_id', DB::table('servers')->where('team_id', 1)->orderBy('id')->limit($off)->pluck('id'))->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false]);
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->get('/metrics/data', ['Accept' => 'application/json']);
            $browser->post('/metrics/enable', ['range' => '7d'], ['Accept' => 'application/json']);
        });
    })->with([['owner', 0], ['owner', 1], ['owner', 9], ['member', 9]]);
});

/** Resources in every security status. */
function scanShop(): void
{
    $place = stockShop();
    DB::table('server_settings')->where('server_id', DB::table('servers')->where('name', 'Node 10')->value('id'))->update(['is_image_scan_enabled' => true]);
    DB::table('application_settings')->update(['is_image_scan_enabled' => true]);
    $server = DB::table('standalone_dockers')->where('id', $place['destination_id'])->value('server_id');
    $finding = fn (string $id, array $more = []): array => ['id' => $id, 'aliases' => [], 'severity' => 'high', 'package' => 'openssl', 'version' => '3.0.1', 'type' => 'deb', 'artifactId' => 'a1',
        'fixedIn' => '3.0.2', 'fixState' => 'fixed', 'kev' => false, 'epss' => 0.01, 'risk' => 5.5, 'summary' => 'A flaw', 'layer' => 'app', 'cvssScore' => 7.5, 'title' => "A flaw $id", 'displayId' => $id, ...$more];
    $entry = fn (string $ref, array $fixed): array => ['ref' => $ref, 'digest' => 'sha256:'.str_repeat('c', 64), 'kind' => 'line', 'better' => true, 'fixed_ids' => $fixed,
        'fixes' => ['critical' => 0, 'high' => count($fixed), 'medium' => 0], 'added' => 0, 'left' => ['critical' => 0, 'high' => 0, 'medium' => 0], 'eol' => null, 'scanned_at' => fixtureNow()->toIso8601String()];
    $scan = function (Model $owner, string $image, array $findings, array $entries = [], array $more = []) use ($server): void {
        $row = ImageScan::query()->forceCreate(['uuid' => 'scan-'.md5($owner->uuid.$image), 'server_id' => $server, 'image_id' => 'sha256:'.hash('sha256', $image), 'resource_type' => $owner->getMorphClass(), 'resource_id' => $owner->id,
            'image_ref' => $image, 'status' => 'completed', 'builds_image' => false, 'summary' => ['eol_distro' => null, 'truncated' => false], 'findings' => $findings,
            'candidates' => ['status' => $entries ? 'ok' : 'no_better', 'checked_at' => fixtureNow()->toIso8601String(), 'error' => null, 'tags_truncated' => false, 'entries' => $entries],
            'grype_db_built_at' => fixtureNow()->subDays(1), 'scanned_at' => fixtureNow()->subHours(3), 'created_at' => fixtureNow()->subHours(3), ...$more]);
        SecurityStatus::store($row);
        $row->save();
    };
    $exploited = $finding('CVE-2026-1', ['kev' => true, 'severity' => 'critical', 'aliases' => ['GHSA-aaaa-1']]);
    $database = function (string $name, string $image) use ($place): Model {
        return StandalonePostgresql::create(['uuid' => 'scan-'.str($name)->slug(), 'name' => $name, 'image' => $image, 'postgres_password' => 'x', 'status' => 'exited', ...$place]);
    };
    $scan($database('Orders 10', 'postgres:17.2'), 'postgres:17.2', [$exploited, $finding('CVE-2026-2')], [$entry('postgres:17.4', ['CVE-2026-1', 'CVE-2026-2'])]);
    $scan($database('orders 9', 'postgres:17.2'), 'postgres:17.2', [$exploited], [$entry('postgres:17.4', ['CVE-2026-1'])]);
    $scan($database('=1+1 | [x]', 'postgres:17.2'), 'postgres:17.2', [$finding('CVE-2026-2', ['package' => 'lib/ssl_a%'])], [$entry('postgres:17.4', ['CVE-2026-2'])]);
    $scan($database('no fix', 'postgres:17.2'), 'postgres:17.2', [[...$exploited, 'fixedIn' => null, 'fixState' => 'not-fixed'], $finding('CVE-2026-9', ['severity' => 'Weird', 'fixedIn' => null])]);
    $scan($database('stale', 'postgres:17.2'), 'postgres:17.2', [$finding('CVE-2026-2')], [$entry('postgres:17.4', ['CVE-2026-2'])], ['scanned_at' => fixtureNow()->subDays(20)]);
    $scan($database('fine, "really"', 'postgres:17.2'), 'postgres:17.2', []);
    $service = Service::where('uuid', 'more-service-plausible')->first();
    foreach (['web' => [$exploited], 'worker' => []] as $name => $findings) {
        $part = ServiceApplication::forceCreate(['uuid' => "part-$name", 'name' => $name, 'image' => 'acme/tool:1.0', 'service_id' => $service->id]);
        $scan($part, 'acme/tool:1.0', $findings, $findings ? [$entry('acme/tool:1.1', ['CVE-2026-1'])] : []);
    }
    DB::table('image_scan_ignores')->insert(['uuid' => 'ignore-1', 'team_id' => 1, 'vulnerability_id' => 'CVE-2026-9', 'reason' => 'x', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
}

describe('fleet vulnerabilities page', function () {
    it('has the same resources', function (string $user, string $query) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $query) {
            scanShop();
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->visit("/dashboard/vulnerabilities$query");
            $browser->get("/vulnerabilities/data$query", ['Accept' => 'application/json']);
            $browser->get('/vulnerabilities/export?format=markdown'.str_replace('?', '&', $query), ['Accept' => 'application/json']);
        });
    })->with([
        ['owner', ''], ['owner', '?showNotChecked=1&perPage=5&page=2'], ['member', ''], ['granted', ''], ['root', ''], ['owner', '?statuses[]=update_now&statuses[]=not_checked&statuses[]=x&projects[]=project-shop&projects[]=y'],
        ['owner', '?search=cve-2026'], ['owner', '?search=GHSA'], ['owner', '?search=lib/ssl_a%25'], ['owner', '?search=%22'], ['owner', '?search=CVE-2026-9&servers[]=x'],
    ]);

    it('exports the same file', function (string $query) {
        $files = [];
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($query, &$files) {
            scanShop();
            $browser->login();
            $browser->visit('/projects');
            $reply = $browser->get("/vulnerabilities/export$query", ['Accept' => 'application/json']);
            $files[] = $reply->status === 200 ? preg_replace('/"exported_at": "[^"]+"/', '', $reply->body) : json_decode($reply->body, true);
        });
        expect($files[1])->toBe($files[0]);
    })->with(['?format=csv', '?format=json', '?format=csv&search=cve', '?format=json&search=cve', '?format=xml', '']);
});
