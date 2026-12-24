<?php

use App\Models\ApplicationPreview;
use App\Models\PrivateKey;
use App\Models\ServiceApplication;
use Illuminate\Support\Facades\Cache;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Mcp;

/*
 * The MCP tools that read metrics and traffic from Sentinel over SSH.
 */
return [
    'fixtures' => function (object $f): void {
        Mcp::fixtures($f);
        $f->server->update(['private_key_id' => PrivateKey::factory()->create(['uuid' => 'store-key', 'team_id' => $f->team->id])->id]);
        $f->server->settings->update(['is_reachable' => true, 'is_usable' => true, 'sentinel_token' => 'sentinel-secret', 'sentinel_metrics_history_days' => 7]);
        $f->application->update(['fqdn' => 'https://store.example.com:3000/x,https://www.example.org', 'docker_compose_domains' => json_encode(['web' => ['domain' => 'https://web.example.com'], 'a.b' => ['domain' => 'http://ab.example.com:80'], 'none' => []])]);
        ApplicationPreview::withoutEvents(fn () => ApplicationPreview::forceCreate(['uuid' => 'preview-3', 'application_id' => $f->application->id, 'pull_request_id' => 3, 'pull_request_html_url' => '', 'fqdn' => 'https://3.example.com', 'docker_compose_domains' => json_encode(['web' => ['domain' => 'https://web-3.example.com']])]));
        ServiceApplication::forceCreate(['uuid' => 'store-part', 'name' => 'api', 'service_id' => $f->service->id, 'status' => 'running:healthy', 'fqdn' => 'https://api.example.com']);
    },
    'run' => function (object $f, Calls $call): void {
        $mcp = new Mcp($call);
        // The tools keep answers for a minute, and the state of a server that does not answer.
        $forget = fn (): bool => Cache::flush();
        $now = strtotime('2026-02-03 04:05:06') * 1000;
        $rows = fn (array $fields, int $step = 60_000): string => json_encode(array_map(fn (int $i): array => ['time' => $now + 7_200_000 - $i * $step] + array_map(fn (float $value): float => $value + $i / 3, $fields), range(300, 0)));
        $summary = json_encode(['cpu' => ['percent' => 12.5], 'memory' => ['used' => 1024, 'total' => 4096], 'load' => ['load1' => 0.5], 'network' => ['rxBytesPerSec' => 10, 'txBytesPerSec' => 2.25],
            'disk' => [['mount' => '/boot', 'used' => 1, 'total' => 2, 'usedPercent' => 50], ['mount' => '/', 'used' => 10, 'total' => 40, 'usedPercent' => 25]]]);
        $disk = json_encode([['time' => $now, 'mount' => '/', 'usedPercent' => 25], ['time' => $now, 'mount' => '/boot', 'usedPercent' => 50], ['time' => $now + 1000, 'mount' => '/', 'usedPercent' => 26]]);
        $sentinel = [['match' => '/api/summary', 'stdout' => $summary], ['match' => '/cpu/history', 'stdout' => $rows(['percent' => 1.0])], ['match' => '/memory/history', 'stdout' => $rows(['used' => 1048576.0, 'usedPercent' => 3.0])],
            ['match' => '/disk/history', 'stdout' => $disk], ['match' => '/load/history', 'stdout' => '[]'], ['match' => '/network/history', 'stdout' => $rows(['rxBytesPerSec' => 5.0, 'txBytesPerSec' => 6.0])]];
        $server = ['server_uuid' => 'store-server'];
        $app = ['resource' => 'application', 'uuid' => 'store-application'];

        // Refused
        foreach (['get_server_metrics', 'get_resource_metrics', 'get_traffic_analytics'] as $tool) {
            $mcp->error($tool, [], 'Missing required permissions: read', 'deploy');
        }
        $mcp->error('get_server_metrics', [], 'server_uuid argument is required.');
        foreach ([0, -1, 'x', 1.5, [1], null] as $minutes) {
            $mcp->error('get_server_metrics', $server + ['minutes' => $minutes], 'minutes must be a positive integer.');
            $mcp->error('get_resource_metrics', $app + ['minutes' => $minutes], 'minutes must be a positive integer.');
        }
        $mcp->error('get_server_metrics', ['server_uuid' => 'other-server'], 'not found');
        $mcp->error('get_server_metrics', $server, 'not found', 'foreign');
        $mcp->error('get_server_metrics', $server, 'not enabled');
        $mcp->error('get_resource_metrics', ['resource' => 'service', 'uuid' => 'store-service'], 'resource must be one of');
        $mcp->error('get_traffic_analytics', ['resource' => 'database', 'uuid' => 'store-database'], 'resource must be one of');
        $mcp->error('get_traffic_analytics', $app + ['range' => '1h'], 'range must be one of');
        foreach (['get_resource_metrics', 'get_traffic_analytics'] as $tool) {
            $mcp->error($tool, ['resource' => 'application'], 'uuid argument is required.');
            foreach (['foreign', 'scopedElsewhere'] as $role) {
                $mcp->error($tool, $app, 'not found', $role);
            }
            $mcp->error($tool, ['uuid' => 'other-application'] + $app, 'not found');
            $mcp->error($tool, $app, 'not enabled');
        }

        // Metrics
        $f->server->settings->update(['is_metrics_enabled' => true]);
        $call->outside($sentinel);
        foreach ([[], ['minutes' => '120'], ['minutes' => 1440], ['minutes' => 1441], ['minutes' => 999999]] as $minutes) {
            $forget();
            $mcp->ok('get_server_metrics', $server + $minutes);
            foreach (['application', 'database'] as $resource) {
                $forget();
                $mcp->ok('get_resource_metrics', ['resource' => $resource, 'uuid' => "store-$resource"] + $minutes);
            }
        }
        foreach (['read', 'memberReader', 'server'] as $role) {
            $mcp->ok('get_server_metrics', $server, $role); // From the cache.
        }
        foreach (['granted', 'scopedResource'] as $role) {
            $forget();
            $mcp->ok('get_resource_metrics', $app, $role);
        }
        foreach ([[['match' => 'curl', 'stdout' => '{"error":"Unauthorized"}']], [['match' => 'curl', 'stdout' => 'broken']], [['match' => 'curl', 'stdout' => '']], [['match' => 'curl', 'exit_code' => 1, 'stderr' => 'no container']]] as $i => $answers) {
            $call->outside($answers);
            $call->mayLog('mcp: ');
            $forget();
            $mcp->ok('get_server_metrics', $server);
            $forget();
            $i === 0 ? $mcp->error('get_resource_metrics', $app, 'Failed to fetch metrics from Sentinel.') : $mcp->ok('get_resource_metrics', $app);
        }
        $call->mayLog();

        // Traffic
        $f->server->settings->update(['is_traffic_analytics_enabled' => true]);
        $uuid = 'store-application';
        $overview = ['requests' => 100, 'bytes_in' => 5, 'bytes_out' => 7, 'unique_visitors' => 9, 'status' => ['s2xx' => 90, 's3xx' => 3, 's4xx' => 6, 's5xx' => 1], 'latency' => ['p50' => 1.5, 'p95' => 20, 'p99' => 30.25]];
        $path = fn (string $path, string $app, int $requests): array => ['path' => $path, 'app' => $app, 'requests' => $requests, 'bytes_out' => 4, 's4xx' => 1, 's5xx' => 0, 'p50' => 1, 'p95' => 2.5];
        $bundle = ['overview' => $overview, 'attribution' => 'GeoIP by X', 'series' => [['bucket' => 2000, 's2xx' => 1, 's3xx' => 0, 's4xx' => 0, 's5xx' => 0, 'requests' => 1, 'bytes_in' => 1, 'bytes_out' => 1, 'unique_visitors' => 1, 'p95' => 1.5], ['bucket' => 1000, 's2xx' => 2, 'requests' => 2]],
            'paths' => [$path('/a', $uuid, 1), $path('/b', "$uuid-web", 5), $path('/c', "$uuid-pr-3", 5), $path('/d', "$uuid-3-web", 9), $path('/e', "$uuid-a-b-".substr(md5('a.b'), 0, 4), 2), $path('/f', "$uuid-9", 2), $path('__other__', $uuid, 50), $path('/a', $uuid, 1)],
            'breakdowns' => ['country' => [['value' => 'HU', 'requests' => 1, 'bytes_out' => 2], ['value' => 'DE', 'requests' => 3, 'bytes_out' => 2]], 'city' => [['value' => 'Budapest', 'requests' => 1, 'bytes_out' => 2, 'lat' => 47.5, 'lon' => 19]],
                'referer' => [['value' => 'https://www.example.com/x', 'requests' => 1, 'bytes_out' => 1], ['value' => 'example.com', 'requests' => 2, 'bytes_out' => 1]], 'ip' => [['value' => '192.0.2.1', 'requests' => 1, 'bytes_out' => 1]], 'useragent' => [['value' => 'curl', 'requests' => 1, 'bytes_out' => 1]]]];
        $json = json_encode($bundle);
        $merged = [['match' => "/resource/$uuid/traffic/dashboard", 'stdout' => $json], ['match' => '/resource/store-service/traffic/dashboard', 'stdout' => json_encode(['paths' => [$path('/a', 'store-service-api', 3)]] + $bundle)]];
        $call->outside($merged);
        foreach (['24h', '7d', '30d'] as $range) {
            $forget();
            $mcp->ok('get_traffic_analytics', $app + ['range' => $range]);
        }
        foreach (['root', 'read', 'reader', 'memberReader', 'granted'] as $role) {
            $forget();
            $mcp->ok('get_traffic_analytics', $app, $role);
            $mcp->ok('get_traffic_analytics', ['resource' => 'service', 'uuid' => 'store-service'], $role);
        }
        $f->server->settings->update(['traffic_ip_mode' => 'off']);
        $forget();
        $mcp->ok('get_traffic_analytics', $app);

        // An older Sentinel does not merge the keys of a resource, or has no dashboard.
        $missing = ['match' => '/resource/', 'stdout' => '404 page not found'];
        $parts = [['match' => '/traffic/apps', 'stdout' => json_encode([$uuid, "$uuid-web", 'other', 'bad key'])], ['match' => '/overview', 'stdout' => json_encode($overview)], ['match' => '/paths', 'stdout' => json_encode($bundle['paths'])],
            ['match' => '/breakdown/country', 'stdout' => json_encode($bundle['breakdowns']['country'])], ['match' => '/breakdown/', 'stdout' => '[]'], ['match' => '/traffic/attribution', 'stdout' => '{"attribution":"GeoIP by X"}'], ['match' => '/series', 'stdout' => json_encode($bundle['series'])]];
        $call->outside([$missing, ['match' => "/app/$uuid-web/traffic/dashboard", 'stdout' => "$json\x1e$json\x1e"], ['match' => '/traffic/apps', 'stdout' => json_encode([$uuid, "$uuid-web"])."\x1e$json\x1e"]]);
        $forget();
        $mcp->ok('get_traffic_analytics', $app);
        $mcp->ok('get_traffic_analytics', $app);
        $call->outside([$missing, ['match' => '/traffic/dashboard', 'stdout' => '404 page not found'], ...$parts]);
        $forget();
        $mcp->ok('get_traffic_analytics', $app);

        // Failures
        $call->mayLog('mcp: ');
        foreach ([[['match' => 'curl', 'exit_code' => 1, 'stderr' => 'no container']], [['match' => 'curl', 'stdout' => '{"error":"Unauthorized"}']]] as $answers) {
            $call->outside($answers);
            $forget();
            $mcp->error('get_traffic_analytics', $app, 'Failed to fetch traffic analytics from Sentinel.');
            $mcp->error('get_traffic_analytics', $app, 'Failed to fetch traffic analytics from Sentinel.');
        }
        $f->server->settings->update(['is_usable' => false]);
        $forget();
        $mcp->error('get_traffic_analytics', $app, 'Failed to fetch traffic analytics from Sentinel.');
    },
];
