<?php

use App\Models\Server;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

describe('server sentinel', function () {
    it('show the configuration and the logs page', function (string $user, array $server = [], array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $server, $settings) {
            $uuid = richWebServer($server, ['sentinel_token' => encrypt('token', false), 'sentinel_custom_url' => 'https://coolify.example.com', ...$settings]);
            Cache::store('redis')->put('sentinel:push-problem:'.Server::where('uuid', $uuid)->value('id'), 'Sentinel cannot reach "Coolify".', 600);
            $browser->login($user);
            foreach ([$uuid, webServerUuid('Foreign'), 'none'] as $target) {
                foreach (["/server/$target/sentinel", "/server/$target/sentinel/logs"] as $page) {
                    $browser->visit($page);
                }
                $browser->get("/servers/sentinel-status/$target", ['Accept' => 'application/json']);
            }
            roundSentinelExpiry($browser);
        });
    })->with([
        'owner' => ['owner'], 'member' => ['member'], 'granted' => ['granted'],
        'unreachable' => ['owner', [], ['is_reachable' => false]],
        'build server' => ['owner', [], ['server_role' => 'build']],
        'waiting' => ['owner', ['sentinel_waiting_since' => '2036-01-01 00:00:00']],
        'in sync' => ['owner', ['sentinel_updated_at' => '2036-01-01 00:00:00']],
    ]);

    it('save the settings', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $uuid = richWebServer([], ['sentinel_token' => encrypt('token', false), 'sentinel_custom_url' => 'https://coolify.example.com', 'is_sentinel_enabled' => true]);
            $browser->login($user);
            $form = ['sentinelToken' => 'token', 'sentinelCustomUrl' => 'https://coolify.example.com', 'isSentinelDebugEnabled' => false];
            foreach (['save', 'instant-save'] as $action) {
                foreach ([
                    $form, ['sentinelToken' => 'a b'] + $form, ['sentinelToken' => '', 'sentinelCustomUrl' => 'x', 'logArchiveMaxFileMb' => 0] + $form,
                    ['isSentinelDebugEnabled' => true, 'isContainerLogArchiveEnabled' => true, 'logArchiveMaxFileMb' => '20', 'logArchiveMaxTotalMb' => 200, 'logArchiveRetentionDays' => 3, 'isSentinelPullEnabled' => $action === 'save'] + $form,
                    ['sentinelCustomUrl' => null] + $form,
                ] as $input) {
                    serverJson($browser, "/server/$uuid/sentinel/$action", $input);
                }
                serverJson($browser, '/server/'.webServerUuid('Foreign')."/sentinel/$action", $form);
            }
        });
    })->with(['owner', 'member']);

    it('run a command', function (string $user, array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $settings) {
            $uuid = richWebServer([], ['sentinel_token' => encrypt('token', false), 'is_sentinel_enabled' => true, 'is_sentinel_debug_enabled' => true, ...$settings]);
            $browser->random(['sentinelToken', 'sentinel_token'], sameLength: false)->login($user);
            foreach (['restart', 'regenerate-token', 'restore-defaults', 'toggle-build-server', 'toggle-build-server', 'other', null] as $command) {
                serverJson($browser, "/server/$uuid/sentinel/command", ['command' => $command, 'customImage' => 'evil:latest']);
            }
        });
    })->with(['owner' => ['owner'], 'member' => ['member'], 'build server' => ['owner', ['server_role' => 'build']], 'Swarm' => ['owner', ['is_swarm_manager' => true]]]);

    it('read, copy and download the logs', function (string $user, array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $settings) {
            $uuid = richWebServer([], $settings);
            $browser->login($user);
            foreach ([$uuid, webServerUuid('Foreign')] as $target) {
                $browser->outside(ssh: [['match' => 'docker', 'stdout' => "2026-01-01T00:00:02Z second password=hunter2\n2026-01-01T00:00:01Z \e[31mfirst\e[0m\n"]]);
                foreach ([[], ['lines' => -1], ['lines' => '70000'], ['lines' => 'x', 'since' => '2026-01-01T00:00:01.5Z'], ['since' => '$(id)']] as $input) {
                    serverJson($browser, "/servers/sentinel-logs/$target", $input);
                }
                foreach (['copy', 'download'] as $action) {
                    foreach ([[], ['timestamps' => false], ['hide_secrets' => false, 'lines' => 5], ['hide_secrets' => 'x']] as $input) {
                        serverJson($browser, "/servers/sentinel-logs/$target/$action", $input);
                    }
                }
            }
        });
    })->with(['owner' => ['owner'], 'member' => ['member'], 'unreachable' => ['owner', ['is_reachable' => false]]]);

    it('read metrics', function (array $settings, array $ssh) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($settings, $ssh) {
            $uuid = richWebServer([], ['sentinel_token' => encrypt('token', false), 'is_metrics_enabled' => true, ...$settings]);
            $browser->login('member');
            foreach ([['interval' => 5], ['interval' => 5], ['interval' => '43200'], ['interval' => 7], []] as $i => $input) {
                $browser->outside(ssh: $ssh);
                Cache::store('redis')->forget('sentinel:metrics-ssh:'.Server::where('uuid', $uuid)->value('id').':unavailable');
                $browser->get("/servers/metrics-data/$uuid?".http_build_query($input), ['Accept' => 'application/json']);
            }
            $browser->get("/servers/dashboard-metrics/$uuid", ['Accept' => 'application/json']);
            $browser->get('/servers/dashboard-metrics/'.webServerUuid('Foreign'), ['Accept' => 'application/json']);
            foreach ($browser->log as $reply) {
                if (isset($reply['body']->retryAfter)) {
                    // The time until the next multiple of the interval.
                    expect($reply['body']->retryAfter)->toBeBetween(1, 60);
                    $reply['body']->retryAfter = 'seconds';
                }
            }
        });
    })->with([
        'all' => [[], [['match' => 'disk/history', 'stdout' => implode("\x1e", [
            '[{"time":1767225600000,"percent":1.5},{"time":1767225601000,"percent":2}]', '[{"time":1767225600000,"usedPercent":"12.25"}]',
            '[{"time":1767225600000,"mount":"/data","usedPercent":3},{"time":1767225600000,"mount":"/x","usedPercent":4}]',
            '[{"time":1767225600000,"load1":0.5}]', '[{"time":1767225600000,"rxBytesPerSec":10,"txBytesPerSec":20.5}]'])],
            ['match' => 'cpu/history', 'stdout' => "[{\"time\":1767225600000,\"percent\":1}]\x1e[]"]]],
        'refused token' => [[], [['match' => 'cpu/history', 'stdout' => implode("\x1e", array_fill(0, 5, '{"error":"Unauthorized"}'))]]],
        'older Sentinel' => [[], [['match' => 'cpu/history', 'stdout' => implode("\x1e", ['[]', '[]', '{"error":"not found"}', 'x', '404'])]]],
        'unreachable' => [[], [['match' => 'cpu/history', 'stderr' => 'no route', 'exit_code' => 255]]],
        'off' => [['is_metrics_enabled' => false], []],
        'not functional' => [['is_reachable' => false], []],
    ]);
});

