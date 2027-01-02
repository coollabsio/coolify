<?php

use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

const SOURCE_TABLES = ['github' => 'github_apps', 'gitlab' => 'gitlab_apps', 'gitea' => 'gitea_apps'];

function sourceKey(LaravelGoWebLab $lab, string $team = 'bakery', string $name = 'Git key', bool $valid = true): int
{
    static $pem;
    if ($pem === null) {
        openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048]), $pem);
    }

    return DB::table('private_keys')->insertGetId(['uuid' => "key-$team-$name", 'name' => $name, 'private_key' => Crypt::encryptString($valid ? $pem : "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAABG5vbmU=\n-----END OPENSSH PRIVATE KEY-----\n"),
        'is_git_related' => true, 'team_id' => $lab->ids['teams'][$team], 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
}

function sourceApp(LaravelGoWebLab $lab, string $kind, array $attributes = []): string
{
    $base = ['github' => ['api_url' => 'https://api.github.com', 'html_url' => 'https://github.com'], 'gitlab' => ['api_url' => 'https://gitlab.com/api/v4', 'html_url' => 'https://gitlab.com'],
        'gitea' => ['api_url' => 'https://gitea.com/api/v1', 'html_url' => 'https://gitea.com']][$kind];
    $uuid = $attributes['uuid'] ?? "$kind-one";
    DB::table(SOURCE_TABLES[$kind])->insert(['uuid' => $uuid, 'name' => 'My App', 'team_id' => $lab->ids['teams']['bakery'], 'custom_user' => 'git', 'custom_port' => 22, 'is_public' => false, 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01', ...$base, ...$attributes]);

    return "/source/$kind/$uuid";
}

/** The columns of a registered GitHub App. */
function sourceRegistered(LaravelGoWebLab $lab, array $attributes = []): array
{
    return ['app_id' => 10, 'installation_id' => 20, 'client_id' => 'client', 'client_secret' => Crypt::encryptString('secret'), 'webhook_secret' => Crypt::encryptString('hook'), 'private_key_id' => sourceKey($lab), ...$attributes];
}

/** The columns of a GitLab or Gitea source with a token. */
function sourceConnected(string $kind, array $attributes = []): array
{
    return ['client_id' => 'client', 'client_secret' => Crypt::encryptString('secret'), 'access_token' => Crypt::encryptString('token'), 'refresh_token' => Crypt::encryptString('refresh'), 'expires_at' => 1900000000,
        $kind === 'gitlab' ? 'webhook_token' : 'webhook_secret' => Crypt::encryptString('hook'), $kind === 'gitlab' ? 'group_name' : 'organization' => 'acme', ...$attributes];
}

/** What the callback of the provider reads for the state that the page has. */
function sourceState(LaravelGoWebBrowser $browser, string $prefix, ?string $state): void
{
    $browser->log[] = ['cached' => $state === null ? null : Cache::get("$prefix:".hash('sha256', $state)) ?? 'missing'];
}

/** Gives an application of the shop to the source. */
function sourceUse(string $kind, string $uuid = '', string $application = 'app-shop'): void
{
    $class = ['github' => GithubApp::class, 'gitlab' => GitlabApp::class, 'gitea' => GiteaApp::class][$kind];
    DB::table('applications')->where('uuid', $application)->update(['source_type' => $class, 'source_id' => DB::table(SOURCE_TABLES[$kind])->where('uuid', $uuid ?: "$kind-one")->value('id'), 'git_repository' => 'acme/shop', 'git_branch' => 'main']);
}

function sourceSession(LaravelGoWebBrowser $browser, LaravelGoWebLab $lab, array $data): void
{
    $lab->writeSession($browser->sessionId(), [...$lab->rawSession($browser->sessionId()), ...$data]);
}

describe('account sources', function () {
    it('are listed', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user) {
            $browser->random(['name'], false);
            sourceApp($lab, 'github', sourceRegistered($lab, ['organization' => ' /acme/ ']));
            sourceApp($lab, 'github', ['uuid' => 'github-two', 'name' => 'B <b>', 'installation_account' => 'other', 'organization' => 'acme']);
            sourceApp($lab, 'github', ['uuid' => 'github-shared', 'is_system_wide' => true, 'team_id' => $lab->ids['teams']['strict']]);
            sourceApp($lab, 'github', ['uuid' => 'github-foreign', 'team_id' => $lab->ids['teams']['strict']]);
            sourceApp($lab, 'gitlab', sourceConnected('gitlab'));
            sourceApp($lab, 'gitlab', ['uuid' => 'gitlab-two']);
            sourceApp($lab, 'gitea', sourceConnected('gitea', ['refresh_token' => null]));
            $browser->login($user);
            sourceSession($browser, $lab, ['error' => 'Bad <b>', 'success' => 'Good']);
            $browser->get('/sources?ui=svelte');
            $browser->visit('/sources');
        });
    })->with(['owner', 'member', 'granted', 'root']);

    it('are created', function (string $provider, array $form, string $user = 'owner', ?array $from = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($provider, $form, $user, $from) {
            $browser->random(['uuid', 'redirect', 'webhook_token', 'webhook_secret', $provider.'_app_uuid']);
            $browser->login($user);
            if ($from) {
                sourceSession($browser, $lab, ['from' => $from]);
            }
            $team = DB::table('users')->where('id', $lab->ids['users'][$user])->value('current_team_id') ?? ($user === 'root' ? 0 : $lab->ids['teams']['bakery']);
            $browser->post("/sources/$provider", ['teamId' => $team, ...$form], ['Content-Type' => 'application/json', ...ACCOUNT_JSON]);
            $row = DB::table(SOURCE_TABLES[$provider])->where('name', is_string($form['name'] ?? null) ? $form['name'] : 'x')->first();
            $secret = $row->webhook_token ?? $row->webhook_secret ?? null;
            $browser->log[] = ['secret' => $secret === null ? null : strlen(Crypt::decryptString($secret))];
        });
    })->with(function () {
        $github = ['name' => 'New <b>app', 'organization' => ' /acme/ ', 'html_url' => 'https://github.com', 'api_url' => 'https://api.github.com', 'custom_user' => 'git', 'custom_port' => 22, 'is_system_wide' => false, 'use_for_pull_request_previews' => true, 'use_for_github_deployments' => true, 'use_for_github_runners' => false];
        $gitlab = ['name' => 'New app', 'html_url' => 'https://gitlab.com/', 'api_url' => 'https://gitlab.com/api/v4/', 'custom_user' => 'git', 'custom_port' => '2222', 'is_system_wide' => false, 'group_name' => 'a/b'];
        $gitea = [...array_diff_key($gitlab, ['group_name' => 1]), 'html_url' => 'https://codeberg.org', 'api_url' => null, 'organization' => 'acme'];
        $previous = fn (string $html, ?string $api): array => ['previous' => ['html_url' => $html, 'api_url' => $api]];

        return [
            'github' => ['github', $github],
            'github runners' => ['github', [...$github, 'use_for_github_runners' => true, 'use_for_pull_request_previews' => false, 'use_for_github_deployments' => false]],
            'github runners without an organization' => ['github', [...$github, 'organization' => '', 'use_for_github_runners' => true]],
            'github enterprise' => ['github', [...$github, 'html_url' => 'https://acme.ghe.com', ...$previous('https://github.com', 'https://api.github.com')]],
            'github own api' => ['github', [...$github, 'html_url' => 'https://git.example.com:8443', 'api_url' => 'https://api.example.com', ...$previous('https://github.com', 'https://api.github.com')]],
            'github without api' => ['github', [...$github, 'html_url' => 'https://git.example.com:8443/x', 'api_url' => '']],
            'github bad values' => ['github', ['name' => ['a'], 'organization' => 'a b', 'html_url' => 'nope', 'api_url' => 'http://169.254.169.254', 'custom_port' => 'x', 'is_system_wide' => 'maybe']],
            'github without values' => ['github', []],
            'github shared by an owner' => ['github', [...$github, 'is_system_wide' => true]],
            'github shared by root' => ['github', [...$github, 'is_system_wide' => true], 'root'],
            'github by a member' => ['github', $github, 'member'],
            'github for a page' => ['github', $github, 'owner', ['back' => 'project.resource.create', 'parameters' => ['type' => 'private-gh-app']]],
            'github for a page with a source' => ['github', $github, 'owner', ['back' => 'project.resource.create', 'source_id' => 5]],
            'github from another team' => ['github', [...$github, 'teamId' => 9999]],
            'github without a team' => ['github', [...$github, 'teamId' => null]],
            'gitlab' => ['gitlab', $gitlab],
            'gitlab changed host' => ['gitlab', [...$gitlab, 'html_url' => 'https://git.example.com/', 'api_url' => 'https://gitlab.com/api/v4', ...$previous('https://gitlab.com', 'https://gitlab.com/api/v4')]],
            'gitlab bad values' => ['gitlab', ['html_url' => 'x', 'group_name' => ['a'], 'custom_port' => 1.5]],
            'gitlab shared' => ['gitlab', [...$gitlab, 'is_system_wide' => '1']],
            'gitea' => ['gitea', $gitea],
            'gitea without values' => ['gitea', []],
            'gitea shared by root' => ['gitea', [...$gitea, 'is_system_wide' => true], 'root'],
        ];
    });

    it('need a user', function (string $method, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($method, $path) {
            sourceApp($lab, 'github');
            sourceApp($lab, 'gitlab');
            $runtime = $browser->runtime;
            $browser->on('php')->get('/login?ui=svelte');
            $browser->on($runtime)->send($method, $path, [], [...profileToken($browser), ...ACCOUNT_JSON]);
        });
    })->with([['GET', '/sources?ui=svelte'], ['POST', '/sources/github'], ['GET', '/source/github/github-one?ui=svelte'], ['POST', '/source/github/github-one/save'], ['DELETE', '/source/github/github-one'], ['GET', '/source/gitlab/gitlab-one?ui=svelte'], ['POST', '/source/gitlab/gitlab-one/save']]);
});

