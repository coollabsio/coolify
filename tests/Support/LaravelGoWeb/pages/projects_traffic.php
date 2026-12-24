<?php

use App\Models\Server;
use App\Models\StandaloneDocker;
use Illuminate\Support\Facades\DB;

const TRAFFIC_JSON = ['Accept' => 'application/json'];

/** Servers with traffic analytics. `app-shop`, its preview and the service of the shop run on the first. */
function trafficFleet(LaravelGoWebLab $lab, array $modes = ['Node 10' => 'full'], bool $domains = true): void
{
    openShop($lab);
    $first = Server::where('name', array_key_first($modes))->value('id');
    foreach ($modes as $name => $mode) {
        DB::table('server_settings')->where('server_id', Server::where('name', $name)->value('id'))->update(['is_traffic_analytics_enabled' => true, 'traffic_ip_mode' => $mode, 'is_reachable' => true, 'is_usable' => true]);
    }
    $network = DB::table('standalone_dockers')->where('server_id', $first)->value('id');
    $place = ['destination_type' => StandaloneDocker::class, 'destination_id' => $network];
    DB::table('applications')->where('uuid', 'app-shop')->update([...$place, 'fqdn' => $domains ? 'https://shop.example.com:3000/x,https://b.example.com' : null, 'docker_compose_domains' => '{"api_v2":{"domain":"https://api.example.com"},"web":{"domain":""}}']);
    DB::table('application_previews')->insert(['uuid' => 'preview-7', 'application_id' => DB::table('applications')->where('uuid', 'app-shop')->value('id'), 'pull_request_id' => 7, 'pull_request_html_url' => 'https://github.com/a/b/pull/7', 'fqdn' => 'https://pr7.example.com', 'docker_compose_domains' => '{"api":{"domain":"https://pr7-api.example.com"}}']);
    $service = DB::table('services')->insertGetId(['uuid' => 'traffic-service', 'name' => '9 stack', 'docker_compose_raw' => 'x', 'environment_id' => DB::table('environments')->where('uuid', 'env-staging')->value('id'), 'server_id' => $first, ...$place]);
    DB::table('service_applications')->insert(['uuid' => 'traffic-part', 'name' => 'front.end', 'service_id' => $service, 'fqdn' => 'https://stack.example.com']);
}

function trafficOverview(int $scale): array
{
    return ['requests' => 1234 * $scale, 'bytes_in' => 1000 * $scale, 'bytes_out' => 5_000_000 * $scale, 'status' => ['s2xx' => 1000 * $scale, 's3xx' => 100 * $scale, 's4xx' => 101 * $scale, 's5xx' => 33 * $scale], 'latency' => ['p50' => 1.5, 'p95' => 1234.56 * $scale, 'p99' => 99999], 'unique_visitors' => 321 * $scale];
}

function trafficBundle(int $scale = 1): array
{
    $row = fn (string $value, int $requests, array $more = []): array => ['value' => $value, 'requests' => $requests * $scale, 'bytes_out' => $requests * 1000, ...$more];
    $rows = fn (string ...$values): array => array_map(fn (int $i): array => $row($values[$i], 100 - $i * 7), array_keys($values));

    return ['overview' => trafficOverview($scale),
        'paths' => array_map(fn (array $path): array => ['path' => $path[0], 'app' => $path[1], 'requests' => $path[2], 'bytes_out' => 2048, 's4xx' => $path[3], 's5xx' => 1, 'p50' => 1, 'p95' => $path[2] * 77.77],
            [['/', 'app-shop', 900, 5], ['/a?<b>', 'app-shop-7-api', 90, 0], ['/', 'app-shop-pr-7', 9, 0], ['/v', 'app-shop-api_v2', 8, 8], ['__other__', 'app-shop', 7, 0], ['/z', 'unknown-key', 0, 0], ['/s', 'traffic-service-front.end', 3, 0]]),
        'series' => [['bucket' => 1766500000000, 's2xx' => 10 * $scale, 's3xx' => 1, 's4xx' => 2, 's5xx' => 3, 'requests' => 16 * $scale, 'bytes_in' => 5, 'bytes_out' => 6, 'unique_visitors' => 4, 'p95' => 12.345], ['bucket' => 1766400000000, 'requests' => 0, 'p95' => 0]],
        'attribution' => 'GeoLite2 <data>',
        'breakdowns' => ['country' => [...$rows('de', 'US', 'XX', '', '__other__', 'GB'), $row('FR', 0)],
            'city' => [$row('DE|BE|Berlin', 50, ['lat' => 52.5, 'lon' => 13.4]), $row('US||', 40), $row('us|california|Los Angeles', 30, ['lat' => 134.0, 'lon' => 1]), $row('GB|ENG|London', 60), $row('__other__', 70), $row('bad', 5)],
            'referer' => $rows('https://www.Google.com/search?q=1', 'google.com', '', '__other__', 'http://ex ample', 'android-app://com.x'), 'browser' => $rows('Chrome', '', '__other__'), 'os' => $rows('Linux'),
            'device' => $rows('pc', 'smartphone', 'mobilephone', 'crawler', '', '__other__', 'smart tv-2x', 'appliance'), 'protocol' => $rows('HTTP/2.0'), 'cache' => [], 'status' => $rows('200', '0', '', '404'),
            'agent' => $rows('GPTBot'), 'ip' => $rows('1.2.3.4', '::1'), 'useragent' => $rows('docker/27.0', 'Mozilla/5.0 <x>', ' Podman/5')],
        'apps' => array_map(fn (string $key, int $i): array => ['uuid' => $key, 'overview' => trafficOverview(7 - $i)], $keys = ['app-shop', 'app-shop-pr-7', 'traffic-service', 'unknown-key', 'bad key', 'traffic-service-front.end'], array_keys($keys))];
}

