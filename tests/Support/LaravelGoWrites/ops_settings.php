<?php

use App\Models\Server;
use Tests\Support\LaravelGoWrites\Support\Calls;

/** The settings of the services on a server: cleanup, tunnel, Sentinel, image scans, log drains, and the proxy restart. */
return [
    'fixtures' => function (object $f): void {
        $token = $f->user->createToken('server', ['read', 'write', 'deploy'], teamId: $f->team->id);
        $token->accessToken->update(['scopes' => [['scope' => 'server', 'uuid' => $f->server->uuid]]]);
        $f->tokens['server'] = $token->plainTextToken;
        $f->tokens['sensitive'] = $f->user->createToken('sensitive', ['read', 'read:sensitive', 'write', 'deploy'], teamId: $f->team->id)->plainTextToken;
        $make = function (string $name, array $settings = [], array $attributes = []) use ($f): Server {
            $server = Server::factory()->create($attributes + ['uuid' => "store-$name", 'team_id' => $f->team->id, 'name' => $name, 'ip' => '10.0.1.'.(Server::count() + 1)]);
            $server->settings->update($settings + ['is_reachable' => true, 'is_usable' => true]);

            return $server;
        };
        $f->down = $make('down', ['is_reachable' => false]);
        $f->away = $make('away');
        $f->away->forceFill(['server_metadata' => ['transfer' => ['status' => 'transferred']]])->save();
        $f->small = $make('small');
        $f->small->forceFill(['server_metadata' => ['memory_bytes' => 2_100_000_000, 'cpus' => 1]])->save();
        $f->tiny = $make('tiny');
        $f->tiny->forceFill(['server_metadata' => ['memory_bytes' => 500_000_000, 'cpus' => 2]])->save();
        $f->tunnel = $make('tunnel');
        $f->tunnel->forceFill(['ip_previous' => '10.9.9.9'])->saveQuietly();
        $f->localhost = $make('localhost', [], ['id' => 0, 'uuid' => 'root-localhost', 'team_id' => 0, 'ip' => 'host.docker.internal']);
        $f->drained = $make('drained');
        $f->drained->settings->forceFill(['logdrain_type' => 'axiom', 'logdrain_config' => ['axiom' => ['dataset_name' => 'web', 'api_key' => 'store-axiom-secret'], 'newrelic' => ['license_key' => 'store-license']]])->save();
        $f->broken = $make('broken');
        $f->broken->settings->forceFill(['logdrain_config' => ['axiom' => ['dataset_name' => 'a b', 'api_key' => 'store-axiom-secret']]])->save();
    },
    'run' => function (object $f, Calls $call): void {
        $all = '/api/v1/servers';
        $server = "$all/{$f->server->uuid}";
        $access = function (string $method, string $path, ?array $body, bool $deploy = false) use ($call, $f, $all): void {
            foreach (['anonymous' => 401, 'read' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'scopedResource' => 403, 'scopedElsewhere' => 403, 'foreign' => 404] + ($deploy ? ['write' => 403] : ['deploy' => 403]) as $role => $status) {
                $call($method, "$all/{$f->server->uuid}/$path", $body, $status, $role);
            }
            $call($method, "$all/{$f->other->server->uuid}/$path", $body, 404);
            $call($method, "$all/missing/$path", $body, 404);
        };

        // Docker cleanup
        $access('PATCH', 'docker-cleanup', ['docker_cleanup_threshold' => 50]);
        foreach ([[], '{"a"'] as $body) {
            $call('PATCH', "$server/docker-cleanup", $body, 400);
        }
        foreach ([
            ['docker_cleanup_frequency' => 5], ['docker_cleanup_frequency' => 'sometimes'], ['docker_cleanup_frequency' => ''], ['docker_cleanup_frequency' => null],
            ['docker_cleanup_threshold' => 0], ['docker_cleanup_threshold' => 100], ['docker_cleanup_threshold' => 'a', 'x' => 1], ['force_docker_cleanup' => 'yes', 'delete_unused_volumes' => 2, 'delete_unused_networks' => [], 'disable_application_image_retention' => 'on'],
        ] as $body) {
            $call('PATCH', "$server/docker-cleanup", $body, 422);
        }
        $call('PATCH', "$server/docker-cleanup", ['delete_unused_volumes' => true], 403, 'write');
        $call('PATCH', "$server/docker-cleanup", ['delete_unused_volumes' => false, 'docker_cleanup_threshold' => 99], 200, 'write');
        $call('PATCH', "$server/docker-cleanup", ['delete_unused_volumes' => '1', 'docker_cleanup_frequency' => 'daily'], 200, 'server');
        $call('PATCH', "$server/docker-cleanup", ['delete_unused_volumes' => true, 'delete_unused_networks' => 1], 200, 'write');
        $call('PATCH', "$server/docker-cleanup", ['disable_application_image_retention' => true, 'force_docker_cleanup' => false, 'docker_cleanup_threshold' => '70', 'docker_cleanup_frequency' => '*/5 * * * *'], 200);

        $access('POST', 'docker-cleanup/run', null, deploy: true);
        $call('POST', "$server/docker-cleanup/run", null, 200);
        $call('POST', "$server/docker-cleanup/run", [], 200, 'server');
        $call('POST', "$server/docker-cleanup/run", ['delete_unused_volumes' => false], 403, 'deploy');
        $call('POST', "$server/docker-cleanup/run", ['delete_unused_volumes' => 0, 'delete_unused_networks' => '0'], 200);
        $call('POST', "$server/docker-cleanup/run", ['delete_unused_volumes' => 'x', 'force' => true], 422);
        $call('POST', "$all/store-down/docker-cleanup/run", null, 200);

        // Tunnel
        $access('PATCH', 'cloudflare-tunnel', ['is_cloudflare_tunnel' => true]);
        $access('POST', 'cloudflare-tunnel/enable', null);
        $access('POST', 'cloudflare-tunnel/disable', null);
        foreach (['PATCH cloudflare-tunnel', 'POST cloudflare-tunnel/enable', 'POST cloudflare-tunnel/disable'] as $route) {
            [$method, $path] = explode(' ', $route);
            $call($method, "$all/root-localhost/$path", ['is_cloudflare_tunnel' => 'wrong'], 422, 'instance');
        }
        $call('PATCH', "$server/cloudflare-tunnel", [], 400);
        foreach ([['x' => true], ['is_cloudflare_tunnel' => null], ['is_cloudflare_tunnel' => 'on'], ['is_cloudflare_tunnel' => true, 'ip' => '10.0.0.9']] as $body) {
            $call('PATCH', "$server/cloudflare-tunnel", $body, 422);
        }
        $call('PATCH', "$server/cloudflare-tunnel", ['is_cloudflare_tunnel' => true], 200, 'write');
        $call('PATCH', "$server/cloudflare-tunnel", ['is_cloudflare_tunnel' => true], 200);
        $call('PATCH', "$server/cloudflare-tunnel", ['is_cloudflare_tunnel' => 0], 200);
        $call('POST', "$server/cloudflare-tunnel/enable", null, 200, 'write');
        $call('POST', "$server/cloudflare-tunnel/disable", null, 200, 'server');
        $tunnel = "$all/store-tunnel/cloudflare-tunnel";
        $call('POST', "$tunnel/enable", null, 200);
        $call('PATCH', $tunnel, ['is_cloudflare_tunnel' => false], 200);
        $f->tunnel->refresh()->forceFill(['ip' => '10.8.8.8', 'ip_previous' => '10.9.9.9'])->saveQuietly();
        $call('POST', "$tunnel/disable", null, 200);

        // Sentinel
        $access('PATCH', 'sentinel', ['traffic_topn' => 5], deploy: true);
        $call('PATCH', "$server/sentinel", [], 400);
        foreach ([
            ['x' => 1], ['sentinel_token' => ''], ['sentinel_token' => null], ['sentinel_token' => 'a b'], ['sentinel_token' => str_repeat('a', 501)], ['sentinel_token' => 5],
            ['is_build_server_sentinel_enabled' => 'x', 'is_metrics_enabled' => 'x', 'is_sentinel_debug_enabled' => 'x', 'is_sentinel_pull_enabled' => 'x', 'is_geoip_enabled' => 'x', 'is_container_log_archive_enabled' => 'x'],
            ['sentinel_metrics_refresh_rate_seconds' => 0, 'sentinel_metrics_history_days' => 0, 'sentinel_push_interval_seconds' => 9, 'traffic_topn' => 0, 'traffic_sample_threshold' => -1, 'traffic_retention_1h_days' => 0, 'traffic_retention_1d_days' => 0, 'geoip_refresh_days' => 0, 'log_archive_max_file_mb' => 0, 'log_archive_max_total_mb' => 0, 'log_archive_retention_days' => 0],
            ['traffic_topn' => 1001, 'traffic_retention_1h_days' => 366, 'traffic_retention_1d_days' => 3651, 'log_archive_max_file_mb' => 1025, 'log_archive_max_total_mb' => 102401, 'log_archive_retention_days' => 366],
            ['sentinel_custom_url' => 'nope', 'geoip_maxmind_license_key' => str_repeat('a', 256), 'traffic_ip_mode' => 'some'],
        ] as $body) {
            $call('PATCH', "$server/sentinel", $body, 422);
        }
        $call('PATCH', "$server/sentinel", ['is_metrics_enabled' => true, 'traffic_topn' => '20'], 200, 'server');
        $call('PATCH', "$server/sentinel", ['is_metrics_enabled' => true], 200, 'server');
        $call('PATCH', "$server/sentinel", ['sentinel_token' => 'store-new-token', 'sentinel_custom_url' => 'https://coolify.example.com', 'is_sentinel_pull_enabled' => 1], 200, 'server');
        $call('PATCH', "$server/sentinel", ['sentinel_token' => 'store-newer-token'], 200, 'sensitive');
        $call('PATCH', "$server/sentinel", ['sentinel_custom_url' => null, 'geoip_maxmind_license_key' => 'store-geo', 'is_geoip_enabled' => true, 'traffic_ip_mode' => 'off', 'log_archive_max_file_mb' => 10], 200);
        $call('PATCH', "$all/store-down/sentinel", ['is_sentinel_debug_enabled' => true, 'sentinel_push_interval_seconds' => 30], 200);

        // Image scans
        $access('PATCH', 'image-scanning', ['is_image_scan_enabled' => true]);
        $call('PATCH', "$server/image-scanning", [], 400);
        foreach ([['x' => 1], ['is_image_scan_enabled' => 'x'], ['image_scan_memory_mb' => 1000], ['image_scan_memory_mb' => 'a', 'image_scan_cpus' => 'b'], ['image_scan_cpus' => 3, 'image_scan_syft_timeout' => 1, 'image_scan_grype_timeout' => 'x', 'image_rescan_days' => 2]] as $body) {
            $call('PATCH', "$server/image-scanning", $body, 422);
        }
        foreach (['small' => [4096, 2], 'tiny' => [2048, 4]] as $name => [$memory, $cpus]) {
            $call('PATCH', "$all/store-$name/image-scanning", ['image_scan_memory_mb' => $memory, 'image_scan_cpus' => $cpus], 422);
            $call('PATCH', "$all/store-$name/image-scanning", ['image_scan_memory_mb' => 1024, 'image_scan_cpus' => 0.5], 200);
        }
        $call->watchCache(...array_map(fn (string $suffix): string => "image-scan-prepare:{$f->server->id}$suffix", ['', ':failed-step']));
        $call('PATCH', "$server/image-scanning", ['is_image_scan_enabled' => true], 403, 'write');
        $call('PATCH', "$server/image-scanning", ['image_rescan_days' => 14], 200, 'write');
        $call('PATCH', "$server/image-scanning", ['is_image_scan_enabled' => true], 200);
        $call('PATCH', "$server/image-scanning", ['is_image_scan_enabled' => false, 'image_rescan_days' => 0], 200);
        $call('PATCH', "$server/image-scanning", ['is_image_scan_enabled' => '1', 'image_scan_memory_mb' => '8192', 'image_scan_cpus' => '4', 'image_scan_syft_timeout' => 300, 'image_scan_grype_timeout' => 3600, 'image_rescan_days' => 30], 200, 'server');
        foreach ([['image_rescan_days' => 7], ['is_image_scan_enabled' => true]] as $body) {
            $call('PATCH', "$all/store-away/image-scanning", $body, 409);
        }
        $call('PATCH', "$all/store-away/image-scanning", ['is_image_scan_enabled' => false], 200);

        // Log drains
        $access('PATCH', 'log-drains', ['is_logdrain_axiom_enabled' => false], deploy: true);
        $url = "$server/log-drains";
        $call('PATCH', $url, [], 400);
        $input = "[INPUT]\n    Name forward\n    Port 24224\n";
        foreach ([
            ['x' => 1], ['is_logdrain_newrelic_enabled' => 'x', 'is_logdrain_axiom_enabled' => 2, 'is_logdrain_custom_enabled' => [], 'is_logdrain_cloudwatch_enabled' => 'on'],
            ['logdrain_newrelic_license_key' => 'a b', 'logdrain_newrelic_base_uri' => 'nope', 'logdrain_axiom_dataset_name' => 'a/b', 'logdrain_axiom_api_key' => 5, 'logdrain_axiom_domain' => 'a_b.example.com'],
            ['logdrain_cloudwatch_region' => 'frankfurt', 'logdrain_cloudwatch_group' => 'a b', 'logdrain_cloudwatch_stream_prefix' => 'a:b'],
            ['is_logdrain_newrelic_enabled' => true, 'is_logdrain_axiom_enabled' => true], ['is_logdrain_newrelic_enabled' => true], ['is_logdrain_axiom_enabled' => true], ['is_logdrain_custom_enabled' => true], ['is_logdrain_cloudwatch_enabled' => true],
            ['is_logdrain_axiom_enabled' => true, 'logdrain_axiom_dataset_name' => 'web', 'logdrain_axiom_api_key' => ''],
        ] as $body) {
            $call('PATCH', $url, $body, 422);
        }
        foreach ([
            'plain text', "[INPUT\n", "[UPSTREAM]\n", "$input@include /etc/x\n", "{$input}bad:key x\n", "[SERVICE]\n  plugins_file /x\n$input", "{$input}[OUTPUT]\n  Name exec\n", "{$input}[FILTER]\n  name LUA\n", "{$input}[OUTPUT]\n  Name \${X}\n",
            "{$input}[OUTPUT]\n  Name\n", "[OUTPUT]\n  Name stdout\n", "[INPUT]\n  Name exec://x\n", '# only a comment', 5,
        ] as $config) {
            $call('PATCH', $url, ['logdrain_custom_config' => $config], 422);
        }
        foreach ([$input, "@set a=b\n[PARSER]\n", "[PARSER]\n  Name exec\n  Plugins_File x\n"] as $config) {
            $call('PATCH', $url, ['logdrain_custom_config_parser' => $config], 422);
        }
        $call('PATCH', $url, ['logdrain_custom_config_parser' => "[PARSER]\r\n  Name exec\r\n"], 200, 'server');
        $call('PATCH', $url, ['is_logdrain_custom_enabled' => true, 'logdrain_custom_config' => "@SET a=b\n# x\n{$input}[OUTPUT]\n  Name stdout\n  Match *\n"], 200, 'server');
        $call('PATCH', $url, ['is_logdrain_axiom_enabled' => true, 'logdrain_axiom_dataset_name' => 'web', 'logdrain_axiom_api_key' => 'store-key'], 422);
        $call('PATCH', $url, ['is_logdrain_custom_enabled' => false, 'is_logdrain_axiom_enabled' => true, 'logdrain_axiom_dataset_name' => 'web', 'logdrain_axiom_api_key' => 'store-key', 'logdrain_axiom_domain' => 'eu.axiom.example.com'], 200, 'sensitive');
        $call('PATCH', $url, ['logdrain_axiom_api_key' => null], 422);
        $call('PATCH', $url, ['logdrain_axiom_domain' => null], 200);
        $call('PATCH', $url, ['is_logdrain_axiom_enabled' => '0', 'logdrain_axiom_api_key' => '', 'logdrain_axiom_dataset_name' => null], 200);
        $call('PATCH', $url, ['logdrain_custom_config' => null, 'logdrain_custom_config_parser' => null], 200);
        $call('PATCH', $url, ['is_logdrain_cloudwatch_enabled' => 1, 'logdrain_cloudwatch_region' => 'eu-central-1', 'logdrain_cloudwatch_group' => '/coolify/web', 'logdrain_cloudwatch_stream_prefix' => 'a/'], 200);
        $call('PATCH', "$all/store-down/log-drains", ['is_logdrain_newrelic_enabled' => true, 'logdrain_newrelic_license_key' => 'store-license', 'logdrain_newrelic_base_uri' => 'https://log-api.eu.newrelic.com/log/v1'], 200);
        $call('PATCH', "$all/store-drained/log-drains", ['is_logdrain_axiom_enabled' => false, 'is_logdrain_newrelic_enabled' => true], 422);
        $call('PATCH', "$all/store-drained/log-drains", ['is_logdrain_axiom_enabled' => false], 200);
        $call('PATCH', "$all/store-broken/log-drains", ['is_logdrain_axiom_enabled' => true], 422);

        // Proxy restart
        $access('POST', 'proxy/restart', null, deploy: true);
        $call('POST', "$server/proxy/restart", null, 200);
        $call('POST', "$server/proxy/restart", ['x' => 1], 200, 'server');
        $call('POST', "$server/proxy/restart", null, 200, 'deploy');
        $call('POST', "$all/store-down/proxy/restart", null, 400);
    },
];
