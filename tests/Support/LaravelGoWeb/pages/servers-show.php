<?php

use App\Models\Server;
use Illuminate\Support\Facades\DB;

const WEB_SERVER_GENERAL = ['name' => 'Node 10', 'description' => null, 'ip' => '10.0.0.10', 'user' => 'root', 'port' => '22', 'connectionTimeout' => 10,
    'serverTimezone' => 'UTC', 'wildcardDomain' => null, 'publicIpv4' => null, 'publicIpv6' => null];

/** The provider replies that a server page asks for. */
const WEB_SERVER_CLOUD = [
    'hetzner' => ['match' => 'GET https://api.hetzner.cloud/v1/servers/42', 'body' => ['server' => ['id' => 42, 'name' => 'web-1', 'status' => 'off', 'public_net' => ['ipv4' => ['ip' => '192.0.2.4']]]]],
    'digitalocean' => ['match' => 'GET https://api.digitalocean.com/v2/droplets/42', 'body' => ['droplet' => ['id' => 42, 'name' => 'web-2', 'status' => 'active', 'networks' => ['v4' => [['type' => 'public', 'ip_address' => '192.0.2.5']]]]]],
    'vultr' => ['match' => 'GET https://api.vultr.com/v2/instances/42', 'body' => ['instance' => ['id' => '42', 'label' => 'web-3', 'status' => 'active', 'power_status' => 'stopped', 'main_ip' => '192.0.2.6']]],
    'hostinger' => ['match' => 'virtual-machines/42', 'body' => ['id' => 42, 'hostname' => 'web-4', 'state' => 'running', 'ipv4' => [['address' => '192.0.2.7']]]],
];

/** Gives "Node 10" a token of the provider and links it. The token is on the team of the server. */
function webServerAtProvider(string $provider, array $server = []): string
{
    $column = ['hetzner' => 'hetzner_server_id', 'digitalocean' => 'digitalocean_droplet_id', 'vultr' => 'vultr_instance_id', 'hostinger' => 'hostinger_virtual_machine_id'][$provider];
    $token = DB::table('cloud_provider_tokens')->insertGetId(['uuid' => "token-$provider", 'name' => "Token $provider", 'token' => encrypt("secret-$provider", false),
        'team_id' => Server::where('name', 'Node 10')->value('team_id'), 'provider' => $provider, 'created_at' => now(), 'updated_at' => now()]);

    return richWebServer([$column => 42, 'cloud_provider_token_id' => $token, ...$server]);
}

