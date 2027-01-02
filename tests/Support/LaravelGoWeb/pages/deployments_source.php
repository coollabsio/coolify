<?php

use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\PrivateKey;
use Illuminate\Support\Facades\DB;
use phpseclib3\Crypt\RSA;

const WEB_HOST_KEY = 'AAAAC3NzaC1lZDI1NTE5AAAAIIazEu89wgQZ4bqs3d63QSMzYVa0MuJ2e2gKTKqu+UUO';

function webKey(string $uuid, int $team, array $more = []): int
{
    static $keys = [];
    $keys[$uuid] ??= RSA::createKey(2048)->toString('PKCS1');

    return PrivateKey::forceCreate(['uuid' => $uuid, 'name' => $uuid, 'team_id' => $team, 'private_key' => $keys[$uuid], ...$more])->id;
}

/** @return array<string, int> two keys, a GitHub App and a GitLab source of the team, and a key and a source of others */
function webSources(): array
{
    $team = webApp()->team()->id;
    $garage = (int) DB::table('teams')->where('name', 'Garage')->value('id');
    $ids = ['key' => webKey('key-one', $team), 'host' => webKey('key-host', $team), 'foreignKey' => webKey('key-foreign', $garage)];
    DB::table('servers')->where('name', 'Internal')->update(['private_key_id' => $ids['host'], 'ip' => 'host.docker.internal']);
    $github = ['api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'app_id' => 11, 'installation_id' => 22, 'client_id' => 'c', 'client_secret' => 's', 'webhook_secret' => 'w', 'is_public' => false, 'private_key_id' => $ids['key'], 'team_id' => $team];
    $gitlab = ['api_url' => 'https://gitlab.example.com/api/v4', 'html_url' => 'https://gitlab.example.com', 'is_public' => false, 'team_id' => $team];

    return $ids + [
        'github' => GithubApp::forceCreate($github + ['uuid' => 'github-1', 'name' => 'Shop <App>', 'organization' => '/shop/'])->id,
        'half' => GithubApp::forceCreate(['installation_id' => null, 'private_key_id' => null] + $github + ['uuid' => 'github-2', 'name' => 'Half App'])->id,
        'foreignGithub' => GithubApp::forceCreate(['team_id' => $garage, 'private_key_id' => $ids['foreignKey']] + $github + ['uuid' => 'github-3', 'name' => 'Other'])->id,
        'gitlab' => GitlabApp::forceCreate($gitlab + ['uuid' => 'gitlab-1', 'name' => 'Lab', 'group_name' => 'shop', 'access_token' => 'token', 'refresh_token' => 'refresh', 'expires_at' => 2051222400])->id,
        'unconnected' => GitlabApp::forceCreate($gitlab + ['uuid' => 'gitlab-2', 'name' => 'New lab'])->id,
    ];
}

/** Replies of GitHub for one repository. */
function webGithub(array $repository = ['id' => 77], int $status = 200): array
{
    return optionalReplies([
        ['match' => '/access_tokens', 'status' => 201, 'body' => ['token' => 'installation-secret', 'expires_at' => '2030-01-01T00:00:00Z']],
        ['match' => 'api.github.com/repos/', 'status' => $status, 'body' => $repository],
        ['match' => 'api.github.com', 'status' => 200, 'headers' => ['Date' => gmdate('D, d M Y H:i:s').' GMT'], 'body' => ['ok' => true]],
    ]);
}

describe('source section', function () {
    it('has the same props for each access', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            webSources();
            webApp(['git_repository' => 'https://user:token@git.example.com/shop/app.git', 'git_commit_sha' => 'HEAD', 'git_https_username' => 'user', 'git_https_password' => 'encrypted:secret']);
            $browser->login($user);
            $browser->visit(WEB_APP.'/source');
        });
    })->with(WEB_ACCESS);

    it('shows each source', function (Closure $app) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($app) {
            webApp($app(webSources()));
            $browser->random(['gitApp'], false);
            foreach (['owner', 'member'] as $user) {
                $browser->cookies = [];
                $browser->login($user);
                $browser->visit(WEB_APP.'/source');
            }
        });
    })->with(fn () => [
        'GitHub App' => [fn (array $ids) => ['git_repository' => 'shop/app', 'source_type' => GithubApp::class, 'source_id' => $ids['github']]],
        'GitLab' => [fn (array $ids) => ['git_repository' => 'group/shop/app', 'source_type' => GitlabApp::class, 'source_id' => $ids['gitlab']]],
        'deploy key' => [fn (array $ids) => ['git_repository' => 'git@github.com:shop/app.git', 'private_key_id' => $ids['key'], 'source_type' => null, 'source_id' => null]],
        'deploy key with a source' => [fn (array $ids) => ['git_repository' => 'shop/app', 'private_key_id' => $ids['key'], 'source_type' => GithubApp::class, 'source_id' => $ids['github']]],
        'own Git server' => [fn () => ['git_repository' => 'ssh://git@git.example.com:2222/shop/app.git', 'source_type' => null, 'source_id' => null, 'git_ssh_known_hosts' => '[git.example.com]:2222 ssh-ed25519 '.WEB_HOST_KEY."\n\nnot a key\ngitlab.com ssh-ed25519 ".WEB_HOST_KEY]],
        'GitLab.com' => [fn () => ['git_repository' => 'git@gitlab.com:shop/app.git', 'source_type' => null, 'source_id' => null, 'git_ssh_known_hosts' => 'gitlab.com ssh-ed25519 '.WEB_HOST_KEY]],
        'Dockerfile' => [fn () => ['dockerfile' => 'FROM nginx']],
        'Docker image' => [fn () => ['build_pack' => 'dockerimage']],
    ]);

    it('saves the source', function (string $user, array $form, array $app = [], ?array $http = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form, $app, $http) {
            $ids = webSources();
            $replace = fn (array $values): array => array_map(fn (mixed $value): mixed => is_string($value) && str_starts_with($value, '#') ? $ids[substr($value, 1)] : $value, $values);
            webApp($replace(['git_repository' => 'https://github.com/shop/app', 'source_type' => null, 'source_id' => null, ...$app]));
            $browser->random(['authorization']);
            $browser->outside(http: $http ?? webGithub())->login($user);
            $browser->post(WEB_APP.'/source', $replace(['gitRepository' => 'https://github.com/shop/app', 'gitBranch' => 'main', 'gitCommitSha' => 'HEAD', ...$form]), WEB_JSON);
        });
    })->with(function () {
        $line = 'git.example.com ssh-ed25519 '.WEB_HOST_KEY;
        $github = ['git_repository' => 'shop/app', 'source_type' => GithubApp::class, 'source_id' => '#github'];
        $change = fn (string $id, string $type = GithubApp::class): array => ['action' => 'changeSource', 'sourceId' => $id, 'sourceType' => $type];

        // An intended difference: with a deploy key, Go stores the SSH address for an https:// URL.
        return [
            'submit' => ['owner', ['action' => 'submit', 'gitBranch' => 'next', 'gitCommitSha' => '']], 'submit as member' => ['member', ['action' => 'submit']], 'submit as granted' => ['granted', ['action' => 'submit']], 'submit without access' => ['undecided', ['action' => 'submit']],
            'unknown action' => ['owner', ['action' => 'x']], 'unknown action as member' => ['member', []], 'not a Git application' => ['owner', ['action' => 'submit'], ['build_pack' => 'dockerimage']],
            'submit invalid' => ['owner', ['action' => 'submit', 'gitRepository' => '', 'gitBranch' => 'a b', 'gitCommitSha' => '-x']], 'submit an array' => ['owner', ['action' => 'submit', 'gitBranch' => ['x']]],
            'submit a new repository' => ['owner', ['action' => 'submit', 'gitRepository' => 'git@git.example.com:shop/new.git']], 'submit a bad repository' => ['owner', ['action' => 'submit', 'gitRepository' => 'https://git.example.com/$(id)']],
            'submit host keys' => ['owner', ['action' => 'submit', 'gitSshKnownHosts' => " $line \n\n[git.example.com]:22   ssh-ed25519 ".WEB_HOST_KEY]], 'submit bad host keys' => ['owner', ['action' => 'submit', 'gitSshKnownHosts' => "$line comment"]],
            'submit host keys of GitHub' => ['owner', ['action' => 'submit', 'gitSshKnownHosts' => 'github.com ssh-ed25519 '.WEB_HOST_KEY]], 'submit loaded host keys of GitHub' => ['owner', ['action' => 'submit', 'gitSshKnownHosts' => 'github.com ssh-ed25519 '.WEB_HOST_KEY, 'loadedGitSshKnownHosts' => 'github.com  ssh-ed25519 '.WEB_HOST_KEY]],
            'keep new host keys' => ['owner', ['action' => 'submit', 'gitSshKnownHosts' => $line, 'loadedGitSshKnownHosts' => $line], ['git_ssh_known_hosts' => 'other.example.com ssh-ed25519 '.WEB_HOST_KEY]], 'too long host keys' => ['owner', ['action' => 'submit', 'gitSshKnownHosts' => 'a ssh-rsa '.str_repeat('A', 65540)]],
            'submit a username alone' => ['owner', ['action' => 'submit', 'gitHttpsUsername' => 'user']], 'submit credentials' => ['owner', ['action' => 'submit', 'gitHttpsUsername' => 'user', 'gitHttpsPassword' => 'pass']], 'submit bad credentials' => ['owner', ['action' => 'submit', 'gitHttpsUsername' => 'us:er', 'gitHttpsPassword' => "a\nb"]],
            'keep the password' => ['owner', ['action' => 'submit', 'gitHttpsUsername' => 'other'], ['git_https_username' => 'user', 'git_https_password' => 'encrypted:secret']],
            'submit at GitHub' => ['owner', ['action' => 'submit', 'gitRepository' => 'https://github.com/shop/new.git'], $github], 'submit missing at GitHub' => ['owner', ['action' => 'submit', 'gitRepository' => 'shop/new'], $github, webGithub(['message' => 'Not Found'], 404)],
            'submit another host at GitHub' => ['owner', ['action' => 'submit', 'gitRepository' => 'https://gitlab.com/shop/new'], $github], 'submit a wrong ID at GitHub' => ['owner', ['action' => 'submit', 'gitRepository' => 'shop/new'], $github, webGithub(['id' => 'x'])],
            'set a key' => ['owner', ['action' => 'setPrivateKey', 'privateKeyId' => '#key', 'gitRepository' => 'git@git.example.com:shop/new.git'], $github], 'set no key' => ['owner', ['action' => 'setPrivateKey']], 'set a foreign key' => ['owner', ['action' => 'setPrivateKey', 'privateKeyId' => '#foreignKey']], 'set the host key' => ['owner', ['action' => 'setPrivateKey', 'privateKeyId' => '#host', 'gitRepository' => 'git@github.com:shop/app.git']],
            'set the host key as admin' => ['guarded', ['action' => 'setPrivateKey', 'privateKeyId' => '#host', 'gitRepository' => 'git@github.com:shop/app.git']], 'set a key with errors' => ['owner', ['action' => 'setPrivateKey', 'privateKeyId' => '#key', 'gitBranch' => '..']],
            'remove a host key' => ['owner', ['action' => 'removeHostKey', 'id' => sha1($line)], ['git_ssh_known_hosts' => "$line\nother.example.com ssh-ed25519 ".WEB_HOST_KEY]], 'remove the last host key' => ['owner', ['action' => 'removeHostKey', 'id' => sha1($line)], ['git_ssh_known_hosts' => $line]], 'remove no host key' => ['owner', ['action' => 'removeHostKey']],
            'accept host keys' => ['owner', ['action' => 'acceptFetchedHostKeys', 'fetched' => ['GIT.example.com ssh-rsa AAAA', 'GIT.example.com ssh-ed25519 '.WEB_HOST_KEY]], ['git_ssh_known_hosts' => "$line\n[git.example.com]:2222 ssh-ed25519 ".WEB_HOST_KEY]],
            'accept bad host keys' => ['owner', ['action' => 'acceptFetchedHostKeys', 'fetched' => ['x', $line, '']]], 'accept no host keys' => ['owner', ['action' => 'acceptFetchedHostKeys']],
            'remove credentials' => ['owner', ['action' => 'removeGitHttpsCredential'], ['git_https_username' => 'user', 'git_https_password' => 'encrypted:secret']], 'remove no credentials' => ['owner', ['action' => 'removeGitHttpsCredential']],
            'change to GitHub' => ['owner', $change('#github')], 'change to GitLab' => ['owner', $change('#gitlab', GitlabApp::class), ['git_repository' => 'shop/app'], [['match' => 'gitlab.example.com/api/v4/projects/', 'status' => 200, 'body' => ['id' => 5]]]],
            'change to GitLab of another host' => ['owner', $change('#gitlab', GitlabApp::class)], 'change to an unconnected source' => ['owner', $change('#half')], 'change to an unconnected GitLab' => ['owner', $change('#unconnected', GitlabApp::class)],
            'change to a foreign source' => ['owner', $change('#foreignGithub')], 'change to another class' => ['owner', $change('#github', 'App\Models\User')], 'change to nothing' => ['owner', ['action' => 'changeSource']],
        ];
    });

    it('fetches the host keys', function (array $app, array $ssh, array $http = [], array $server = [], ?Closure $prepare = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($app, $ssh, $http, $server, $prepare) {
            webServersWork($server);
            webApp(['source_type' => null, 'source_id' => null, ...$app]);
            $prepare?->__invoke();
            $browser->outside($ssh, $http)->login();
            $browser->post(WEB_APP.'/source', ['action' => 'fetchHostKeys'], WEB_JSON);
            $browser->visit(WEB_APP.'/source');
        });
    })->with(function () {
        $own = ['git_repository' => 'git@git.example.com:shop/app.git'];
        $scan = fn (string $host): array => [['match' => 'ssh-keyscan', 'stdout' => "# $host:22 SSH-2.0\n$host ssh-ed25519 ".WEB_HOST_KEY."\n$host ssh-rsa AAAAB3"]];
        $github = ['git_repository' => 'git@github.com:shop/app.git'];

        return [
            'own server' => [$own, $scan('git.example.com')], 'as other user' => [$own, $scan('git.example.com'), [], ['user' => 'ubuntu']], 'with saved hosts' => [$own + ['git_ssh_known_hosts' => '[mod.example.com]:2222 ssh-rsa AAAA'], $scan('git.example.com')],
            'no answer' => [$own, []], 'failure' => [$own, [['match' => 'ssh-keyscan', 'exit_code' => 1, 'stderr' => 'no']]], 'no SSH' => [['git_repository' => 'https://git.example.com/shop/app'], []],
            'on a build server' => [$own, $scan('git.example.com'), [], [], function () {
                DB::table('server_settings')->where('server_id', DB::table('servers')->where('name', 'Internal')->value('id'))->update(['server_role' => 'build']);
                webApp(settings: ['is_build_server_enabled' => true]);
            }],
            'GitLab.com' => [['git_repository' => 'git@gitlab.com:shop/app.git'], [['match' => 'ssh-keyscan', 'stdout' => 'gitlab.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAfuCHKVTjquxvt6CM6tdG4SLp1Btn/nOeHHE5UOzRdf']]],
            'GitHub' => [$github, [], [['match' => 'api.github.com/meta', 'status' => 200, 'body' => ['ssh_keys' => ['ssh-ed25519 '.WEB_HOST_KEY, 'ssh-ed25519 '.WEB_HOST_KEY, 5]]]]],
            'GitHub without keys' => [$github, [], [['match' => 'api.github.com/meta', 'status' => 200, 'body' => ['ssh_keys' => ['x']]]]], 'GitHub is down' => [$github, [], [['match' => 'api.github.com/meta', 'status' => 503, 'body' => 'x']]],
            'Bitbucket and a saved host' => [['git_repository' => 'git@bitbucket.org:shop/app.git', 'git_ssh_known_hosts' => 'git.example.com ssh-rsa AAAA'], $scan('git.example.com'), [['match' => 'bitbucket.org/site/ssh', 'status' => 200, 'body' => 'bitbucket.org ssh-ed25519 '.WEB_HOST_KEY."\nother.org ssh-rsa AAAA\n"]]],
        ];
    });
});

