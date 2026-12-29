<?php

use Illuminate\Support\Facades\DB;

/** Rules on each level, ignores of the team and its resources, and a scan of the app. */
function scanSettings(array $policies = []): void
{
    $id = fn (string $table, string $uuid): int => DB::table($table)->where('uuid', $uuid)->value('id');
    $server = DB::table('servers')->where('name', 'Node 10')->value('id');
    $team = DB::table('servers')->where('id', $server)->value('team_id');
    DB::table('servers')->where('id', $server)->update(['uuid' => 'server-ten']);
    DB::table('server_settings')->where('server_id', $server)->update(['is_image_scan_enabled' => true, 'is_reachable' => true, 'is_usable' => true]);
    $scopes = ['team' => ['App\Models\Team', $team], 'server' => ['App\Models\Server', $server], 'application' => ['App\Models\Application', $id('applications', 'app-shop')]];
    foreach ($policies as $level => $values) {
        $level === 'instance' ? DB::table('image_scan_policies')->whereNull('scope_type')->update($values)
            : DB::table('image_scan_policies')->insert(['uuid' => "policy-$level", 'scope_type' => $scopes[$level][0], 'scope_id' => $scopes[$level][1], 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01', ...$values]);
    }
    $service = $id('services', 'service-shop');
    $web = DB::table('service_applications')->insertGetId(['uuid' => 'part-web', 'name' => 'web', 'human_name' => 'Web <b>', 'service_id' => $service, 'image' => 'nginx:1', 'created_at' => now(), 'updated_at' => now()]);
    $db = DB::table('service_databases')->insertGetId(['uuid' => 'part-db', 'name' => 'db', 'service_id' => $service, 'image' => 'postgres:17', 'created_at' => now(), 'updated_at' => now()]);
    foreach ([['wide', null, null, 'CVE-2026-0001', null, null], ['wide-new', null, null, null, 'openssl', '2126-05-06 23:59:59'], ['app', 'Application', $scopes['application'][1], 'CVE-2026-1000', 'curl', '2020-01-01 00:00:00'],
        ['web', 'ServiceApplication', $web, 'CVE-2026-2', null, null], ['db', 'ServiceDatabase', $db, 'CVE-2026-3', null, null], ['service', 'Service', $service, 'CVE-2026-4', null, null],
        ['postgres', 'StandalonePostgresql', $id('standalone_postgresqls', 'postgres-shop'), 'CVE-2026-5', null, null]] as $i => [$uuid, $type, $owner, $cve, $package, $expires]) {
        DB::table('image_scan_ignores')->insert(['uuid' => "ignore-$uuid", 'team_id' => $team, 'resource_type' => $type ? "App\\Models\\$type" : null, 'resource_id' => $owner, 'vulnerability_id' => $cve, 'package' => $package,
            'reason' => "Reason <$i>", 'expires_at' => $expires, 'created_at' => "2026-01-0$i 00:00:00" === '2026-01-00 00:00:00' ? '2026-01-08 00:00:00' : "2026-01-0$i 00:00:00", 'updated_at' => '2026-01-01']);
    }
    $finding = fn (string $id, string $severity): array => ['id' => $id, 'aliases' => [], 'severity' => $severity, 'package' => 'curl', 'version' => '1', 'type' => 'deb', 'fixedIn' => '2', 'fixState' => 'fixed', 'title' => 'x', 'summary' => 'x', 'displayId' => $id];
    DB::table('image_scans')->insert(['uuid' => 'scan-app', 'server_id' => $server, 'image_id' => 'sha256:'.str_repeat('a', 64), 'resource_type' => 'App\Models\Application', 'resource_id' => $scopes['application'][1], 'image_ref' => 'shop:1', 'status' => 'completed',
        'summary' => json_encode(['total' => 2]), 'findings' => json_encode([$finding('CVE-2026-1000', 'medium'), $finding('CVE-2026-1001', 'medium')]), 'scanned_at' => '2026-01-01 00:00:00', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
}

/** @return array{0: string, 1: ?string} */
function scanScope(string $scope): array
{
    [$type, $uuid] = [...explode(':', $scope, 2), null];

    return [$type, match ($uuid) {
        'team' => (string) DB::table('servers')->where('name', 'Node 10')->value('team_id'), 'foreign team' => (string) DB::table('servers')->where('name', 'Foreign')->value('team_id'), default => $uuid
    }];
}

describe('scan settings', function () {
    it('are the same for each access', function (string $user, string $scope) {
        // An intended difference: Go opens the settings of a team and a server only with access to the whole team, see the access test.
        $runtimes = $user === 'granted' && in_array($scope, ['team:team', 'server:server-ten'], true) ? inGo(...) : inBothRuntimes(...);
        $runtimes(function (LaravelGoWebBrowser $browser) use ($user, $scope) {
            scanSettings();
            [$type, $uuid] = scanScope($scope);
            $browser->login($user);
            serverOpsPost($browser, "/image-scan/settings/$type".($uuid === null ? '' : '?scope_uuid='.urlencode($uuid)), method: 'GET');
            serverOpsPost($browser, "/image-scan/settings/$type", ['scope_uuid' => $uuid, 'field' => 'gateMode', 'value' => 'on']);
            serverOpsPost($browser, "/image-scan/settings/$type/remove-ignore", ['scope_uuid' => $uuid, 'uuid' => 'ignore-app']);
        });
    })->with(['owner', 'member', 'granted', 'guarded', 'root'])->with(['instance', 'team:team', 'team:foreign team', 'team:x', 'team', 'server:server-ten', 'server:server-foreign', 'application:app-shop', 'application:none', 'database:postgres-shop', 'service:service-shop', 'service:service-blog']);

    it('inherit from the levels above', function (array $policies, array $settings = [], string $buildPack = 'dockerimage') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($policies, $settings, $buildPack) {
            scanSettings($policies);
            DB::table('applications')->where('uuid', 'app-shop')->update(['build_pack' => $buildPack]);
            $settings !== [] && DB::table('application_settings')->where('application_id', DB::table('applications')->where('uuid', 'app-shop')->value('id'))->update($settings);
            $browser->login();
            foreach (['team:team', 'server:server-ten', 'application:app-shop'] as $scope) {
                [$type, $uuid] = scanScope($scope);
                serverOpsPost($browser, "/image-scan/settings/$type?scope_uuid=$uuid", method: 'GET');
            }
        });
    })->with([
        [['instance' => ['gate_mode' => 'strict', 'on_scan_error' => 'block', 'count_medium' => true]]], [['instance' => ['gate_mode' => null, 'on_scan_error' => null, 'count_medium' => null], 'team' => ['gate_mode' => 'on']], ['is_image_scan_enabled' => false], 'nixpacks'],
        [['team' => ['gate_mode' => 'on', 'count_medium' => true], 'server' => ['on_scan_error' => 'block', 'count_medium' => false], 'application' => ['gate_mode' => 'off', 'count_medium' => true]], ['image_builds_by_team' => true]], [[], ['image_builds_by_team' => false]],
    ]);

    it('are saved', function (string $scope, mixed $field, mixed $value, array $policies = [], array $settings = [], string $user = 'root', bool $member = true) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($scope, $field, $value, $policies, $settings, $user) {
            scanSettings($policies);
            $settings !== [] && DB::table('application_settings')->where('application_id', DB::table('applications')->where('uuid', 'app-shop')->value('id'))->update($settings);
            [$type, $uuid] = scanScope($scope);
            $browser->login($type === 'instance' ? $user : 'owner');
            $browser->random(['uuid']);
            serverOpsPost($browser, "/image-scan/settings/$type", ['scope_uuid' => ctype_digit((string) $uuid) ? (int) $uuid : $uuid, 'field' => $field, 'value' => $value]);
        });
    })->with([
        ['instance', 'gateMode', 'strict'], ['instance', 'gateMode', ''], ['instance', 'countMedium', '1'], ['instance', 'countMedium', null], ['instance', 'onScanError', 'x'], ['instance', 'scanNewServers', '1'], ['instance', 'x', '1'],
        ['team:team', 'gateMode', 'on'], ['team:team', 'onScanError', 'block', ['team' => ['gate_mode' => 'on']]], ['team:team', 'countMedium', '0'], ['team:team', 'countMedium', 'x'], ['team:team', 'scanNewServers', '1'], ['team:team', 'scanNewServers', ''], ['team:team', 'appScanEnabled', '1'],
        ['server:server-ten', 'countMedium', '1'], ['server:server-ten', 'gateMode', '', ['server' => ['gate_mode' => 'on', 'count_medium' => true]]], ['server:server-ten', 'gateMode', 'maybe'], ['server:server-ten', 'gateMode', 1], ['server:server-ten', 'gateMode', ['on']],
        ['application:app-shop', 'gateMode', 'on'], ['application:app-shop', 'gateMode', 'on', [], ['is_image_scan_enabled' => false]], ['application:app-shop', 'onScanError', 'block', [], ['is_image_scan_enabled' => false]], ['application:app-shop', 'countMedium', '1'], ['application:app-shop', 'countMedium', '0', ['application' => ['count_medium' => true]]],
        ['application:app-shop', 'appScanEnabled', '0'], ['application:app-shop', 'appScanEnabled', '2'], ['application:app-shop', 'buildsByTeam', '1'], ['application:app-shop', 'buildsByTeam', '', [], ['image_builds_by_team' => true]], ['application:app-shop', 'scanNewServers', '1'],
        ['database:postgres-shop', 'gateMode', 'on'], ['database:postgres-shop', 'buildsByTeam', '1'], ['service:service-shop', 'countMedium', '1'], ['application:app-shop', null, '1'],
    ]);

    it('remove ignores', function (string $scope, mixed $ignore) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($scope, $ignore) {
            scanSettings();
            [$type, $uuid] = scanScope($scope);
            $browser->login($type === 'instance' ? 'root' : 'owner');
            serverOpsPost($browser, "/image-scan/settings/$type/remove-ignore", ['scope_uuid' => $uuid, 'uuid' => $ignore]);
        });
    })->with([['team:team', 'ignore-wide'], ['team:team', 'ignore-app'], ['application:app-shop', 'ignore-app'], ['application:app-shop', 'ignore-wide'], ['application:app-shop', 'ignore-web'], ['service:service-shop', 'ignore-web'], ['service:service-shop', 'ignore-db'], ['service:service-shop', 'ignore-service'],
        ['database:postgres-shop', 'ignore-postgres'], ['server:server-ten', 'ignore-wide'], ['instance', 'ignore-wide'], ['team:team', ''], ['team:team', ['x']], ['team:team', null]]);
});