describe('server general', function () {
    it('show the page', function (string $user, array $server = [], array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $server, $settings) {
            $uuid = richWebServer($server, $settings);
            DB::table('cloud_provider_tokens')->insert(['uuid' => 'token-0', 'name' => 'Vultr key', 'token' => encrypt('t', false), 'team_id' => Server::where('uuid', $uuid)->value('team_id'), 'provider' => 'vultr', 'created_at' => now(), 'updated_at' => now()]);
            $browser->login($user);
            foreach ([$uuid, webServerUuid('Foreign'), 'none'] as $target) {
                $browser->visit("/server/$target");
            }
        });
    })->with([
        'owner' => ['owner'], 'member' => ['member'], 'granted' => ['granted'], 'root' => ['root'],
        'localhost' => ['owner', ['ip' => 'host.docker.internal']],
        'hardware' => ['owner', ['hetzner_server_id' => 4, 'hetzner_server_status' => 'running', 'is_validating' => true,
            'server_metadata' => '{"os":"Debian 13","arch":"x86_64","kernel":"6.1","cpus":8,"memory_bytes":16777216000,"uptime_since":null,"gpus":[{"index":0,"name":"RTX","memory_mb":24576,"uuid":"GPU-1"},{"index":1,"memory_mb":8000}],"nvidia_container_toolkit":true}'],
            ['docker_version' => '28.0.1', 'server_role' => 'build', 'force_disabled' => true]],
        'no GPU' => ['owner', ['server_metadata' => '{"os":"Debian 13","gpus":[]}']],
        'validation error' => ['owner', ['validation_logs' => 'Not <b>reachable</b>.<br>See <a href="https://coolify.io" class="text-black x">docs</a><a href="javascript:x">y</a><div class="text-error">Error: a &lt; b <script>x</script><p>c</p></div>']],
        'transferred' => ['owner', ['server_metadata' => '{"transfer":{"status":"transferred","target_instance_url":"https://b.example.com","transferred_at":"2026-01-01T13:05:00+00:00"}}']],
    ]);

    it('save the form', function (string $user, array $server = [], array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $server, $settings) {
            $uuid = richWebServer($server, $settings);
            $browser->login($user);
            foreach ([
                [], ['name' => 'Renamed', 'description' => 'Text', 'wildcardDomain' => 'https://example.com', 'publicIpv4' => '192.0.2.1', 'publicIpv6' => '2001:db8::1', 'serverTimezone' => 'Europe/Berlin', 'connectionTimeout' => '30'],
                ['name' => '', 'ip' => 'a b', 'port' => 0], ['user' => 'a;b'], ['serverTimezone' => 'Mars/One', 'name' => 'Kept'],
                ['ip' => '10.0.0.11', 'port' => 2222, 'user' => 'deploy'], ['ip' => (string) DB::table('servers')->where('name', 'Foreign')->value('ip')], ['description' => ['x']],
            ] as $change) {
                serverJson($browser, "/server/$uuid/general/save", ['form' => $change + WEB_SERVER_GENERAL]);
            }
            serverJson($browser, "/server/$uuid/general/save");
            serverJson($browser, '/server/'.webServerUuid('Foreign').'/general/save', ['form' => WEB_SERVER_GENERAL]);
        });
    })->with([
        'owner' => ['owner'], 'member' => ['member'], 'transferred' => ['owner', ['server_metadata' => '{"transfer":{"status":"transferred"}}']],
        'localhost' => ['owner', ['ip' => 'host.docker.internal']], 'old description' => ['owner', ['description' => 'a <b>']],
    ]);

    it('change the role', function (string $user, string $name) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $name) {
            richWebServer();
            DB::table('servers')->where('name', $name)->update(['ip' => '10.0.0.10']);
            DB::table('server_settings')->where('server_id', Server::where('name', $name)->value('id'))->update(['is_metrics_enabled' => true, 'is_sentinel_enabled' => true]);
            $uuid = webServerUuid($name);
            $browser->login($user);
            foreach ([['role' => 'x'], [], ['role' => 'deployment'], ['role' => 'both'], ['role' => 'both', 'confirmed' => true], ['role' => 'build'], ['role' => 'build', 'form' => ['name' => '']]] as $input) {
                serverJson($browser, "/server/$uuid/general/role", $input + ['form' => ['name' => $name] + WEB_SERVER_GENERAL]);
            }
        });
    })->with([['owner', 'Node 10'], ['owner', 'node 2'], ['member', 'Node 10']]);

    it('check a confirmed role like an unconfirmed one', function (string $role, bool $runners, bool $confirmed, bool $saved) {
        // An intended difference: Go checks the role for each request.
        inGo(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($role, $runners, $confirmed, $saved) {
            $uuid = richWebServer(settings: ['server_role' => 'deployment']);
            $server = Server::where('uuid', $uuid)->value('id');
            if ($runners) {
                sourceApp($lab, 'github', sourceRegistered($lab));
                DB::table('server_settings')->where('server_id', $server)->update(['server_role' => 'both']);
                DB::table('github_runner_configs')->insert(['uuid' => 'runner-config', 'server_id' => $server, 'github_app_id' => runnerApp('github-one'), 'is_enabled' => true, 'labels' => '[]', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
            }
            $stored = fn () => DB::table('server_settings')->where('server_id', $server)->value('server_role');
            $before = $stored();
            $browser->login();
            $reply = serverJson($browser, "/server/$uuid/general/role", ['role' => $role, 'confirmed' => $confirmed, 'form' => ['name' => 'Node 10'] + WEB_SERVER_GENERAL]);
            expect($reply->status)->toBe(200)->and($stored())->toBe($saved ? $role : $before);
        });
    })->with([
        'build with resources' => ['build', false, false, false], 'confirmed build with resources' => ['build', false, true, false],
        'confirmed deployment with runners' => ['deployment', true, true, false],
        'both' => ['both', false, false, false], 'confirmed both' => ['both', false, true, true],
    ]);

    it('validate step by step', function (array $steps, array $ssh, array $server = [], array $settings = [], string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($steps, $ssh, $server, $settings, $user) {
            $uuid = richWebServer(['validation_logs' => 'old', ...$server], $settings, ['status' => 'exited']);
            $browser->random(['ssl_certificate', 'ssl_private_key'], sameLength: false)->random(['valid_until'])->login($user);
            serverJson($browser, "/server/$uuid/general/validate");
            foreach ($steps as $step) {
                $browser->outside(ssh: $ssh);
                serverJson($browser, "/server/$uuid/general/validation-step", (array) $step);
            }
        });
    })->with([
        'valid' => [[['step' => 'connection'], ['step' => 'os'], ['step' => 'prerequisites'], ['step' => 'docker'], ['step' => 'version'], ['step' => 'os']], [
            ['match' => 'cat /etc/os-release', 'stdout' => "ID=debian\nVERSION_ID=13\n"], ['match' => 'command -v docker', 'stdout' => '/usr/bin/docker'],
            ['match' => 'docker version --format json', 'stdout' => '{"Server":{"Version":"28.1.0"}}'], ['match' => 'docker compose version', 'stdout' => '2.30.0'],
        ]],
        'not connected' => [[['step' => 'os'], ['step' => 'x'], [], ['step' => 'connection', 'tries' => 9]], []],
        'unreachable' => [[['step' => 'connection'], ['step' => 'os']], [['match' => 'ls /', 'stderr' => 'Permission <denied>', 'exit_code' => 255]], [], ['is_reachable' => true]],
        'other system' => [[['step' => 'connection'], ['step' => 'os']], [['match' => 'cat /etc/os-release', 'stdout' => 'ID=beos']]],
        'installs' => [[['step' => 'connection'], ['step' => 'prerequisites'], ['step' => 'prerequisites', 'tries' => 3], ['step' => 'docker', 'tries' => 1], ['step' => 'docker', 'tries' => 3], ['step' => 'version']], [
            ['match' => 'cat /etc/os-release', 'stdout' => "ID=ubuntu\n"], ['match' => 'command -v', 'exit_code' => 1], ['match' => 'docker', 'exit_code' => 1],
        ]],
        'old Docker' => [[['step' => 'connection'], ['step' => 'version']], [['match' => 'docker version --format json', 'stdout' => '{"Server":{"Version":"20.10.0"}}']], ['user' => 'deploy']],
        'Swarm' => [[['step' => 'connection'], ['step' => 'version']], [['match' => 'docker info', 'stdout' => ' Swarm: active']], [], ['is_swarm_manager' => true]],
        'transferred' => [[['step' => 'connection']], [], ['server_metadata' => '{"transfer":{"status":"transferred"}}']],
        'member' => [[['step' => 'connection']], [], [], [], 'member'],
        'new server' => [[['step' => 'connection'], ['step' => 'os']], [['match' => 'ls /', 'stderr' => 'no', 'exit_code' => 255]], ['proxy' => '{}']],
    ]);

    it('ask the provider', function (string $provider, array $server = [], array $http = [], string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($provider, $server, $http, $user) {
            $uuid = webServerAtProvider($provider, $server);
            $browser->login($user);
            $browser->visit("/server/$uuid");
            $browser->outside(http: [...$http, ...array_map(fn (string $path): array => ['match' => "POST $path", 'optional' => true, 'status' => 201, 'body' => ['action' => ['id' => 1, 'status' => 'running']]],
                ['https://api.hetzner.cloud/v1/servers/42/actions/poweron', 'https://api.digitalocean.com/v2/droplets/42/actions', 'https://api.vultr.com/v2/instances/42/start']), WEB_SERVER_CLOUD[$provider]]);
            serverJson($browser, "/server/$uuid/general/provider/status");
            serverJson($browser, "/server/$uuid/general/provider/status", ['manual' => true]);
            serverJson($browser, "/server/$uuid/general/metadata");
            $powered = serverJson($browser, "/server/$uuid/general/provider/power-on");
            expect(str_contains($powered->body, '"success"'))->toBe($user === 'owner' && ! str_contains($server['server_metadata'] ?? '', 'transferred'));
            serverJson($browser, "/server/$uuid/general/validate");
            serverJson($browser, "/server/$uuid/general/validation-step", ['step' => 'connection']);
        });
    })->with([
        ['hetzner'], ['digitalocean'], ['vultr'], ['hostinger'], ['hetzner', ['ip' => '1.2.3.4']], ['vultr', [], [], 'member'],
        ['hetzner', [], [['match' => 'GET https://api.hetzner.cloud', 'status' => 401, 'body' => ['error' => ['code' => 'unauthorized', 'message' => 'unable <to> authenticate']]]]],
        ['digitalocean', [], [['match' => 'GET https://api.digitalocean.com', 'status' => 404, 'body' => ['id' => 'not_found', 'message' => 'gone']]]],
        ['vultr', ['server_metadata' => '{"transfer":{"status":"transferred"}}']],
    ]);

    it('find and link a provider server', function (string $provider, string $user = 'owner', array $server = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($provider, $user, $server) {
            $uuid = webServerAtProvider($provider, ['hetzner_server_id' => null, 'digitalocean_droplet_id' => null, 'vultr_instance_id' => null, 'hostinger_virtual_machine_id' => null, ...$server]);
            $token = DB::table('cloud_provider_tokens')->value('id');
            $browser->login($user);
            $browser->outside(http: [WEB_SERVER_CLOUD[$provider]]);
            foreach ([['provider' => 'x'], ['provider' => $provider], ['provider' => $provider, 'byId' => true], ['provider' => $provider, 'token' => $token, 'byId' => true],
                ['provider' => $provider, 'token' => 999], ['provider' => $provider, 'token' => $token, 'byId' => true, 'id' => ' 42 ']] as $input) {
                serverJson($browser, "/server/$uuid/general/provider/search", $input);
            }
            foreach ([['provider' => $provider], ['provider' => $provider, 'id' => '42'], ['provider' => $provider, 'id' => '42', 'token' => $token]] as $input) {
                serverJson($browser, "/server/$uuid/general/provider/link", $input);
            }
            serverJson($browser, '/server/'.webServerUuid('Foreign').'/general/provider/link', ['provider' => $provider, 'id' => '42', 'token' => $token]);
        });
    })->with([['hetzner'], ['digitalocean'], ['vultr'], ['hostinger'], ['hetzner', 'member'], ['vultr', 'owner', ['server_metadata' => '{"transfer":{"status":"transferred"}}']]]);

    it('check localhost and read the details', function (array $ssh, string $user = 'owner', array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($ssh, $user, $settings) {
            $uuid = richWebServer(settings: $settings);
            $browser->login($user);
            $browser->outside(ssh: $ssh);
            serverJson($browser, "/server/$uuid/general/check-localhost", ['form' => WEB_SERVER_GENERAL]);
            serverJson($browser, "/server/$uuid/general/check-localhost", ['form' => ['name' => '']]);
            // Other details, because the audit entry otherwise depends on the second in which they are read.
            $browser->outside(ssh: json_decode(str_replace('CPUS---\\n4', 'CPUS---\\n8', json_encode($ssh)), true));
            serverJson($browser, "/server/$uuid/general/metadata");
        });
    })->with([
        'reachable' => [[['match' => 'PRETTY_NAME', 'stdout' => "---PRETTY_NAME---\nDebian 13\n---ARCH---\nx86_64\n---CPUS---\n4\n---MEMORY---\n8000000000\n---DOCKER---\n28.0.0\n---GPUS---\n"]]],
        'unreachable' => [[['match' => '', 'stderr' => 'no route', 'exit_code' => 255]]],
        'not validated' => [[], 'owner', ['is_reachable' => false]],
        'member' => [[], 'member'],
    ]);
});

