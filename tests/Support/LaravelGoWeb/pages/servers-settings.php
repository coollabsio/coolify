<?php

use App\Models\Application;
use App\Models\PrivateKey;
use App\Models\Server;
use Illuminate\Support\Facades\DB;

/** Sends a form of a server page as the Inertia client does. */
function serverForm(LaravelGoWebBrowser $browser, string $path, array $form = [], array $headers = []): LaravelGoWebReply
{
    return $browser->post($path, $form, ['X-Inertia' => 'true', 'X-Requested-With' => 'XMLHttpRequest', 'Content-Type' => 'application/json',
        'X-Inertia-Version' => hash_file('xxh128', getenv('LARAVEL_GO_WEB_DIR').'/public/build/manifest.json'),
        'Referer' => 'http://'.LaravelGoWebLab::HOST.preg_replace('#^(/server/[^/]+/[^/]+).*#', '$1', $path).'?ui=svelte', ...$headers]);
}

/** Sends JSON as the fetch calls of the pages do. */
function serverJson(LaravelGoWebBrowser $browser, string $path, array $form = [], string $method = 'POST'): LaravelGoWebReply
{
    return $browser->send($method, $path, $form, ['X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP'] ?? ''),
        'Accept' => 'application/json', 'X-Requested-With' => 'XMLHttpRequest', 'Content-Type' => 'application/json']);
}

/** @return array{private_key: string, public_key: string} */
function webServerKey(string $type): array
{
    static $pairs = [];

    return $pairs[$type] ??= PrivateKey::generateNewKeyPair($type);
}

const WEB_SERVER_ADVANCED = [
    'serverDiskUsageCheckFrequency' => '0 1 * * *', 'serverDiskUsageNotificationThreshold' => '70', 'serverDiskUsageNotificationIntervalHours' => 12,
    'concurrentBuilds' => 3, 'dynamicTimeout' => 1200, 'deploymentQueueLimit' => 25, 'backupCompressionCpuPercentage' => 50,
];

