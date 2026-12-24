<?php

use Illuminate\Support\Facades\DB;

const WEB_SERVER_ANALYTICS = [
    'trafficTopn' => '250', 'trafficSampleThreshold' => 0, 'trafficRetention1hDays' => 14, 'trafficRetention1dDays' => 400,
    'isGeoipEnabled' => true, 'geoipRefreshDays' => 3, 'geoipMaxmindLicenseKey' => 'license', 'trafficIpMode' => 'anonymized',
];

const WEB_SERVER_TRAEFIK = "services:\n  traefik:\n    container_name: coolify-proxy\n    image: 'traefik:v3.8'\n    command:\n      - '--ping=true'\n";

describe('server analytics', function () {
    it('show the settings and the traffic', function (string $user, bool $enabled) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $enabled) {
            $uuid = richWebServer([], ['is_traffic_analytics_enabled' => $enabled, 'geoip_maxmind_license_key' => encrypt('license', false)]);
            $browser->outside(ssh: [['match' => 'traffic/', 'stdout' => json_encode(trafficBundle())]])->login($user);
            $browser->visit("/server/$uuid/analytics");
            $browser->get("/server/$uuid/analytics", ['X-Inertia' => 'true', 'X-Inertia-Version' => hash_file('xxh128', getenv('LARAVEL_GO_WEB_DIR').'/public/build/manifest.json'),
                'X-Inertia-Partial-Component' => 'Server/Analytics', 'X-Inertia-Partial-Data' => 'analytics']);
            $browser->visit('/server/'.webServerUuid('Foreign').'/analytics');
        });
    })->with(['owner', 'member', 'granted'])->with([true, false]);

    it('show why a server cannot collect traffic', function (array $settings, array $proxy) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($settings, $proxy) {
            $uuid = richWebServer([], $settings, $proxy);
            $browser->login();
            $browser->visit("/server/$uuid/analytics");
        });
    })->with([
        'Swarm' => [['is_swarm_manager' => true], []], 'build server' => [['server_role' => 'build'], []], 'no proxy' => [[], ['type' => 'NONE']],
        'Caddy' => [[], ['type' => 'CADDY', 'last_saved_proxy_configuration' => "services:\n  caddy:\n    image: lucaslorentz/caddy-docker-proxy:2.13-alpine\n"]],
        'old Caddy' => [[], ['type' => 'CADDY', 'last_saved_proxy_configuration' => "services:\n  caddy:\n    image: 'lucaslorentz/caddy-docker-proxy:2.8-alpine'\n"]],
        'wrong Caddy file' => [[], ['type' => 'CADDY', 'last_saved_proxy_configuration' => "services: [a\n"]],
    ]);

    it('save the settings', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $uuid = richWebServer([], ['is_sentinel_enabled' => true]);
            $browser->login($user);
            serverForm($browser, "/server/$uuid/analytics/settings", WEB_SERVER_ANALYTICS);
            serverForm($browser, "/server/$uuid/analytics/settings", ['isGeoipEnabled' => false, 'geoipMaxmindLicenseKey' => ''] + WEB_SERVER_ANALYTICS);
            serverForm($browser, "/server/$uuid/analytics/settings", ['trafficTopn' => 0, 'trafficIpMode' => 'x', 'trafficSampleThreshold' => ['x']] + WEB_SERVER_ANALYTICS);
            serverForm($browser, "/server/$uuid/analytics/settings", ['trafficTopn' => 5]);
            serverForm($browser, '/server/'.webServerUuid('Foreign').'/analytics/settings', WEB_SERVER_ANALYTICS);
            expect(DB::table('server_settings')->where('traffic_topn', 250)->count())->toBe($user === 'owner' ? 1 : 0);
        });
    })->with(['owner', 'member', 'granted']);

    it('turn traffic analytics on and off', function (array $proxy = [], array $settings = [], string $user = 'owner', array $ssh = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($proxy, $settings, $user, $ssh) {
            $uuid = richWebServer([], ['is_sentinel_enabled' => false, ...$settings], $proxy);
            $destination = DB::table('standalone_dockers')->where('server_id', DB::table('servers')->where('uuid', $uuid)->value('id'))->value('id');
            $application = (array) DB::table('applications')->orderBy('id')->first();
            $applicationSettings = (array) DB::table('application_settings')->where('application_id', $application['id'])->first();
            unset($applicationSettings['id']);
            $second = DB::table('applications')->insertGetId(['uuid' => 'second-application', ...array_diff_key($application, ['id' => 1, 'uuid' => 1])]);
            DB::table('application_settings')->insert(['application_id' => $second] + $applicationSettings);
            $applications = [$application['id'], $second];
            DB::table('applications')->whereIn('id', $applications)->update(['destination_type' => 'App\Models\StandaloneDocker', 'destination_id' => $destination,
                'fqdn' => 'https://app.example.com', 'custom_labels' => base64_encode('old=label')]);
            DB::table('application_settings')->where('application_id', $applications[0])->update(['is_container_label_readonly_enabled' => true]);
            DB::table('application_settings')->where('application_id', $applications[1])->update(['is_container_label_readonly_enabled' => false]);
            $browser->login($user);
            foreach (range(1, 2) as $time) {
                $browser->outside(ssh: $ssh);
                serverForm($browser, "/server/$uuid/analytics/toggle");
            }
            serverForm($browser, '/server/'.webServerUuid('Foreign').'/analytics/toggle');
            roundSentinelExpiry($browser);
        });
    })->with([
        'Traefik' => [['last_saved_proxy_configuration' => WEB_SERVER_TRAEFIK]],
        'member' => [[], [], 'member'],
        'granted member' => [[], [], 'granted'],
        'on, with Sentinel' => [['last_saved_proxy_configuration' => WEB_SERVER_TRAEFIK], ['is_traffic_analytics_enabled' => true, 'is_sentinel_enabled' => true]],
        'flags of the user' => [['last_saved_proxy_configuration' => "services:\n  traefik:\n    container_name: coolify-proxy\n    image: 'traefik:v3.8'\n    ports:\n      - '80:80'\n    command:\n      - '--ping=true'\n      - '--accesslog=true'\n      - '--AccessLog.format=json'\n      - '--log.level=\$LEVEL'\n"]],
        'override' => [['last_saved_proxy_configuration' => "services:\n  traefik:\n    container_name: coolify-proxy\n    image: 'traefik:v3.8'\n    command: !override\n      - '--ping=true'\n"]],
        'reset' => [['last_saved_proxy_configuration' => "services:\n  traefik:\n    container_name: coolify-proxy\n    image: 'traefik:v3.8'\n    command: !reset []\n"]],
        'other container name' => [['last_saved_proxy_configuration' => "services:\n  traefik:\n    image: 'traefik:v3.8'\n    container_name: x\n"]],
        'command is a text' => [['last_saved_proxy_configuration' => "services:\n  traefik:\n    container_name: coolify-proxy\n    image: 'traefik:v3.8'\n    command: '--ping=true'\n"]],
        'no file' => [['last_saved_proxy_configuration' => null, 'last_saved_settings' => null]],
        'wrong ports' => [['last_saved_proxy_configuration' => "services:\n  traefik:\n    container_name: coolify-proxy\n    image: 'traefik:v3.8'\n    ports:\n      - 'x<b>'\n"]],
        'no connection' => [['last_saved_proxy_configuration' => WEB_SERVER_TRAEFIK], [], 'owner', [['match' => '', 'stderr' => 'no route', 'exit_code' => 255]]],
        'Sentinel does not start' => [['last_saved_proxy_configuration' => WEB_SERVER_TRAEFIK], [], 'owner', [['match' => 'sentinel', 'stderr' => 'no image', 'exit_code' => 1]]],
        'stopped' => [['status' => 'exited', 'last_saved_proxy_configuration' => WEB_SERVER_TRAEFIK]],
        'stopped by the user' => [['force_stop' => true, 'last_saved_proxy_configuration' => WEB_SERVER_TRAEFIK]],
        'Caddy' => [['type' => 'CADDY', 'last_saved_proxy_configuration' => "services:\n  caddy:\n    container_name: coolify-proxy\n    image: 'lucaslorentz/caddy-docker-proxy:2.13-alpine'\n    volumes:\n      - '/data/caddy:/data'\n      - '/old:/traffic/:ro'\n      - { type: bind, source: /old, target: /traffic }\n"]],
        'Caddy, stopped' => [['type' => 'CADDY', 'status' => 'stopping', 'last_saved_proxy_configuration' => "services:\n  caddy:\n    container_name: coolify-proxy\n    image: 'lucaslorentz/caddy-docker-proxy:2.13-alpine'\n"], ['is_traffic_analytics_enabled' => true]],
        'no proxy' => [['type' => 'NONE']],
        'no proxy, on' => [['type' => 'NONE'], ['is_traffic_analytics_enabled' => true]],
        'build server' => [[], ['server_role' => 'build']],
    ]);
});