describe('account GitHub App', function () {
    it('shows', function (Closure $attributes, string $user = 'owner', string $path = '', ?Closure $prepare = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($attributes, $user, $path, $prepare) {
            $browser->random(['state', 'installation']);
            $page = sourceApp($lab, 'github', $attributes($lab));
            sourceApp($lab, 'github', ['uuid' => 'github-two', 'name' => 'Second']);
            $prepare && $prepare($lab);
            $browser->login($user);
            $browser->get($page.$path.(str_contains($path, '?') ? '&' : '?').'ui=svelte');
            $shown = $browser->visit($page.$path)->page();
            sourceState($browser, 'github-app-setup-state', $shown->props->registration->manifest->state ?? null);
            parse_str((string) parse_url($shown->props->urls->installation ?? '', PHP_URL_QUERY), $query);
            sourceState($browser, 'github-app-setup-state', $query['state'] ?? null);
            $user === 'granted' && $browser->refusedWithoutTeamList();
        });
    })->with(function () {
        $new = fn (array $attributes = []) => fn () => $attributes;
        $registered = fn (array $attributes = []) => fn (LaravelGoWebLab $lab) => sourceRegistered($lab, $attributes);
        $public = fn (array $settings) => fn () => DB::table('instance_settings')->update($settings);
        $used = function (LaravelGoWebLab $lab) {
            sourceUse('github');
            $row = (array) DB::table('applications')->where('uuid', 'app-shop')->first();
            foreach (['app 10', 'app 2', 'App 1'] as $i => $name) {
                DB::table('applications')->insert([...$row, 'id' => 900 + $i, 'uuid' => "app-extra-$i", 'name' => $name, 'environment_id' => DB::table('environments')->where('uuid', $i === 1 ? 'env-staging' : 'env-production')->value('id')]);
            }
            DB::table('applications')->insert([...$row, 'id' => 950, 'uuid' => 'app-foreign', 'name' => 'Foreign', 'environment_id' => DB::table('environments')->where('uuid', 'env-cars')->value('id')]);
        };

        return [
            'new' => [$new()],
            'new with an organization' => [$new(['organization' => 'Acme Corp', 'name' => 'CoolifyApp Test']), 'owner', '?previews=0&deployments=0&runners=1'],
            'new for a member' => [$new(), 'member'],
            'new with a domain' => [$new(), 'owner', '', $public(['fqdn' => 'https://coolify.example.com', 'public_ipv4' => '1.2.3.4', 'public_ipv6' => '2001:DB8::1'])],
            'new with addresses' => [$new(), 'owner', '', $public(['public_ipv4' => '1.2.3.4', 'public_ipv6' => '2001:db8::1'])],
            'registered' => [$registered()],
            'registered for a member' => [$registered(), 'member'],
            'registered for a member with grants' => [$registered(), 'granted', '/resources', $used],
            'enterprise' => [$registered(['html_url' => 'https://git.example.com/', 'organization' => 'acme', 'name' => 'My App/1'])],
            'data residency' => [$registered(['html_url' => 'https://acme.ghe.com', 'organization' => 'acme'])],
            'not installed' => [$registered(['installation_id' => null])],
            'permissions' => [$registered(['contents' => 'read', 'metadata' => 'read', 'pull_requests' => 'write', 'deployments' => 'write', 'organization' => 'acme', 'organization_self_hosted_runners' => 'write', 'actions' => 'read', 'webhook_events' => '["push","workflow_job"]', 'installation_account' => 'acme']), 'owner', '/permissions'],
            'permissions missing' => [$registered(['webhook_events' => '["push"]']), 'owner', '/permissions'],
            'resources' => [$registered(), 'owner', '/resources', $used],
            'danger' => [$registered(), 'owner', '/danger'],
            'shared' => [$registered(['is_system_wide' => true])],
            'shared for root' => [$registered(['is_system_wide' => true]), 'root'],
            'foreign' => [fn (LaravelGoWebLab $lab) => sourceRegistered($lab, ['team_id' => $lab->ids['teams']['strict']])],
        ];
    });

    it('returns to the page that started the setup', function (array $from, bool $installed = true) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($from, $installed) {
            $browser->random(['state', 'installation']);
            $page = sourceApp($lab, 'github', sourceRegistered($lab, $installed ? [] : ['installation_id' => null]));
            $id = DB::table('github_apps')->where('uuid', 'github-one')->value('id');
            $browser->login();
            sourceSession($browser, $lab, ['from' => [...$from, 'source_id' => ($from['source_id'] ?? null) === 'own' ? $id : 999], 'success' => 'Done']);
            $browser->get("$page?ui=svelte");
        });
    })->with([
        [['back' => 'project.resource.create', 'source_id' => 'own', 'parameters' => ['environment_uuid' => 'env-production', 'project_uuid' => 'project-shop', 'type' => 'private-gh-app', 'destination' => 'a b']]],
        [['back' => 'project.resource.create', 'source_id' => 'own', 'parameters' => ['environment_uuid' => 'env-production', 'project_uuid' => 'project-shop']]],
        [['back' => 'project.resource.create', 'parameters' => ['environment_uuid' => 'env-production', 'project_uuid' => 'project-shop']]],
        [['back' => 'project.resource.create', 'source_id' => 'own', 'parameters' => []], false],
    ]);

    it('is saved', function (array $form, string $user = 'owner', array $attributes = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($form, $user, $attributes) {
            $browser->random(['installation', 'state']);
            $page = sourceApp($lab, 'github', sourceRegistered($lab, ($attributes['team_id'] ?? null) === 'strict' ? ['team_id' => $lab->ids['teams']['strict']] : $attributes));
            $keys = ['own' => sourceKey($lab, name: 'Second'), 'foreign' => sourceKey($lab, 'garage')];
            if (is_string($form['privateKeyId'] ?? null)) {
                $form['privateKeyId'] = $keys[$form['privateKeyId']] ?? $form['privateKeyId'];
            }
            $browser->login($user);
            $browser->post("$page/save", $form, ['Content-Type' => 'application/json', ...ACCOUNT_JSON]);
            $browser->visit($page);
        });
    })->with(function () {
        $form = ['name' => 'Renamed <b>', 'organization' => '/acme/', 'apiUrl' => 'https://api.github.com', 'htmlUrl' => 'https://github.com', 'customUser' => 'deploy', 'customPort' => '2222', 'appId' => 11, 'installationId' => '21', 'clientId' => 'c', 'clientSecret' => 's', 'webhookSecret' => 'w', 'isSystemWide' => false, 'privateKeyId' => 'own'];

        return [
            'all' => [$form],
            'cleared' => [['name' => 'A', 'htmlUrl' => 'https://git.example.com', 'apiUrl' => '', 'customUser' => 'git', 'customPort' => 22, 'isSystemWide' => '0', 'clientSecret' => '', 'privateKeyId' => '']],
            'bad' => [['name' => ['a'], 'organization' => 'a b', 'apiUrl' => 'x', 'htmlUrl' => 'http://127.0.0.1', 'customPort' => 'x', 'appId' => 'x', 'privateKeyId' => 'x']],
            'empty' => [[]],
            'foreign key' => [[...$form, 'privateKeyId' => 'foreign']],
            'shared by an owner' => [[...$form, 'isSystemWide' => true]],
            'shared by root' => [[...$form, 'isSystemWide' => true], 'root', ['is_system_wide' => true]],
            'shared source by an owner' => [$form, 'owner', ['is_system_wide' => true]],
            'by a member' => [$form, 'member'],
            'foreign' => [$form, 'owner', ['team_id' => 'strict']],
        ];
    });

    it('is shared with the instance only by an instance admin', function (string $kind, string $user, bool $shared) {
        // An intended difference: Go asks for the instance admin for each form of the value.
        inGo(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($kind, $user, $shared) {
            $team = $user === 'root' ? ['team_id' => 0] : [];
            $page = sourceApp($lab, $kind, $kind === 'github' ? sourceRegistered($lab, $team) : sourceConnected($kind, $team));
            $browser->login($user);
            $form = ['name' => 'Renamed', 'apiUrl' => 'https://git.example.com/api', 'htmlUrl' => 'https://git.example.com', 'customUser' => 'git', 'customPort' => 22, 'appId' => 11, 'installationId' => 21, 'clientId' => 'c2', 'clientSecretInput' => 's2', 'webhookToken' => 'w2', 'webhookSecret' => 'w2', 'groupName' => 'g',
                'organization' => 'o', 'webhook_endpoint' => 'https://coolify.example.com/', 'use_custom_webhook_endpoint' => false, 'custom_webhook_endpoint' => '', 'privateKeyId' => null, 'isSystemWide' => '1'];
            $reply = $browser->post("$page/save", $form, ['Content-Type' => 'application/json', ...ACCOUNT_JSON]);
            $source = DB::table(SOURCE_TABLES[$kind])->where('uuid', "$kind-one")->first();
            expect([$source->name, (bool) $source->is_system_wide, str_contains($reply->body, 'unauthorized')])->toBe($shared ? ['Renamed', true, false] : ['My App', false, true], $reply->body);
        });
    })->with(['github', 'gitlab', 'gitea'])->with([['owner', false], ['root', true]]);

    it('asks GitHub', function (string $action, array $http, array $attributes = [], string $user = 'owner', array $form = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($action, $http, $attributes, $user, $form) {
            $browser->random(['Authorization', 'authorization']);
            $valid = ($attributes['key'] ?? 'valid') !== 'invalid';
            $page = sourceApp($lab, 'github', sourceRegistered($lab, [...array_diff_key($attributes, ['key' => 1]), ...($valid ? [] : ['private_key_id' => sourceKey($lab, name: 'Invalid', valid: false)])]));
            $key = DB::table('private_keys')->where('name', $valid ? 'Git key' : 'Invalid')->value('id');
            $foreign = sourceKey($lab, 'garage');
            $browser->login($user);
            $browser->outside(http: $http);
            $form = array_map(fn (mixed $value): mixed => ['own' => $key, 'foreign' => $foreign][$value] ?? $value, $form);
            $browser->post("$page/$action", $form, ACCOUNT_JSON);
        });
    })->with(function () {
        $app = fn (int $status, array $body): array => ['match' => '/app', 'status' => $status, 'body' => json_encode($body)];
        $installation = ['match' => '/app/installations/20', 'status' => 200, 'body' => json_encode(['permissions' => ['deployments' => 'write'], 'account' => ['login' => 'acme']])];
        $token = fn (int $status): array => ['match' => 'access_tokens', 'status' => $status, 'body' => $status === 201 ? '{"token":"t"}' : '{"message":"Not Found"}'];
        $info = $app(200, ['name' => 'Bakery <b>', 'slug' => 'BakeryApp', 'permissions' => ['contents' => 'read', 'metadata' => 'read', 'pull_requests' => 'write', 'actions' => 'read'], 'events' => ['push']]);
        $wrong = $app(401, ['message' => 'Bad credentials <b>']);
        $cases = [];
        foreach (['check-permissions', 'test-connection', 'sync-name'] as $action) {
            $form = $action === 'sync-name' ? ['appId' => '77', 'privateKeyId' => 'own'] : [];
            $cases["$action works"] = [$action, [$token(201), $installation, $info], [], 'owner', $form];
            $cases["$action refused"] = [$action, [$token(201), $installation, $wrong], [], 'owner', $form];
            $cases["$action by a member"] = [$action, [], [], 'member', $form];
            $cases["$action with a wrong key"] = [$action, [], ['key' => 'invalid'], 'owner', $form];
        }

        return [
            ...$cases,
            'check without values' => ['check-permissions', [], ['app_id' => null, 'private_key_id' => null]],
            'check without an installation' => ['check-permissions', [$info], ['installation_id' => null]],
            'test not installed' => ['test-connection', [], ['installation_id' => null]],
            'test without a key' => ['test-connection', [], ['private_key_id' => null]],
            'test without a token' => ['test-connection', [$token(404), $info]],
            'sync without an ID' => ['sync-name', [], [], 'owner', []],
            'sync without a key' => ['sync-name', [], [], 'owner', ['appId' => 7]],
            'sync with a foreign key' => ['sync-name', [], [], 'owner', ['appId' => 7, 'privateKeyId' => 'foreign']],
            'sync with bad values' => ['sync-name', [], [], 'owner', ['appId' => 'x', 'privateKeyId' => 'y']],
            'sync without a slug' => ['sync-name', [$app(200, ['name' => 'x'])], [], 'owner', ['appId' => 7, 'privateKeyId' => 'own']],
            'manual' => ['manual', [], ['app_id' => null, 'installation_id' => null]],
            'manual by a member' => ['manual', [], [], 'member'],
        ];
    });
});