/** A scheduled task of a resource with executions. */
function webTask(string $uuid, string $type, array $row = [], int $executions = 1): int
{
    $resource = DB::table($type === 'service' ? 'services' : 'applications')->where('uuid', "$type-shop")->orWhere('uuid', 'app-shop')->orderByRaw("uuid = 'app-shop' ".($type === 'service' ? 'asc' : 'desc'))->first();
    $id = DB::table('scheduled_tasks')->insertGetId(['uuid' => $uuid, 'name' => "Task $uuid", 'command' => 'echo <top> secret', 'frequency' => '* * * * *', 'team_id' => webApp()->team()->id, "{$type}_id" => $resource->id, 'created_at' => '2026-05-01 10:00:00', 'updated_at' => '2026-05-01 10:00:00', ...$row]);
    for ($i = 0; $i < $executions; $i++) {
        DB::table('scheduled_task_executions')->insert(['uuid' => "$uuid-run-$i", 'scheduled_task_id' => $id, 'status' => $i % 2 ? 'failed' : 'success', 'message' => ['line 1'."\nline <2>", null, '0', ''][$i % 4],
            'created_at' => "2026-05-01 10:00:$i", 'updated_at' => '2026-05-01 10:00:00', 'finished_at' => $i === 1 ? null : '2026-05-01 12:01:05']);
    }

    return $id;
}

