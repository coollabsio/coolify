<?php

use Illuminate\Support\Facades\DB;

/** "Node 10" builds, and its team has GitHub Apps with and without the permissions for runners. */
function runnerServer(array $app = [], array $settings = []): string
{
    $uuid = richWebServer([], ['server_role' => 'both', ...$settings]);
    $server = DB::table('servers')->where('uuid', $uuid)->sole();
    $key = DB::table('private_keys')->insertGetId(['uuid' => 'app-key', 'name' => 'App', 'private_key' => encrypt(webServerKey('rsa')['private_key'], false), 'team_id' => $server->team_id, 'is_git_related' => true, 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
    foreach (['runner-app' => ['name' => 'Shop <Runners>', ...$app], 'runner-new' => ['name' => 'A new App', 'actions' => null, 'webhook_events' => null, 'organization_self_hosted_runners' => 'read'], 'runner-user' => ['organization' => null]] as $id => $row) {
        DB::table('github_apps')->insert(['uuid' => $id, 'name' => $id, 'organization' => 'acme', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com/', 'app_id' => 10, 'installation_id' => 20, 'team_id' => $server->team_id,
            'private_key_id' => $key, 'actions' => 'read', 'organization_self_hosted_runners' => 'write', 'webhook_events' => '["workflow_job"]', ...$row]);
    }

    return $uuid;
}

function runnerApp(string $uuid): int
{
    return DB::table('github_apps')->where('uuid', $uuid)->value('id');
}

/** A configuration, and one runner of each state. Two jobs wait for a server. */
function runnerHistory(string $server, array $config = []): void
{
    $id = DB::table('servers')->where('uuid', $server)->value('id');
    $config = DB::table('github_runner_configs')->insertGetId(['uuid' => 'runner-config', 'server_id' => $id, 'github_app_id' => runnerApp('runner-app'), 'labels' => '["coolify","big"]', 'max_runners' => 3, 'docker_mode' => 'dind', 'cpu_limit' => '1.5', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01', ...$config]);
    foreach (['queued', 'provisioning', 'idle', 'running', 'completed', 'failed', 'cancelled', 'timed_out', 'queued', 'completed'] as $i => $status) {
        DB::table('github_runner_executions')->insert(['uuid' => "runner-$i", 'github_app_id' => runnerApp($i === 9 ? 'runner-new' : 'runner-app'), 'github_runner_config_id' => $config, 'server_id' => $i % 8 === 0 ? null : $id, 'status' => $status,
            'trigger_workflow_job_id' => 100 + $i, 'runner_id' => 50 + $i, 'repository_full_name' => $i === 3 ? null : "acme/shop_$i", 'workflow_name' => $i % 2 ? 'Tests' : null, 'job_name' => $i % 3 ? "Job 100% $i" : null,
            'conclusion' => $i === 4 ? 'success' : ($i > 4 ? 'failure' : null), 'error_message' => $status === 'failed' ? 'No <disk>' : null, 'workflow_job_html_url' => $i % 2 ? 'https://github.com/acme/shop/runs/1' : 'javascript:alert(1)',
            'started_at' => $i > 2 ? '2026-01-02 10:00:00' : null, 'completed_at' => $i > 3 ? '2026-01-02 11:30:00' : null, 'created_at' => "2026-01-02 09:0$i:00", 'updated_at' => '2026-01-02 12:00:00']);
    }
}

const RUNNER_FORM = ['labels' => ' Coolify, linux,big ,coolify', 'maxRunners' => '4', 'dockerMode' => 'none', 'runnerImage' => ' ghcr.io/acme/runner:1 ', 'cpuLimit' => '1.5', 'memoryLimit' => '512M',
    'capacityWaitTimeout' => 30, 'idleTimeout' => 5, 'jobTimeout' => 60, 'isDedicated' => true, 'allowPullRequests' => '0'];

/** @return list<array<string, mixed>> */
function runnerGithub(int $status = 201, array $group = ['id' => 31], ?int $groupStatus = null): array
{
    return [
        ['match' => 'POST https://api.github.com/app/installations/20/access_tokens', 'status' => 201, 'body' => ['token' => 'ghs_token', 'expires_at' => '2036-01-01T00:00:00Z']],
        ['match' => 'GET https://api.github.com/orgs/acme/actions/runner-groups/', 'status' => $groupStatus ?? ($status === 201 ? 200 : $status), 'body' => ['default' => true, ...$group]],
        ['match' => 'POST https://api.github.com/orgs/acme/actions/runner-groups', 'status' => $status, 'body' => $group],
    ];
}

describe('server runners', function () {
    it('show the page and the history for each access', function (string $user, bool $configured, array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $configured, $settings) {
            $uuid = runnerServer(settings: $settings);
            $configured && runnerHistory($uuid);
            $browser->login($user);
            $browser->get("/server/$uuid/github-runners?ui=svelte");
            $browser->visit("/server/$uuid/github-runners?runnersPerPage=4");
            $browser->visit('/server/'.webServerUuid('Foreign').'/github-runners');
            foreach ([[], ['page' => 2, 'perPage' => 3], ['page' => '99', 'perPage' => '4'], ['perPage' => 1000, 'page' => -1], ['search' => ' TEST ', 'status' => 'failed'], ['search' => '100%'], ['search' => 'shop_4'], ['search' => 'none', 'status' => 'active'], ['search' => ['a'], 'status' => 'x', 'page' => ['a']], ['status' => 'cancelled']] as $form) {
                serverJson($browser, "/server/$uuid/github-runners/executions", $form);
            }
            serverJson($browser, '/server/'.webServerUuid('Foreign').'/github-runners/executions');
        });
    })->with([
        'owner' => ['owner', true], 'member' => ['member', true], 'granted' => ['granted', true], 'nothing saved' => ['owner', false],
        'deployment server' => ['owner', true, ['server_role' => 'deployment']], 'build server' => ['owner', true, ['server_role' => 'build']],
    ]);

    it('save the settings', function (array $change, array $app = [], int $status = 201, bool $configured = false, string $user = 'owner', array $settings = [], ?int $groupStatus = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($change, $app, $status, $configured, $user, $settings, $groupStatus) {
            $uuid = runnerServer($app, $settings);
            $configured && runnerHistory($uuid);
            $browser->outside(ssh: [['match' => 'sysbox-mgr', 'stdout' => 'runc sysbox-runc ']], http: runnerGithub($status, $status === 201 ? ['id' => 31] : ['message' => 'Not <allowed>'], $groupStatus));
            $browser->random(['authorization'], sameLength: false)->login($user);
            serverForm($browser, "/server/$uuid/github-runners", ['githubAppId' => runnerApp('runner-app'), ...RUNNER_FORM, ...$change]);
            serverForm($browser, "/server/$uuid/github-runners", ['githubAppId' => runnerApp('runner-app'), ...RUNNER_FORM, ...$change]);
            if ([$change, $app, $status, $user, $settings] === [[], [], 201, 'owner', []]) {
                expect(DB::table('github_runner_configs')->value('max_runners'))->toBe(4);
            }
        });
    })->with([
        'new' => [[]],
        'changed' => [['dockerMode' => 'sysbox', 'cpuLimit' => null], ['runner_group_id' => 7], 201, true],
        'app without permissions' => [[], ['actions' => null]],
        'wrong values' => [['labels' => null, 'maxRunners' => 33, 'dockerMode' => 'x', 'runnerImage' => 'A B', 'cpuLimit' => '1x', 'memoryLimit' => '1t', 'jobTimeout' => 0, 'isDedicated' => 'x', 'githubAppId' => 999, 'idleTimeout' => ['a']]],
        'wrong label' => [['labels' => 'a b,<b>']],
        'general labels' => [['labels' => 'linux,,X64']],
        'GitHub refuses' => [[], [], 403],
        'group is gone' => [[], ['runner_group_id' => 7], 201, false, 'owner', [], 404],
        'app is gone' => [[], ['runner_group_id' => 7], 404],
        'app of the instance' => [[], ['is_system_wide' => true]],
        'deployment server' => [[], [], 201, false, 'owner', ['server_role' => 'deployment']],
        'member' => [[], [], 201, false, 'member'],
    ]);

    it('turn runners on and off, and cancel one', function (string $user, bool $configured, array $app = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $configured, $app) {
            $uuid = runnerServer($app);
            $configured && runnerHistory($uuid);
            $browser->outside(http: runnerGithub());
            $browser->random(['authorization'], sameLength: false)->login($user);
            $runner = fn (int $i) => DB::table('github_runner_executions')->where('uuid', "runner-$i")->value('id') ?? 0;
            foreach ([$runner(1), $runner(8), $runner(4), $runner(9), 0, 'x', null] as $id) {
                serverJson($browser, "/server/$uuid/github-runners/cancel", ['execution' => $id, 'status' => 'cancelled']);
            }
            foreach ([$uuid, $uuid, webServerUuid('Foreign')] as $server) {
                serverJson($browser, "/server/$server/github-runners/toggle");
            }
        });
    })->with(['owner' => ['owner', true], 'member' => ['member', true], 'first use' => ['owner', false], 'app of the instance' => ['owner', true, ['is_system_wide' => true]]]);

    it('check and install Sysbox', function (array $ssh, string $user = 'owner', array $server = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($ssh, $user, $server) {
            $uuid = richWebServer($server);
            $reply = ['command -v apt-get' => '/usr/bin/apt-get', 'dpkg' => "amd64\n", 'uname' => "6.8.0-generic\n", 'daemon.json' => '', 'network inspect' => "172.17.0.1 172.17.0.0/16\n", 'sysbox-mgr' => 'runc sysbox-runc '];
            $browser->outside(ssh: array_map(fn (string $match, ?string $out): array => $out === null ? ['match' => $match, 'exit_code' => 1, 'stderr' => 'No <answer>'] : ['match' => $match, 'stdout' => $out], array_keys($all = [...$reply, ...$ssh]), $all));
            $browser->login($user);
            serverJson($browser, "/server/$uuid/github-runners/sysbox");
            serverJson($browser, "/server/$uuid/github-runners/sysbox/install");
        });
    })->with([
        'new' => [[]],
        'SSH user' => [[], 'owner', ['user' => 'deploy']],
        'own settings' => [['daemon.json' => '{"features":{},"log-opts":{"max-size":"10m"},"hosts":[],"note":"é/ü","bip":"10.0.0.1/24"}']],
        'both settings' => [['daemon.json' => '{"bip":"10.0.0.1/24","default-address-pools":[{"base":"10.1.0.0/16","size":24}]}']],
        'broken settings' => [['daemon.json' => '{']],
        'a list' => [['daemon.json' => '[]']],
        'no network' => [['network inspect' => '']],
        'other system' => [['command -v apt-get' => '']],
        'other architecture' => [['dpkg' => 'riscv64']],
        'old kernel' => [['uname' => '5.11.9']],
        'no answer' => [['uname' => null, 'sysbox-mgr' => null]],
        'member' => [[], 'member'],
    ]);
});