describe('account source', function () {
    it('is deleted', function (string $kind, string $user = 'owner', ?Closure $prepare = null, array $attributes = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($kind, $user, $prepare, $attributes) {
            $page = sourceApp($lab, $kind, $kind === 'github' ? sourceRegistered($lab, $attributes) : sourceConnected($kind, $attributes));
            $prepare && $prepare($lab);
            $browser->login($user);
            $browser->send('DELETE', $page, [], [...profileToken($browser), ...ACCOUNT_JSON]);
            $browser->send('DELETE', $page, [], [...profileToken($browser), ...ACCOUNT_JSON]);
        });
    })->with([
        ['github'], ['gitlab'], ['gitea'], ['github', 'member'], ['gitlab', 'member'],
        'used github' => ['github', 'owner', fn () => sourceUse('github')], 'used gitlab' => ['gitlab', 'owner', fn () => sourceUse('gitlab')],
        'shared by an owner' => ['github', 'owner', null, ['is_system_wide' => true]], 'shared by root' => ['gitea', 'root', null, ['is_system_wide' => true]],
        'with runners' => ['github', 'owner', fn () => DB::table('github_runner_configs')->insert(['uuid' => 'runner-one', 'server_id' => DB::table('servers')->where('name', 'Node 10')->value('id'), 'github_app_id' => DB::table('github_apps')->where('uuid', 'github-one')->value('id'), 'is_enabled' => true, 'labels' => '[]', 'created_at' => now(), 'updated_at' => now()])],
        'key used elsewhere' => ['github', 'owner', fn () => DB::table('servers')->where('name', 'node 2')->update(['private_key_id' => DB::table('private_keys')->where('name', 'Git key')->value('id')])],
    ]);

    it('reconnects GitLab with the saved settings', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user) {
            $browser->random(['redirect']);
            $page = sourceApp($lab, 'gitlab', sourceConnected('gitlab', ['redirect_uri' => 'https://coolify.example.com/callback']));
            $browser->login($user);
            $reply = $browser->post("$page/reconnect", ['clientId' => 'unsaved', 'htmlUrl' => 'https://other.example.com'], ACCOUNT_JSON);
            if ($user === 'owner') {
                $url = json_decode($reply->body)->redirect;
                parse_str(parse_url($url, PHP_URL_QUERY), $query);
                sourceState($browser, 'gitlab-app-oauth-state', $query['state']);
                $browser->log[] = ['authorization' => str_replace($query['state'], 'state', $url)];
            }
        });
    })->with(['owner', 'member']);

    it('shows', function (string $kind, Closure $attributes, string $user = 'owner', ?Closure $prepare = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($kind, $attributes, $user, $prepare) {
            $browser->random(['oauthState']);
            $page = sourceApp($lab, $kind, $attributes($lab));
            sourceApp($lab, $kind, ['uuid' => "$kind-two", 'name' => 'Second']);
            $prepare && $prepare($lab);
            $browser->login($user);
            sourceSession($browser, $lab, ['error' => 'Bad <b>']);
            $browser->get("$page?ui=svelte");
            sourceState($browser, "$kind-app-oauth-state", $browser->visit($page)->page()->props->oauthState ?? null);
        });
    })->with(['gitlab', 'gitea'])->with([
        'new' => [fn () => []],
        'without a name' => [fn () => ['name' => '']],
        'with a client' => [fn () => ['client_id' => 'c', 'client_secret' => Crypt::encryptString('s')]],
        'for a member' => [fn () => ['client_secret' => Crypt::encryptString('s')], 'member'],
        'with a selected address' => [fn () => ['redirect_uri' => 'http://1.2.3.4:8000/webhooks/source/gitlab/redirect'], 'owner', fn () => DB::table('instance_settings')->update(['fqdn' => 'https://coolify.example.com', 'public_ipv4' => '1.2.3.4', 'public_ipv6' => '2001:db8::1'])],
        'with an own address' => [fn () => ['redirect_uri' => 'https://hooks.example.com/x//webhooks/source/gitlab/redirect']],
        'shared' => [fn (LaravelGoWebLab $lab) => ['is_system_wide' => true, 'team_id' => $lab->ids['teams']['strict']]],
        'foreign' => [fn (LaravelGoWebLab $lab) => ['team_id' => $lab->ids['teams']['strict']]],
    ]);

    it('lists its applications', function (string $kind, string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($kind, $user) {
            $browser->random(['oauthState']);
            $page = sourceApp($lab, $kind, sourceConnected($kind));
            sourceUse($kind);
            $browser->login($user);
            $browser->get("$page?ui=svelte");
            $user === 'granted' && $browser->refusedWithoutTeamList();
        });
    })->with(['gitlab', 'gitea'])->with(['owner', 'member', 'granted']);

    it('is saved', function (string $kind, string $path, array $form, string $user = 'owner', array $attributes = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($kind, $path, $form, $user, $attributes) {
            $browser->random(['oauthState']);
            $page = sourceApp($lab, $kind, sourceConnected($kind, $attributes));
            if (($form['privateKeyId'] ?? null) === 'own') {
                $form['privateKeyId'] = sourceKey($lab);
            }
            $browser->login($user);
            $browser->post("$page/$path", $form, ['Content-Type' => 'application/json', ...ACCOUNT_JSON]);
            $browser->visit($page);
        });
    })->with(function () {
        $form = ['name' => 'Renamed <b>', 'apiUrl' => 'https://git.example.com/api', 'htmlUrl' => 'https://git.example.com//', 'customUser' => 'deploy', 'customPort' => '2222', 'clientId' => 'c2', 'clientSecretInput' => 's2', 'webhookToken' => 'w2', 'webhookSecret' => 'w2', 'groupName' => 'g', 'organization' => 'o', 'isSystemWide' => false, 'privateKeyId' => 'own',
            'webhook_endpoint' => 'https://coolify.example.com/', 'use_custom_webhook_endpoint' => false, 'custom_webhook_endpoint' => ''];
        $cases = [];
        foreach (['gitlab', 'gitea'] as $kind) {
            $cases += [
                "$kind all" => [$kind, 'save', $form],
                "$kind kept secrets" => [$kind, 'save', [...$form, 'clientSecretInput' => '', 'webhookToken' => '0', 'webhookSecret' => '0', 'groupName' => '', 'organization' => null, 'use_custom_webhook_endpoint' => '1', 'custom_webhook_endpoint' => 'https://hooks.example.com/x/']],
                "$kind bad" => [$kind, 'save', ['name' => ['a'], 'apiUrl' => 'x', 'customPort' => 'x', 'webhook_endpoint' => 'x', 'custom_webhook_endpoint' => 'y']],
                "$kind one error" => [$kind, 'save', [...$form, 'webhook_endpoint' => '']],
                "$kind foreign key" => [$kind, 'save', [...$form, 'privateKeyId' => 9999]],
                "$kind shared by an owner" => [$kind, 'save', [...$form, 'isSystemWide' => true]],
                "$kind by a member" => [$kind, 'save', $form, 'member'],
                "$kind checkbox" => [$kind, 'system-wide', [...$form, 'isSystemWide' => false]],
                "$kind checkbox on" => [$kind, 'system-wide', [...$form, 'isSystemWide' => true]],
                "$kind checkbox text" => [$kind, 'system-wide', [...$form, 'isSystemWide' => 'maybe'], 'root', ['is_system_wide' => true]],
                "$kind checkbox off by root" => [$kind, 'system-wide', [...$form, 'isSystemWide' => false, 'privateKeyId' => null], 'root', ['is_system_wide' => true]],
                "$kind checkbox by a member" => [$kind, 'system-wide', [...$form], 'member'],
                "$kind address" => [$kind, 'redirect-uri', ['webhook_endpoint' => 'https://coolify.example.com/']],
                "$kind own address" => [$kind, 'redirect-uri', ['webhook_endpoint' => 'https://coolify.example.com/', 'use_custom_webhook_endpoint' => true, 'custom_webhook_endpoint' => 'https://hooks.example.com/']],
                "$kind no address" => [$kind, 'redirect-uri', []],
                "$kind bad address" => [$kind, 'redirect-uri', ['webhook_endpoint' => ['a'], 'use_custom_webhook_endpoint' => 'maybe', 'custom_webhook_endpoint' => str_repeat('a', 2049)]],
                "$kind address by a member" => [$kind, 'redirect-uri', ['webhook_endpoint' => 'https://coolify.example.com/'], 'member'],
            ];
        }

        return $cases;
    });

    it('asks its provider', function (string $kind, array $http, string $user = 'owner', array $attributes = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($kind, $http, $user, $attributes) {
            $page = sourceApp($lab, $kind, sourceConnected($kind, $attributes));
            $browser->login($user);
            $browser->outside(http: $http);
            $browser->post("$page/test-connection", [], ACCOUNT_JSON);
            // A renewed token lasts two hours from now, and the runs start some seconds after each other.
            $row = DB::table("{$kind}_apps")->orderBy('id')->first();
            if (abs($row->expires_at - now()->timestamp - 7200) < 20) {
                DB::table("{$kind}_apps")->where('id', $row->id)->update(['expires_at' => 7200]);
            }
        });
    })->with(['gitlab', 'gitea'])->with([
        'works' => [[['match' => '/user', 'status' => 200, 'body' => '{"username":"ada <b>","login":"ada2"}']]],
        'without a name' => [[['match' => '/user', 'status' => 200, 'body' => '{}']]],
        'refused' => [[['match' => '/user', 'status' => 401, 'body' => '{"message":"401 <b>"}']]],
        'without a message' => [[['match' => '/user', 'status' => 500, 'body' => 'x']]],
        'renewed' => [[['match' => 'token', 'status' => 200, 'body' => '{"access_token":"new","refresh_token":"next","expires_in":7200}'], ['match' => '/user', 'status' => 200, 'body' => '{"username":"ada","login":"ada"}']], 'owner', ['expires_at' => 1]],
        'not renewed' => [[['match' => 'token', 'status' => 400, 'body' => '{"error_description":"The grant is <b>gone"}']], 'owner', ['expires_at' => 1]],
        'not connected' => [[], 'owner', ['access_token' => null]],
        'by a member' => [[], 'member'],
    ]);
});