describe('scheduled tasks section', function () {
    it('has the same props for each access', function (string $user, string $type) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type) {
            DB::table('server_settings')->update(['server_timezone' => 'Europe/Budapest']);
            webTask('task-b', $type, ['name' => 'B', 'enabled' => false, 'disabled_reason' => 'Too many <failures>', 'timeout' => 90, 'use_shell' => false, 'container' => 'web'], 3);
            webTask('task-a', $type, ['name' => 'a'], 0);
            $browser->login($user);
            foreach (['', '?task_uuid=task-b', '?task_uuid=none'] as $query) {
                $browser->visit(($type === 'service' ? WEB_SERVICE : WEB_APP).'/scheduled-tasks'.$query);
            }
            $browser->get(($type === 'service' ? WEB_SERVICE : WEB_APP).'/tasks/task-b');
        });
    })->with(WEB_ACCESS)->with(['application', 'service']);

    it('lists the containers', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            webApp(['build_pack' => 'dockercompose', 'docker_compose_raw' => "services:\n  web:\n    image: nginx\n  12:\n    image: redis\n", 'status' => 'running:healthy']);
            $service = DB::table('services')->where('uuid', 'service-shop')->value('id');
            foreach (['service_applications' => 'site', 'service_databases' => 'data'] as $table => $name) {
                DB::table($table)->insert(['uuid' => "part-$name", 'name' => $name, 'service_id' => $service, 'status' => 'running:healthy', 'created_at' => now(), 'updated_at' => now()]);
            }
            $browser->login();
            $browser->visit(WEB_APP.'/scheduled-tasks');
            $browser->visit(WEB_SERVICE.'/scheduled-tasks');
            webApp(['docker_compose_raw' => "services: [\n"]);
            $browser->visit(WEB_APP.'/scheduled-tasks');
        });
    });

    it('changes a task', function (string $user, string $action, array $form = [], string $type = 'application', array $row = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $action, $form, $type, $row) {
            webTask('task-1', $type, $row, 2);
            $browser->random(['uuid', 'scheduled_task_uuid'])->login($user);
            $browser->post(($type === 'service' ? WEB_SERVICE : WEB_APP).'/scheduled-tasks'.$action, $form, WEB_JSON);
        });
    })->with(function () {
        $form = ['name' => ' Nightly <b> ', 'command' => ' run "it" ', 'frequency' => 'daily', 'container' => ' web ', 'timeout' => '120', 'useShell' => false, 'isEnabled' => true];

        return [
            'add' => ['owner', '', $form], 'add to a service' => ['owner', '', $form, 'service'], 'add with defaults' => ['owner', '', ['name' => 'x', 'command' => 'y', 'frequency' => '0 5 * * *', 'timeout' => 60]], 'add as member' => ['member', '', $form], 'add as granted' => ['granted', '', $form],
            'add nothing' => ['owner', ''], 'add invalid' => ['owner', '', ['name' => ['x'], 'timeout' => 1, 'useShell' => 'x', 'container' => []] + $form], 'add with a bad schedule' => ['owner', '', ['frequency' => '<x>'] + $form],
            'update' => ['owner', '/task-1', $form], 'update a service' => ['owner', '/task-1', $form, 'service'], 'update nothing' => ['owner', '/task-1'], 'update with a bad schedule' => ['owner', '/task-1', ['frequency' => 'x'] + $form], 'update another task' => ['owner', '/none', $form], 'update as member' => ['member', '/task-1', $form],
            'update a disabled task' => ['owner', '/task-1', $form, 'application', ['enabled' => false, 'consecutive_failures' => 9, 'disabled_reason' => 'x', 'failing_since' => '2026-05-01 10:00:00']], 'update without changes' => ['owner', '/task-1', ['name' => 'Task task-1', 'command' => 'echo <top> secret', 'frequency' => '* * * * *', 'timeout' => 300, 'isEnabled' => true, 'useShell' => true]],
            'disable' => ['owner', '/task-1/toggle'], 'enable' => ['owner', '/task-1/toggle', [], 'service', ['enabled' => false, 'consecutive_failures' => 9]], 'toggle as granted' => ['granted', '/task-1/toggle'], 'execute' => ['owner', '/task-1/execute'], 'execute as member' => ['member', '/task-1/execute'],
            'delete' => ['owner', '/task-1/delete'], 'delete as member' => ['member', '/task-1/delete'], 'delete a missing task' => ['member', '/none/delete'], 'delete without access' => ['undecided', '/task-1/delete'],
        ];
    });

    it('shows the executions', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $id = webTask('task-1', 'application', [], 22);
            $other = webTask('task-2', 'service', [], 1);
            $browser->login($user);
            $browser->setCookie('coolify_ui_stack', 'svelte');
            $run = fn (int $i, ?int $task = null) => (int) DB::table('scheduled_task_executions')->where('scheduled_task_id', $task ?? $id)->orderBy('id')->offset($i)->value('id');
            foreach ([null, $run(4), $run(5), $run(6), $run(7), $run(0, $other), 'x'] as $selected) {
                $browser->post(WEB_APP.'/scheduled-tasks/task-1/executions', ['selected' => $selected], WEB_JSON);
            }
            foreach ([$run(4), $run(5), $run(0), $run(0, $other)] as $execution) {
                $browser->get(WEB_APP."/scheduled-tasks/task-1/executions/$execution/download");
            }
        });
    })->with(WEB_ACCESS);
});