const WEB_SERVER_FINISH = ['transfer' => ['status' => 'claimed', 'finish' => ['started_at' => '2026-01-01T00:00:00+00:00', 'finished_at' => null, 'last_checked_at' => '2026-01-01T09:30:00+00:00', 'items' => [
    ['key' => 'server_connection:server', 'type' => 'server_connection', 'subject' => 'server', 'label' => 'Connection', 'status' => 'pending', 'message' => null, 'hint' => 'h', 'error' => null, 'details' => []],
    ['key' => 'sentinel:server', 'type' => 'sentinel', 'subject' => 'server', 'label' => 'Sentinel', 'status' => 'action', 'message' => 'No data', 'error' => 'e'],
    ['key' => 'previous_ssh_key:server', 'type' => 'previous_ssh_key', 'subject' => 'server', 'label' => 'Key', 'status' => 'pending', 'link' => '/server/x/private-key', 'link_label' => 'Open private key'],
    ['key' => 'project_config:x', 'type' => 'project_config', 'subject' => 'x', 'label' => 'coolify.json', 'status' => 'pending', 'link' => '//evil.example.com'],
    ['key' => 'dns_record:x', 'type' => 'dns_record', 'subject' => 'x', 'label' => 'DNS', 'status' => 'unchecked', 'details' => [['label' => 'A', 'value' => 'B']]],
    ['key' => 'github_runners:x', 'type' => 'github_runners', 'subject' => 'x', 'label' => 'Runners', 'status' => 'done', 'message' => 'Marked'],
]]]];