describe('traffic pages', function () {
    it('has the same state', function (string $query, array $modes = ['Node 10' => 'full'], string $answer = 'bundle', string $user = 'owner', bool $domains = true) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($query, $modes, $answer, $user, $domains) {
            $browser->groupServers = true;
            trafficFleet($lab, $modes, $domains);
            $query = preg_replace_callback('/<(.+?)>/', fn (array $match): string => (string) Server::where('name', $match[1])->value('uuid'), $query);
            $bundle = trafficBundle();
            $browser->outside(ssh: match ($answer) {
                'bundle' => [['match' => 'traffic/', 'stdout' => json_encode($bundle)]],
                'parts' => [['match' => 'traffic/dashboard', 'stdout' => '{"error":"not found"}'], ['match' => 'resource/', 'stdout' => '{"error":"not found"}'], ['match' => 'overview?', 'stdout' => json_encode($bundle['overview'])],
                    ['match' => 'paths?', 'stdout' => json_encode($bundle['paths'])], ['match' => 'series?', 'stdout' => json_encode($bundle['series'])], ['match' => 'breakdown/', 'stdout' => json_encode($bundle['breakdowns']['country'])], ['match' => 'attribution', 'stdout' => '{"attribution":null}'], ['match' => 'traffic/apps', 'stdout' => '["app-shop"]']],
                'half' => [['match' => 'traffic/dashboard', 'stdout' => '{}'], ['match' => 'overview?', 'stdout' => json_encode($bundle['overview'])], ['match' => 'traffic/', 'stdout' => 'nonsense']],
                'empty' => [['match' => 'traffic/', 'stdout' => '{"overview":[],"paths":[],"series":[],"breakdowns":[],"apps":[]}']],
                'down' => [['match' => 'traffic/', 'exit_code' => 1, 'stderr' => 'No such container']],
            });
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->visit('/analytics');
            $browser->get("/analytics/data$query", TRAFFIC_JSON);
            $browser->get("/analytics/data$query", TRAFFIC_JSON);
        });
    })->with([
        ['?'], ['?range=7d'], ['?range=1h&server=nope&app=nope'], ['?app=app-shop'], ['?app=traffic-service&range=30d'], ['?server=<Node 10>&app=app-shop'], ['?scoped=<Node 10>'], ['?scoped=<node 2>'], ['?scoped=nope'], ['?scoped=<Foreign>'],
        ['?', ['Node 10' => 'off']], ['?', ['Node 10' => 'anonymized', 'node 2' => 'off']], ['?', ['Node 10' => 'full', 'node 2' => 'full']], ['?', ['Node 10' => 'full'], 'bundle', 'owner', false],
        ['?', ['Node 10' => 'full'], 'parts'], ['?app=app-shop', ['Node 10' => 'full'], 'parts'], ['?', ['Node 10' => 'full'], 'half'], ['?', ['Node 10' => 'full'], 'empty'], ['?', ['Node 10' => 'full'], 'down'], ['?app=app-shop', ['Node 10' => 'full'], 'down'],
        ['?', ['Node 10' => 'full'], 'bundle', 'member'], ['?', ['Node 10' => 'full'], 'bundle', 'granted'], ['?scoped=<Node 10>', ['Node 10' => 'full'], 'bundle', 'outsider'],
    ]);

    it('answers without a server that collects traffic', function (string $query) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($query) {
            openShop($lab);
            $browser->login();
            $browser->visit('/projects');
            $browser->visit('/analytics'.$query);
            $browser->get('/dashboard/traffic', TRAFFIC_JSON);
        });
    })->with(['', '?range=30d&server=x&app=app-shop']);

    it('checks the filters', function (string $query) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($query) {
            $browser->login();
            $browser->get("/analytics/data$query", TRAFFIC_JSON);
        });
    })->with(['?range[]=x', '?range=12345678901', '?server[]=1&app[]=2', '?scoped[]=x', '?scoped=+']);

    it('sums the servers on the dashboard', function (string $query, string $user = 'owner', string $answer = 'values') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($query, $user, $answer) {
            trafficFleet($lab, ['Node 10' => 'full', 'node 2' => 'off']);
            $bundle = trafficBundle(3);
            $browser->outside(ssh: $answer === 'values' ? [['match' => 'overview?', 'stdout' => json_encode($bundle['overview'])], ['match' => 'series?', 'stdout' => json_encode($bundle['series'])]] : [['match' => 'overview?', 'stdout' => json_encode($bundle['overview'])], ['match' => 'series?', 'exit_code' => 1]]);
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->get("/dashboard/traffic$query", TRAFFIC_JSON);
        });
    })->with([['?range=7d'], [''], ['?range=x', 'member'], ['', 'granted'], ['', 'owner', 'broken']]);
});