describe('server containers and delete', function () {
    it('list and change unmanaged containers', function (string $user, array $ssh = [], array $server = [], array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $ssh, $server, $settings) {
            $uuid = richWebServer($server, $settings);
            $browser->login($user);
            $browser->outside(ssh: [...$ssh, ['match' => 'docker ps', 'stdout' => '{"ID":"abc","Names":"my_app","Image":"nginx:1","State":"running","Labels":"a=b"}'."\n".'{"ID":"def","Names":"managed","Image":"x","State":"exited","Labels":"coolify.managed=true"}'."\n".'{"ID":"x","Names":"odd"}']]);
            foreach ([$uuid, webServerUuid('Foreign')] as $target) {
                serverJson($browser, "/server/$target/resources/unmanaged");
                foreach ([['start', 'abc'], ['stop', 'abc'], ['restart', 'abc'], ['kill', 'abc'], ['start', 'a;id'], ['stop', ['x']], [null, null]] as [$action, $id]) {
                    serverJson($browser, "/server/$target/resources/unmanaged/action", ['action' => $action, 'id' => $id]);
                }
            }
        });
    })->with([
        'owner' => ['owner'], 'member' => ['member'], 'old Docker' => ['owner', [], [], ['docker_version' => '20.10.0']], 'new Docker' => ['owner', [], ['user' => 'deploy'], ['docker_version' => '29.0.0']],
        'failing' => ['owner', [['match' => 'docker', 'stderr' => 'Cannot connect to <docker>', 'exit_code' => 1]]], 'unreachable' => ['owner', [], [], ['is_reachable' => false]],
    ]);

    it('show the danger page and delete', function (string $user, string $name, array $server = [], array $forms = [[]], array $ssh = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $name, $server, $forms, $ssh) {
            richWebServer();
            DB::table('servers')->where('name', $name)->update(['ip' => '10.0.0.77', 'private_key_id' => DB::table('private_keys')->where('uuid', 'server-key')->value('id'), ...$server]);
            // The second server of app-shop then has no resources.
            DB::table('additional_destinations')->delete();
            DB::table('server_settings')->where('server_id', Server::where('name', $name)->value('id'))->update(['is_reachable' => true, 'is_usable' => true]);
            $uuid = webServerUuid($name);
            $browser->login($user);
            $browser->visit("/server/$uuid/danger");
            foreach ($forms as $form) {
                $browser->outside(ssh: $ssh);
                $reply = serverJson($browser, "/server/$uuid/danger", ['password' => LARAVEL_GO_WEB_PASSWORD, ...$form], 'DELETE');
                expect(str_contains($reply->body, 'password is incorrect'))->toBe(array_key_exists('password', $form));
            }
        });
    })->with([
        'member' => ['member', 'Node 10'], 'wrong password' => ['owner', 'Node 10', [], [['password' => 'wrong'], ['password' => null]]],
        'with resources' => ['owner', 'Node 10', [], [[], ['selectedActions' => ['remove_ssh_key', 'force_delete_resources']], ['selectedActions' => ['force_delete_resources', 'remove_resources_from_server']]]],
        'empty' => ['owner', 'node 2', ['hetzner_server_id' => 4, 'hostinger_virtual_machine_id' => 5], [['selectedActions' => ['delete_from_hetzner', 'delete_from_hostinger']]]],
        'key' => ['owner', 'node 2', ['user' => 'deploy'], [['selectedActions' => ['remove_ssh_key']]]],
        'key of another server' => ['owner', 'node 2', [], [['selectedActions' => ['remove_ssh_key']]]],
        'key that stays' => ['owner', 'node 2', ['user' => 'deploy'], [['selectedActions' => ['remove_ssh_key']]], [['match' => 'authorized_keys', 'stderr' => 'read <only>', 'exit_code' => 1]]],
        'transferred' => ['owner', 'Node 10', ['server_metadata' => '{"transfer":{"status":"transferred"}}'], [['selectedActions' => ['delete_from_hetzner']]]],
        'another team' => ['owner', 'Foreign'],
    ]);
});