describe('server transfer', function () {
    it('finish a transfer', function (string $user, array $finish = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $finish) {
            $uuid = richWebServer(['server_metadata' => json_encode(array_replace_recursive(WEB_SERVER_FINISH, ['transfer' => ['finish' => $finish]]))]);
            $browser->login($user);
            $browser->visit("/server/$uuid");
            foreach (['refresh' => [[]], 'check-all' => [[]], 'step' => [
                [], ['action' => 'check', 'key' => 'server_connection:server'], ['action' => 'check', 'key' => 'sentinel:server'], ['action' => 'check', 'key' => 'nothing'], ['action' => 'check', 'key' => 'project_config:x'],
                ['action' => 'fix', 'key' => 'sentinel:server'], ['action' => 'fix', 'key' => 'project_config:x'], ['action' => 'fix', 'key' => 'dns_record:x'], ['action' => 'done', 'key' => 'previous_ssh_key:server'],
            ], 'finish' => [[], []]] as $action => $forms) {
                foreach ($forms as $form) {
                    if ($action === 'step') {
                        // Otherwise a second check in the same second changes nothing and has no audit entry.
                        DB::update("UPDATE servers SET server_metadata=jsonb_set(server_metadata::jsonb,'{transfer,finish,last_checked_at}','\"2026-01-01T09:30:00+00:00\"')::json WHERE uuid=?", [$uuid]);
                    }
                    if ($action === 'finish') {
                        // The same holds for a second finish in the same second as the first.
                        DB::update("UPDATE servers SET server_metadata=jsonb_set(server_metadata::jsonb,'{transfer,finish,finished_at}','\"2026-01-01T09:30:00+00:00\"')::json WHERE uuid=? AND server_metadata::jsonb #>> '{transfer,finish,finished_at}' IS NOT NULL", [$uuid]);
                    }
                    serverJson($browser, "/server/$uuid/transfer-finish/$action", $form);
                }
            }
            serverJson($browser, '/server/'.webServerUuid('Foreign').'/transfer-finish/refresh');
        });
    })->with(['owner' => ['owner'], 'member' => ['member'], 'just checked' => ['owner', ['last_checked_at' => '2036-01-01T00:00:00+00:00']]]);

    it('show the transfer', function (string $user, array $metadata = [], array $server = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $metadata, $server) {
            $uuid = richWebServer(['server_metadata' => json_encode($metadata), ...$server]);
            $browser->login($user);
            foreach ([$uuid, webServerUuid('Foreign'), 'none'] as $target) {
                $browser->visit("/server/$target/transfer");
                $browser->get("/servers/transfer-status/$target", ['Accept' => 'application/json']);
            }
        });
    })->with([
        'owner' => ['owner'], 'member' => ['member'], 'granted' => ['granted'],
        'running' => ['owner', ['migration' => ['status' => 'running', 'phase' => 'export', 'target_url' => 'https://b.example.com', 'log' => [['at' => '2026-01-01T10:11:12+00:00', 'level' => 'info', 'message' => 'Started']]]]],
        'finished' => ['owner', ['transfer' => ['status' => 'transferred', 'export_id' => 'e1', 'target_instance_url' => 'https://93.184.216.34', 'transfer_back' => ['requested_at' => '2026-01-02T10:11:12+00:00', 'from' => 'https://b.example.com']],
            'migration' => ['status' => 'succeeded', 'target_server_url' => 'https://b.example.com/server/x', 'checklist' => ['Change URL', 4], 'warnings' => ['w', null]]]],
        'conflict' => ['owner', ['transfer' => ['target_instance_url' => 'javascript:x', 'owner_marker_conflict' => ['instance_url' => 'https://c.example.com']], 'migration' => ['status' => 'failed', 'error' => 'x', 'target_server_url' => 'javascript:x']]],
    ]);

    it('start a transfer', function (string $user, array $form, array $http = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form, $http) {
            $uuid = richWebServer();
            $browser->random(['time'])->login($user);
            $browser->outside(http: $http);
            serverForm($browser, "/server/$uuid/transfer/migrate", $form + ['managerUrl' => 'm', 'thisInstanceUrl' => 't', 'lastWarnings' => ['old', 3]]);
            expect(DB::table('audit_events')->where('event', 'ui.server.migrate')->count())->toBe($http !== [] && ! isset($http[0]['status']) ? 1 : 0);
        });
    })->with([
        'no address' => ['owner', ['targetUrl' => '', 'targetToken' => 'x']], 'http' => ['owner', ['targetUrl' => 'http://192.0.2.10', 'targetToken' => 'x']],
        'no token' => ['owner', ['targetUrl' => 'https://93.184.216.34', 'targetToken' => ['x']]], 'member' => ['member', ['targetUrl' => 'https://93.184.216.34', 'targetToken' => 'x']],
        'accepted' => ['owner', ['targetUrl' => 'https://93.184.216.34/', 'targetToken' => 'token'], [['match' => '/api/v1/servers/import/check', 'body' => ['checks' => [['label' => 'team', 'ok' => true]], 'missing_system_sources' => ['github' => [], 'gitlab' => []]]]]],
        'refused token' => ['owner', ['targetUrl' => 'https://93.184.216.34', 'targetToken' => 'token'], [['match' => '/api/v1/servers/import/check', 'status' => 401, 'body' => ['message' => 'Unauthenticated.']]]],
    ]);

    it('ask the other instance to transfer the server back', function (string $user, array $form = [], array $http = [], ?array $metadata = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form, $http, $metadata) {
            $uuid = richWebServer(['server_metadata' => json_encode($metadata ?? ['transfer' => ['status' => 'transferred', 'export_id' => 'e1']])]);
            $browser->random(['token', 'target_token'])->login($user);
            $browser->outside(http: $http);
            serverForm($browser, "/server/$uuid/transfer/back", $form + ['targetUrl' => 't', 'managerUrl' => 'https://93.184.216.34/', 'managerToken' => 'Bearer secret', 'thisInstanceUrl' => ' https://coolify.example.com/ ']);
            serverForm($browser, '/server/'.webServerUuid('Foreign').'/transfer/back', $form);
            expect(DB::table('audit_events')->where('event', 'ui.server.transfer_back')->count())->toBe(($http[0]['status'] ?? 0) === 202 ? 1 : 0);
        });
    })->with([
        'accepted' => ['owner', [], [['match' => '/migrate', 'status' => 202, 'body' => []]]], 'member' => ['member'],
        'not transferred' => ['owner', [], [], []], 'http' => ['owner', ['managerUrl' => 'http://192.0.2.10']],
        'no token' => ['owner', ['managerToken' => '']], 'no address' => ['owner', ['thisInstanceUrl' => 'x']],
        'refused token' => ['owner', [], [['match' => '/migrate', 'status' => 401, 'body' => []]]],
        'missing ability' => ['owner', [], [['match' => '/migrate', 'status' => 403, 'body' => ['message' => 'Missing <root>.']]]],
        'unknown server' => ['owner', [], [['match' => '/migrate', 'status' => 404, 'body' => ['message' => '']]]],
        'failed' => ['owner', [], [['match' => '/migrate', 'status' => 422, 'body' => ['message' => 'A transfer of this server is already running.']]]],
    ]);

    it('take a server back', function (string $user, array $transfer = ['status' => 'transferred', 'export_id' => 'e1'], array $ssh = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $transfer, $ssh) {
            $uuid = richWebServer(['server_metadata' => json_encode(['transfer' => $transfer, 'os' => 'Debian'])], ['sentinel_token' => encrypt('token', false)]);
            DB::table('instance_settings')->update(['fqdn' => 'https://coolify.example.com']);
            $browser->random(['sentinel_token', 'claim_id'], sameLength: false)->login($user);
            $browser->outside(ssh: $ssh);
            serverJson($browser, "/server/$uuid/general/enable-management");
            serverJson($browser, '/server/'.webServerUuid('Foreign').'/general/enable-management');
            if ($ssh !== []) {
                // PHP forgets the scanned host key with the failed claim. Go keeps it.
                DB::table('server_settings')->where('server_id', DB::table('servers')->where('uuid', $uuid)->value('id'))->update(['ssh_host_key' => null, 'ssh_host_key_source' => null, 'ssh_host_key_trusted_at' => null, 'updated_at' => '2026-01-01']);
            }
        });
    })->with([
        'owner' => ['owner'], 'member' => ['member'], 'not transferred' => ['owner', ['status' => 'claimed']],
        'unreachable' => ['owner', ['status' => 'transferred'], [['match' => '', 'stderr' => 'Connection <refused>', 'exit_code' => 255]]],
        'parked records' => ['owner', ['status' => 'transferred', 'parked_dns_record_ids' => [999]]],
    ]);
});