describe('server settings', function () {
    it('change the layout state', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $uuid = richWebServer();
            $foreign = webServerUuid('Foreign');
            $browser->login($user);
            foreach ([$uuid, $uuid, $uuid, $foreign, 'none'] as $server) {
                serverJson($browser, "/servers/layout/$server/star");
            }
            foreach (['restart', 'stop', 'check', 'start'] as $action) {
                foreach ([$uuid, $foreign] as $server) {
                    serverJson($browser, "/servers/layout/$server/proxy/$action");
                }
            }
        });
    })->with(['owner', 'member', 'granted']);

    it('starts and checks the proxy', function (array $ssh, array $proxy = [], array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($ssh, $proxy, $settings) {
            $uuid = richWebServer([], $settings, $proxy);
            $browser->login();
            foreach (['check', 'start'] as $action) {
                $browser->outside(ssh: $ssh);
                serverJson($browser, "/servers/layout/$uuid/proxy/$action");
            }
        });
    })->with([
        'running' => [[['match' => 'docker inspect', 'stdout' => '{"State":{"Status":"running"}}']]],
        'stopped' => [[['match' => 'docker inspect', 'exit_code' => 1]], ['status' => 'exited', 'force_stop' => true]],
        'port in use' => [[['match' => 'port_conflict|', 'stdout' => 'port_conflict|nginx'], ['match' => 'docker inspect', 'exit_code' => 1]], ['status' => 'exited']],
        'no proxy' => [[], ['type' => 'NONE']],
        'unreachable' => [[], [], ['is_reachable' => false]],
        'connection error' => [[['match' => '', 'stderr' => 'Connection <refused>', 'exit_code' => 255]], ['status' => 'exited']],
    ]);

    it('show the output of an activity to a user who can change its resource', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $uuid = richWebServer();
            $server = Server::where('uuid', $uuid)->sole();
            $lines = json_encode([['type' => 'stdout', 'output' => "second\n", 'order' => 2], ['type' => 'stdout', 'output' => "é first\n", 'order' => 1]], JSON_UNESCAPED_UNICODE);
            $rows = [
                ['properties' => json_encode(['server_uuid' => $uuid, 'team_id' => $server->team_id, 'exitCode' => 0]), 'description' => $lines],
                ['properties' => json_encode(['server_uuid' => $uuid, 'team_id' => (string) $server->team_id]), 'description' => 'no json'],
                ['properties' => json_encode(['server_uuid' => $uuid, 'team_id' => 0]), 'description' => $lines],
                ['properties' => json_encode(['server_uuid' => $uuid]), 'description' => $lines],
                ['properties' => json_encode(['server_uuid' => webServerUuid('Foreign'), 'team_id' => Server::where('name', 'Foreign')->value('team_id')]), 'description' => $lines],
                ['properties' => json_encode(['type_uuid' => DB::table('services')->value('uuid'), 'team_id' => $server->team_id, 'exitCode' => 1]), 'description' => $lines],
                ['properties' => '{}', 'description' => $lines, 'subject_type' => Server::class, 'subject_id' => $server->id],
                ['properties' => '{}', 'description' => $lines, 'subject_type' => Application::class, 'subject_id' => DB::table('applications')->min('id')],
                ['properties' => '{}', 'description' => $lines],
            ];
            foreach ($rows as $i => $row) {
                DB::table('activity_log')->insert(['id' => 9000 + $i, 'log_name' => 'default', ...$row, 'created_at' => now(), 'updated_at' => now()]);
            }
            $browser->login($user);
            foreach ([...array_keys($rows), 99] as $i) {
                $browser->get("/servers/layout/$uuid/activity/".(9000 + $i), ['Accept' => 'application/json']);
            }
        });
    })->with(['owner', 'member', 'granted']);

    it('save forms for an admin only', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $uuid = richWebServer();
            DB::table('server_settings')->where('server_id', Server::where('name', 'node 2')->value('id'))->update(['is_swarm_worker' => true]);
            accountLogin($browser, $user);
            foreach ([$uuid, webServerUuid('Foreign')] as $server) {
                serverForm($browser, "/server/$server/swarm", ['isSwarmManager' => true, 'isSwarmWorker' => false]);
                serverForm($browser, "/server/$server/advanced", WEB_SERVER_ADVANCED);
                serverForm($browser, "/server/$server/metrics/settings", ['sentinelMetricsRefreshRateSeconds' => 7, 'sentinelMetricsHistoryDays' => '9', 'sentinelPushIntervalSeconds' => 70]);
                serverForm($browser, "/server/$server/metrics/toggle");
                serverForm($browser, "/server/$server/log-drains", ['selectedLogDrainType' => 'axiom', 'logDrainConfig' => ['axiom' => ['api_key' => 'k', 'dataset_name' => 'd']]]);
                serverForm($browser, "/server/$server/log-drains/instant", ['selectedLogDrainType' => 'axiom', 'logDrainConfig' => []]);
                serverForm($browser, "/server/$server/cloud-provider-token/validate");
            }
        });
    })->with(['owner', 'member', 'granted', 'guarded']);

    it('refuse wrong values and keep the form', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $uuid = richWebServer([], ['is_sentinel_enabled' => true]);
            $browser->login();
            serverForm($browser, "/server/$uuid/swarm", ['isSwarmManager' => true, 'isSwarmWorker' => false]);
            serverForm($browser, "/server/$uuid/swarm", ['isSwarmManager' => 'x']);
            serverForm($browser, "/server/$uuid/advanced", ['concurrentBuilds' => 0, 'dynamicTimeout' => 'a', 'serverDiskUsageNotificationThreshold' => ['x'], ...array_slice(WEB_SERVER_ADVANCED, 0, 1)]);
            serverForm($browser, "/server/$uuid/advanced", ['serverDiskUsageCheckFrequency' => 'every <now>', 'concurrentBuilds' => 9] + WEB_SERVER_ADVANCED);
            serverForm($browser, "/server/$uuid/advanced", ['serverDiskUsageCheckFrequency' => ''] + WEB_SERVER_ADVANCED);
            serverForm($browser, "/server/$uuid/advanced", WEB_SERVER_ADVANCED);
            serverForm($browser, "/server/$uuid/advanced", WEB_SERVER_ADVANCED);
            serverForm($browser, "/server/$uuid/metrics/settings", ['sentinelMetricsRefreshRateSeconds' => 0, 'sentinelPushIntervalSeconds' => 9]);
            serverForm($browser, "/server/$uuid/advanced", WEB_SERVER_ADVANCED, ['X-XSRF-TOKEN' => 'wrong']);
        });
    });

    it('switch metrics', function (array $settings, array $ssh = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($settings, $ssh) {
            $uuid = richWebServer([], $settings);
            $browser->outside(ssh: $ssh)->login();
            serverForm($browser, "/server/$uuid/metrics/toggle");
            roundSentinelExpiry($browser);
        });
    })->with([
        'off' => [['is_metrics_enabled' => true, 'is_sentinel_enabled' => true]],
        'off on a build server' => [['is_metrics_enabled' => true, 'is_sentinel_enabled' => true, 'server_role' => 'build']],
        'off on a build server with Sentinel' => [['is_metrics_enabled' => true, 'is_sentinel_enabled' => true, 'server_role' => 'build', 'is_build_server_sentinel_enabled' => true]],
        'on without Sentinel' => [['is_metrics_enabled' => false, 'server_role' => 'build']],
        'on' => [['is_metrics_enabled' => false, 'is_sentinel_enabled' => true]],
        'on while Sentinel was off' => [['is_metrics_enabled' => false, 'is_sentinel_enabled' => false]],
        'on on a server that fails' => [['is_metrics_enabled' => false, 'is_sentinel_enabled' => true], [['match' => 'docker run', 'stderr' => 'no <space>', 'exit_code' => 1]]],
    ]);

    it('save and stop log drains', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $uuid = richWebServer([], ['logdrain_type' => 'axiom']);
            $browser->login();
            $all = [
                'newrelic' => ['license_key' => 'abc', 'base_uri' => 'https://log-api.eu.newrelic.com/log/v1'],
                'axiom' => ['api_key' => 'key', 'dataset_name' => 'logs', 'domain' => 'eu.axiom.co'],
                'cloudwatch' => ['region' => 'eu-west-1', 'group' => '/coolify', 'stream_prefix' => ''],
                'custom' => ['config' => "[INPUT]\nName forward\n", 'parser_config' => ''],
            ];
            serverForm($browser, "/server/$uuid/log-drains", ['selectedLogDrainType' => 'custom', 'logDrainConfig' => $all]);
            serverForm($browser, "/server/$uuid/log-drains", ['selectedLogDrainType' => 'nope', 'logDrainConfig' => ['newrelic' => ['license_key' => 'a b', 'base_uri' => 'x'], 'axiom' => ['domain' => '-'], 'custom' => ['config' => '[INPUT]', 'parser_config' => '[INPUT]'], 'cloudwatch' => ['region' => 'x']]]);
            serverForm($browser, "/server/$uuid/log-drains/instant", ['selectedLogDrainType' => 'custom', 'type' => 'newrelic', 'logDrainConfig' => []]);
            serverForm($browser, "/server/$uuid/log-drains/instant", ['type' => 'nope', 'logDrainConfig' => $all]);
            serverForm($browser, "/server/$uuid/log-drains/instant", ['type' => 'axiom', 'logDrainConfig' => $all]);
            serverForm($browser, "/server/$uuid/log-drains", ['logDrainConfig' => []]);
        });
    });

    it('start log drains', function (string $type, array $outside = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type, $outside) {
            $uuid = richWebServer([], ['logdrain_type' => 'cloudwatch']);
            $browser->outside(ssh: $outside)->login();
            serverForm($browser, "/server/$uuid/log-drains/instant", ['type' => $type, 'logDrainConfig' => [
                'newrelic' => ['license_key' => 'abc', 'base_uri' => 'https://log-api.eu.newrelic.com/log/v1'],
                'axiom' => ['api_key' => 'key', 'dataset_name' => 'logs'],
                'cloudwatch' => ['region' => 'eu-west-1', 'group' => '/coolify'],
                'custom' => ['config' => "[INPUT]\nName forward\n"],
            ]]);
            serverForm($browser, "/server/$uuid/log-drains/instant", ['type' => $type, 'logDrainConfig' => []]);
        });
    })->with([
        'New Relic' => ['newrelic'], 'Axiom' => ['axiom'], 'CloudWatch' => ['cloudwatch'], 'custom' => ['custom'],
        'on a server that fails' => ['axiom', [['match' => 'docker compose', 'stderr' => 'no <space>', 'exit_code' => 1]]],
    ]);
});

