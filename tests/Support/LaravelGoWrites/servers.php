<?php

use App\Models\GithubApp;
use App\Models\GithubRunnerConfig;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use Illuminate\Support\Facades\RateLimiter;
use phpseclib3\Crypt\EC;
use Tests\Support\LaravelGoWrites\Support\Calls;

/** Create and update a server. The other files with this prefix cover the actions and the deletion. */
const SERVER_HOST_KEY = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIBx4cGFyaXR5LWhvc3Qta2V5LWZvci10ZXN0cy0wMDAx';

return [
    'fixtures' => function (object $f): void {
        $token = $f->user->createToken('server', ['read', 'write', 'deploy'], teamId: $f->team->id);
        $token->accessToken->update(['scopes' => [['scope' => 'server', 'uuid' => $f->server->uuid]]]);
        $f->tokens['server'] = $token->plainTextToken;
        $f->key = PrivateKey::factory()->create(['team_id' => $f->team->id, 'uuid' => 'store-key', 'name' => 'First']);
        $f->otherKey = PrivateKey::factory()->create(['private_key' => EC::createKey('Ed25519')->toString('OpenSSH'), 'team_id' => $f->other->team->id, 'uuid' => 'other-key', 'name' => 'Other']);
        $f->server->update(['private_key_id' => $f->key->id]);
        $f->secondKey = PrivateKey::factory()->create(['private_key' => EC::createKey('Ed25519')->toString('OpenSSH'), 'team_id' => $f->team->id, 'uuid' => 'store-second-key', 'name' => 'Second']);
        // A server without resources, with a non-root user.
        $f->empty = Server::factory()->create(['uuid' => 'store-empty', 'team_id' => $f->team->id, 'name' => 'empty', 'ip' => '10.0.0.3', 'user' => 'deployer', 'private_key_id' => $f->key->id]);
        $f->empty->settings->update(['is_reachable' => true, 'is_usable' => true]);
        $f->away = Server::factory()->create(['uuid' => 'store-away', 'team_id' => $f->team->id, 'name' => 'away', 'ip' => '10.0.0.4', 'private_key_id' => $f->key->id]);
        $f->away->forceFill(['server_metadata' => ['transfer' => ['status' => 'transferred']]])->save();
        $f->localhost = Server::factory()->create(['id' => 0, 'uuid' => 'root-localhost', 'team_id' => 0, 'name' => 'localhost', 'ip' => 'host.docker.internal', 'private_key_id' => $f->otherKey->id]);
        $f->localhost->settings->update(['is_reachable' => true, 'is_usable' => true]);
        $f->runners = Server::factory()->create(['uuid' => 'store-runners', 'team_id' => $f->team->id, 'name' => 'runners', 'ip' => '10.0.0.5', 'private_key_id' => $f->key->id]);
        $githubApp = GithubApp::forceCreate(['name' => 'runners', 'team_id' => $f->team->id, 'uuid' => 'store-github-app', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'private_key_id' => $f->key->id]);
        GithubRunnerConfig::forceCreate(['github_app_id' => $githubApp->id, 'server_id' => $f->runners->id, 'is_enabled' => true, 'uuid' => 'store-runner-config', 'labels' => ['coolify']]);
    },
    'run' => function (object $f, Calls $call): void {
        $all = '/api/v1/servers';
        $server = "$all/{$f->server->uuid}";
        $empty = "$all/{$f->empty->uuid}";
        $new = ['name' => 'New', 'ip' => '10.1.0.1', 'private_key_uuid' => $f->key->uuid];

        // Access
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'scopedResource' => 403] as $role => $status) {
            $call('POST', $all, $new, $status, $role);
        }
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'foreign' => 404, 'scopedElsewhere' => 403] as $role => $status) {
            $call('PATCH', $server, ['name' => 'Changed'], $status, $role);
        }
        $call('PATCH', "$all/{$f->other->server->uuid}", ['name' => 'Changed'], 404);
        $call('PATCH', "$all/missing", ['name' => 'Changed'], 404);
        $call('PATCH', $server, ['name' => 'Changed'], 403, 'scoped');
        $call('PATCH', $server, ['name' => 'scoped name'], 201, 'server');
        $call('PATCH', $server, ['ip' => '10.1.0.9'], 403, 'server');
        $call('PATCH', $server, ['port' => 2222], 403, 'server');
        $call('PATCH', $server, ['private_key_uuid' => $f->secondKey->uuid], 403, 'server');
        $call('PATCH', $empty, ['name' => 'Changed'], 403, 'server');

        // Validation
        foreach ([
            [], '{"name":', ['x' => 1], ['ip' => ''] + $new, ['ip' => null] + $new, ['ip' => 5] + $new, ['ip' => 'a b'] + $new, ['ip' => '1.2.3.4;id'] + $new, ['ip' => '-host'] + $new,
            ['ip' => '[10.0.0.1]'] + $new, ['ip' => '1.2.3'] + $new + ['port' => 0], ['port' => 65536] + $new, ['port' => 'abc'] + $new, ['port' => 1.5] + $new, ['private_key_uuid' => null] + $new,
            ['private_key_uuid' => 5] + $new, ['name' => null] + $new, ['name' => ''] + $new, ['name' => "a\nb"] + $new, ['name' => 'ab$(id)'] + $new, ['name' => 5] + $new, ['name' => str_repeat('n', 256)] + $new,
            ['description' => '<script>'] + $new, ['description' => 5] + $new, ['user' => 'a b'] + $new, ['user' => '-root'] + $new, ['user' => 5] + $new, ['server_role' => 'x'] + $new, ['server_role' => 5] + $new,
            ['is_build_server' => 'yes'] + $new, ['instant_validate' => 'x'] + $new, ['proxy_type' => 5] + $new, ['team_id' => 0, 'id' => 0] + $new,
            ['is_build_server' => true, 'server_role' => 'both'] + $new, ['is_build_server' => false, 'server_role' => 'build'] + $new,
        ] as $body) {
            $call('POST', $all, $body, $body === [] || is_string($body) ? 400 : 422);
            if (is_string($body) || ! array_intersect_key(['private_key_uuid' => null, 'ip' => null], array_filter((array) $body, fn (mixed $value) => $value === null || $value === ''))) {
                $call('PATCH', $empty, is_array($body) ? array_diff_key($body, array_filter($new, fn (mixed $value, string $key) => ($body[$key] ?? null) === $value, ARRAY_FILTER_USE_BOTH)) : $body, $body === [] || is_string($body) ? 400 : 422);
            }
        }
        foreach (['', 'x', 5, "\n", 'ssh-rsa AAAA', str_repeat('k', 16385)] as $key) {
            $call('POST', $all, $new + ['ssh_host_key' => $key], in_array($key, ['', "\n"], true) ? 201 : 422);
            Server::query()->where('ip', $new['ip'])->get()->each->forceDelete();
        }
        $call('POST', $all, $new + ['proxy_type' => 'apache'], 422);
        $call('POST', $all, ['private_key_uuid' => 'missing'] + $new, 404);
        $call('POST', $all, ['private_key_uuid' => $f->otherKey->uuid] + $new, 404);
        // The address is unique for all teams.
        $call('POST', $all, ['ip' => '10.0.0.2', 'port' => 22] + $new, 400);
        $call('POST', $all, ['ip' => '10.0.0.2 '] + $new, 400);

        // Create
        $call->random(['name'], false);
        $call('POST', $all, ['ip' => '10.1.0.1', 'private_key_uuid' => $f->key->uuid], 201);
        $call->random(['x-none']);
        foreach ([
            ['ip' => '[2001:DB8::1]', 'port' => '2222', 'user' => 'deployer', 'description' => ' Text "é" '],
            ['ip' => 'Host.Example.com', 'user' => null, 'port' => null, 'server_role' => 'build'],
            ['ip' => 'host2.example.com', 'is_build_server' => true, 'proxy_type' => 'none'],
            ['ip' => 'host3.example.com', 'is_build_server' => '0', 'server_role' => 'deployment', 'proxy_type' => 'Caddy'],
            ['ip' => 'host4.example.com', 'instant_validate' => true, 'proxy_type' => ''],
            ['ip' => 'host5.example.com', 'instant_validate' => 0, 'ssh_host_key' => "# comment\n[host5.example.com]:22 ".SERVER_HOST_KEY." extra\r\n".SERVER_HOST_KEY],
            ['ip' => '::ffff:10.0.0.9'],
        ] as $body) {
            $call('POST', $all, $body + $new, 201, 'write');
        }

        // Update
        foreach ([
            ['name' => 'Same'], ['name' => 'Same'], ['description' => null], ['description' => 'Größe'], ['port' => 2200], ['port' => null], ['port' => 22], ['user' => 'root'], ['user' => null], ['user' => 'deployer'],
            ['ip' => '10.0.0.30'], ['ip' => null], ['ip' => '10.0.0.3', 'port' => '22'], ['private_key_uuid' => $f->key->uuid], ['private_key_uuid' => null],
            ['is_terminal_enabled' => false], ['is_terminal_enabled' => null], ['is_terminal_enabled' => '1'], ['wildcard_domain' => 'https://apps.example.com'], ['wildcard_domain' => null],
            ['public_ipv4' => '203.0.113.9', 'public_ipv6' => '2001:DB8:0::5'], ['public_ipv4' => null], ['server_timezone' => 'Europe/Budapest'],
            ['concurrent_builds' => '4', 'dynamic_timeout' => 60, 'deployment_queue_limit' => 5, 'server_disk_usage_notification_threshold' => 90, 'server_disk_usage_check_frequency' => 'daily',
                'server_disk_usage_notification_interval_hours' => 720, 'connection_timeout' => 30, 'backup_compression_cpu_percentage' => 50],
            ['server_role' => 'deployment'], ['is_build_server' => false], ['is_build_server' => true], ['server_role' => 'build'], ['is_build_server' => 0], ['server_role' => 'both'],
            ['instant_validate' => true], ['instant_validate' => true, 'ip' => '10.0.0.31', 'name' => 'moved'],
        ] as $body) {
            $call('PATCH', $empty, $body, 201, 'write');
        }
        // An intended difference: Go tests a new key and stores the host key. The case go_rules checks it.
        $call->differs('ssh', 'rows.server_settings');
        $call('PATCH', $empty, ['private_key_uuid' => $f->secondKey->uuid], 201, 'write');
        $f->empty->settings()->update(['ssh_host_key' => null, 'ssh_host_key_source' => null, 'ssh_host_key_trusted_at' => null]);
        foreach ([
            ['concurrent_builds' => null], ['concurrent_builds' => 0], ['dynamic_timeout' => 0], ['deployment_queue_limit' => 'x'], ['server_disk_usage_notification_threshold' => 101], ['server_disk_usage_check_frequency' => 5],
            ['server_disk_usage_notification_interval_hours' => 721], ['connection_timeout' => 301], ['wildcard_domain' => 'apps'], ['public_ipv4' => '::1'], ['public_ipv6' => '1.1.1.1'],
            ['server_timezone' => 'Mars/Base'], ['server_timezone' => null], ['server_timezone' => ''], ['server_timezone' => 5], ['backup_compression_cpu_percentage' => 30], ['proxy_type' => 'apache'], ['uuid' => 'x'],
        ] as $body) {
            $call('PATCH', $empty, $body, 422);
        }
        $call('PATCH', $empty, ['private_key_uuid' => 'missing'], 404);
        $call('PATCH', $empty, ['ip' => '10.0.0.1'], 400);
        foreach (['* * * * *', '*/5 * * * *', '0 0 30 2 *', '0 0 31 4,6 *', '0 0 29 2 *', '5/2 * * * *', '1-5/2 * * * *', '5-1 * * * *', '0 0 * jan mon', '0 0 * jan,feb *', '0 0 * * 7', '0 0 * * 5-7', '0 0 * * 8', '60 * * * *', '* * * *',
            '* * * * * *', ' 0  0 * * * ', '@daily', '@hourly', 'yearly', 'x', '', '0', '1,2,3 */59 * * *', '*/60 * * * *', '*/0 * * * *', '*//2 * * * *', '? * * * *', '05 1 * * *', '-5 * * * *', '0-59/1 * * * *', '5/1 * * * *', '5/1x * * * *', '1- * * * *'] as $cron) {
            $call('PATCH', $empty, ['server_disk_usage_check_frequency' => $cron], validate_cron_expression($cron) ? 201 : 422);
        }

        // Role and proxy
        $call('PATCH', $server, ['server_role' => 'build'], 422);
        $call('PATCH', "$all/{$f->runners->uuid}", ['server_role' => 'deployment'], 422);
        $call('PATCH', $server, ['proxy_type' => 'caddy'], 403, 'write');
        $call('PATCH', $server, ['proxy_type' => 'caddy'], 201);
        $call('PATCH', $server, ['proxy_type' => 'CADDY'], 201, 'write');
        $f->server->settings->fresh()->update(['is_traffic_analytics_enabled' => true, 'is_sentinel_enabled' => true]);
        $call('PATCH', $server, ['proxy_type' => 'Traefik', 'name' => 'proxy'], 201);
        $call('PATCH', $server, ['proxy_type' => 'none'], 201);
        $f->server->settings->fresh()->update(['is_reachable' => false]);
        $call('PATCH', $server, ['proxy_type' => 'nginx'], 201);

        // Another instance manages this server.
        $away = "$all/{$f->away->uuid}";
        $call('PATCH', $away, ['ip' => '10.0.0.40', 'user' => 'other', 'port' => 23, 'private_key_uuid' => $f->secondKey->uuid], 422);
        $call('PATCH', $away, ['ip' => '10.0.0.4', 'user' => 'root', 'name' => 'archive'], 201);

        // The server that runs Coolify
        $localhost = "$all/{$f->localhost->uuid}";
        $call('PATCH', $localhost, ['public_ipv4' => '203.0.113.1', 'name' => 'coolify host'], 201, 'instance');
        $call('PATCH', $localhost, ['name' => 'x y z'], 404);

        // Coolify Cloud
        config()->set('constants.coolify.self_hosted', false);
        InstanceSettings::query()->update(['server_validation_max_failures_per_team' => 2]);
        RateLimiter::clear('server-validation:team:'.$f->team->id);
        $call('POST', $all, $new, 400);
        $call('PATCH', $empty, ['instant_validate' => true], 201);
        $call('PATCH', $empty, ['instant_validate' => true], 201);
        $call('PATCH', $empty, ['instant_validate' => true], 429);
        config()->set('constants.coolify.self_hosted', true);
    },
];