describe('server keys', function () {
    it('use and check a private key', function (string $user, array $server = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $server) {
            $uuid = richWebServer($server);
            $team = Server::where('uuid', $uuid)->value('team_id');
            foreach ([$team, Server::where('name', 'Foreign')->value('team_id')] as $i => $owner) {
                DB::table('private_keys')->insert(['id' => 800 + $i, 'uuid' => "key-$i", 'name' => "Key $i", 'private_key' => encrypt(webServerKey('ed25519')['private_key'], false), 'team_id' => $owner, 'is_git_related' => false, 'created_at' => now(), 'updated_at' => now()]);
            }
            $browser->login($user);
            foreach ([801, 'x', null] as $id) {
                serverForm($browser, "/server/$uuid/private-key/use", ['privateKeyId' => $id]);
            }
            $browser->outside(ssh: [['match' => 'ls /', 'stderr' => 'Permission <denied>', 'exit_code' => 255]]);
            serverForm($browser, "/server/$uuid/private-key/use", ['privateKeyId' => 800]);
            serverForm($browser, "/server/$uuid/private-key/check");
            withoutConnectionControl($lab);
            $browser->outside();
            serverForm($browser, "/server/$uuid/private-key/use", ['privateKeyId' => '800']);
            serverForm($browser, "/server/$uuid/private-key/check");
            serverForm($browser, '/server/'.webServerUuid('Foreign').'/private-key/check');
            withoutConnectionControl($lab);
        });
    })->with(['owner' => ['owner'], 'member' => ['member'], 'transferred' => ['owner', ['server_metadata' => '{"transfer":{"status":"transferred"}}']]]);

    it('create a private key', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $uuid = richWebServer();
            $team = Server::where('uuid', $uuid)->value('team_id');
            $browser->login($user);
            $key = webServerKey('ed25519')['private_key'];
            foreach ([$key, 'x', null, ['x']] as $value) {
                serverJson($browser, "/server/$uuid/private-key/inspect", ['value' => $value]);
            }
            serverForm($browser, "/server/$uuid/private-key", ['name' => '<b>', 'description' => '', 'value' => '', 'teamId' => $team]);
            serverForm($browser, "/server/$uuid/private-key", ['name' => 'Pasted', 'value' => $key, 'teamId' => 999]);
            serverForm($browser, "/server/$uuid/private-key", ['name' => 'Pasted', 'value' => 'no key', 'teamId' => $team]);
            serverForm($browser, "/server/$uuid/private-key", ['name' => 'Pasted', 'description' => 'By hand', 'value' => "  $key", 'teamId' => (string) $team]);
            serverForm($browser, "/server/$uuid/private-key", ['name' => 'Twice', 'value' => $key, 'teamId' => $team]);
        });
    })->with(['owner', 'member', 'granted']);

    it('generate a private key', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $uuid = richWebServer();
            $browser->login($user);
            $browser->random(['copyPublicKey', 'publicKey', 'fingerprint', 'private_key', 'private_key_name', 'name'], sameLength: false);
            foreach (['ed25519', 'rsa', 'dsa', null] as $type) {
                serverForm($browser, "/server/$uuid/private-key/generate", ['type' => $type]);
            }
            // PHP reads the keys without an order.
            foreach ($browser->log as $reply) {
                $keys = data_get($reply, 'body.page.props.privateKeys');
                $keys === null || data_set($reply, 'body.page.props.privateKeys', collect($keys)->sortBy('id')->values()->all());
            }
        });
    })->with(['owner', 'member']);
});

describe('server cloud tokens', function () {
    it('use, check and create a token', function (string $user, string $provider, string $column, int|string $id) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $provider, $column, $id) {
            $uuid = richWebServer([$column => $id]);
            $team = Server::where('uuid', $uuid)->value('team_id');
            foreach ([$team, Server::where('name', 'Foreign')->value('team_id')] as $i => $owner) {
                DB::table('cloud_provider_tokens')->insert(['id' => 700 + $i, 'uuid' => "token-$i", 'name' => "Token $i", 'token' => encrypt("t$i", false), 'team_id' => $owner, 'provider' => $provider, 'created_at' => now(), 'updated_at' => now()]);
            }
            $browser->login($user);
            $path = "/server/$uuid/cloud-provider-token";
            serverForm($browser, "$path/validate");
            foreach ([701, 'x', 700] as $token) {
                serverForm($browser, "$path/use", ['tokenId' => $token]);
            }
            $browser->outside(http: [['match' => (string) $id, 'status' => 404], ['match' => 'GET', 'body' => []]]);
            serverForm($browser, "$path/use", ['tokenId' => 700]);
            $browser->outside(http: [['match' => 'GET', 'body' => []]]);
            serverForm($browser, "$path/use", ['tokenId' => 700]);
            serverForm($browser, "$path/validate");
            foreach ([['name' => 'New'], ['name' => 'New', 'token' => 'abc', 'teamId' => 999], ['name' => 'New', 'token' => 'abc', 'description' => ' Text ', 'teamId' => $team]] as $form) {
                serverForm($browser, "$path/tokens", $form);
            }
            $browser->outside(http: [['match' => 'GET', 'status' => 401]]);
            serverForm($browser, "$path/tokens", ['name' => 'New', 'token' => 'abc', 'teamId' => $team]);
            serverForm($browser, "$path/validate");
        });
    })->with([
        'Hetzner' => ['owner', 'hetzner', 'hetzner_server_id', 42], 'Vultr' => ['owner', 'vultr', 'vultr_instance_id', 'abc-1'],
        'DigitalOcean' => ['owner', 'digitalocean', 'digitalocean_droplet_id', 43], 'Hostinger' => ['owner', 'hostinger', 'hostinger_virtual_machine_id', 44],
        'member' => ['member', 'hetzner', 'hetzner_server_id', 42],
    ]);
});
