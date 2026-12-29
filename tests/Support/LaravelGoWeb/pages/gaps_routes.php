<?php

use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

foreach (['account', 'account_sources'] as $page) {
    require_once __DIR__."/$page.php";
}

/** The entry that the page of a source writes before it sends the user to the provider. */
function gapsSetupState(LaravelGoWebLab $lab, string $kind, array $entry = [], string $state = 'given'): void
{
    [$prefix, $id] = $kind === 'github' ? ['github-app-setup-state', 'github_app_id'] : ["$kind-app-oauth-state", "{$kind}_app_id"];
    $entry += [$id => DB::table("{$kind}_apps")->where('uuid', "$kind-one")->value('id'), 'team_id' => $lab->ids['teams']['bakery'], 'user_id' => $lab->ids['users']['owner']];
    Cache::put("$prefix:".hash('sha256', $state), $entry, 3600);
}

/** A key as GitHub makes it for a new app. */
function gapsAppKey(): string
{
    static $pem;
    if ($pem === null) {
        openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048]), $pem);
    }

    return $pem;
}

/** Tokens last from now, and the runs start some seconds after each other. */
function gapsLifetime(string $kind): void
{
    $row = DB::table("{$kind}_apps")->where('uuid', "$kind-one")->first();
    DB::table("{$kind}_apps")->where('id', $row->id)->update(['expires_at' => (int) round(($row->expires_at - now()->timestamp) / 60) * 60]);
}

/** The message for the next page, and the secrets that the callback saved. */
function gapsSourceSecrets(LaravelGoWebBrowser $browser, string $table): void
{
    $browser->log[] = array_intersect_key($browser->lab->rawSession($browser->sessionId()), ['error' => 1, 'success' => 1]);
    foreach (DB::table($table)->orderBy('id')->get() as $row) {
        $secrets = [];
        foreach (['client_secret', 'webhook_secret', 'access_token', 'refresh_token'] as $column) {
            $secrets[$column] = isset($row->$column) ? decrypt($row->$column, false) : null;
        }
        $browser->log[] = [$row->uuid, $secrets];
    }
}

describe('routes without a page', function () {
    it('keeps old links', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            if ($user !== 'guest') {
                $browser->login($user);
            }
            $production = '/project/project-shop/environment/env-production';
            $paths = ['/security', '/vulnerabilities?b=2&a=1%20x&c[]=3', '/backups?', '/security/?q=%C3%A4+b&ui=svelte',
                "$production/application/app-shop/backups/backup-1/s3?a=b", "$production/application/app-shop/backups/n%20o/retention", "$production/application/app-shop/servers",
                "$production/service/service-shop/storage-backups/backup-1/s3", "$production/service/service-shop/storage-backups/backup-1/retention",
                "$production/service/service-shop/part-1/backups/backup-1/s3", "$production/service/service-shop/part-1/backups/backup-1/retention",
                ...array_map(fn (string $section): string => "$production/database/postgres-shop/backups/n%20o%26$section", ['', '/executions', '/danger', '/s3', '/retention?a=b', '/none']),
                '/project/project-cars/environment/none/database/none/backups/x/s3'];
            foreach ($paths as $path) {
                $browser->get($path);
            }
            $browser->visit('/backups?status=failed');
            $browser->visit($paths[4]);
            $browser->visit("$production/database/postgres-shop/backups/backup-1");
            $browser->post("$production/application/app-shop/servers");
            $browser->send('DELETE', "$production/application/app-shop/servers", null);
        });
    })->with(['guest', 'owner', 'granted', 'undecided', 'root']);

    it('sends an unknown path home', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            if ($user !== 'guest') {
                $browser->login($user);
            }
            foreach (['/nothing', '/a/b%20c/d?x=1', '/server/', '/project/x/y/z', '/nothing?ui=svelte', '/%C3%A4', '/_nothing'] as $path) {
                $browser->get($path);
            }
            $browser->get('/nothing', ACCOUNT_JSON);
            $browser->visit('/nothing');
            $browser->setCookie('coolify_ui_stack', 'svelte');
            $browser->get('/nothing');
            $browser->visit('/nothing');
            $browser->post('/nothing', ['a' => 'b']);
            $browser->post('/nothing', ['a' => 'b'], ['X-XSRF-TOKEN' => null]);
            $browser->send('PUT', '/nothing', ['a' => 'b']);
            $browser->send('HEAD', '/nothing', null);
        });
    })->with(['guest', 'owner', 'member', 'undecided', 'new', 'root']);

    it('leaves the other paths of the API to PHP', function (string $user) {
        inGo(function (LaravelGoWebBrowser $browser) use ($user) {
            if ($user !== 'guest') {
                $browser->login($user);
            }
            foreach (['livewire', 'svelte'] as $ui) {
                $browser->setCookie('coolify_ui_stack', $ui);
                foreach ([['POST', '/api/feedback'], ['GET', '/api/nothing'], ['GET', '/api']] as [$method, $path]) {
                    $reply = $browser->send($method, $path, null);
                    // Without PHP, this program has no such path.
                    expect([$reply->status, $reply->header('X-Coolify-Runtime')])->toBe(getenv('COOLIFY_GO_ONLY') === 'true' ? [404, null] : [501, 'unported']);
                }
            }
            expect($browser->get('/apis')->header('X-Coolify-Runtime'))->toBeNull();
        });
    })->with(['guest', 'owner', 'new']);

    it('sends a test event to the root team', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            if ($user !== 'guest') {
                $browser->login($user);
            }
            $reply = $browser->get('/realtime');
            $browser->log[] = $reply->status === 200 ? $reply->body : null;
        });
    })->with(['guest', 'owner', 'undecided', 'root']);
});

describe('the return from GitHub', function () {
    $made = fn (array $changes = []): array => ['id' => 77, 'slug' => 'bakery-app', 'client_id' => 'Iv1', 'client_secret' => 'new secret', 'pem' => gapsAppKey(), 'webhook_secret' => 'new hook', 'owner' => ['login' => 'acme', 'type' => 'Organization'], ...$changes];

    it('stores the credentials of a new app', function (array $answer, array $attributes = [], int $status = 201) use ($made) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($answer, $attributes, $status, $made) {
            sourceApp($lab, 'github', $attributes);
            $browser->login();
            gapsSetupState($lab, 'github', ['action' => 'manifest']);
            $browser->outside(http: [['match' => '/app-manifests/abc123/conversions', 'status' => $status, 'body' => json_encode($made($answer))]]);
            $browser->get('/webhooks/source/github/redirect?code=%20abc123%20&state=given');
            gapsSourceSecrets($browser, 'github_apps');
            // The state works once.
            $browser->get('/webhooks/source/github/redirect?code=abc123&state=given');
        });
    })->with([
        'wanted organization' => [[], ['organization' => '/ACME/']],
        'no organization' => [[]],
        'other organization' => [['owner' => ['login' => 'other<b>', 'type' => 'Organization']], ['organization' => 'acme&co']],
        'own account' => [['owner' => ['login' => 'ada', 'type' => 'User']], ['organization' => 'acme']],
        'own account as wanted' => [['owner' => ['login' => 'ada', 'type' => 'User']]],
        'enterprise account' => [['owner' => ['login' => 'corp', 'type' => 'Enterprise']], ['organization' => 'corp']],
        'without an owner' => [['owner' => null], ['organization' => 'acme']],
        'enterprise server' => [[], ['api_url' => 'https://git.example.com/api/v3', 'html_url' => 'https://git.example.com']],
        'without a slug' => [['slug' => '']],
        'without a key' => [['pem' => null]],
        'wrong key' => [['pem' => 'nope']],
        'refused code' => [['message' => 'Not Found'], [], 404],
    ]);

    it('refuses other returns', function (string $user, string $query, array $entry = [], array $attributes = [], bool $registered = false, array $headers = [], string $page = 'redirect') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $query, $entry, $attributes, $registered, $headers, $page) {
            sourceApp($lab, 'github', $registered ? sourceRegistered($lab, $attributes) : $attributes);
            if ($user !== 'guest') {
                $browser->login($user);
            }
            $ids = fn (mixed $value): mixed => is_string($value) && str_contains($value, '.') ? data_get($lab->ids, $value) : $value;
            gapsSetupState($lab, 'github', array_map($ids, $entry + ['action' => $page === 'install' ? 'install' : 'manifest']));
            $browser->get("/webhooks/source/github/$page?$query", $headers);
            $browser->setCookie('coolify_ui_stack', 'svelte');
            $browser->get("/webhooks/source/github/$page?$query", $headers);
            sourceState($browser, 'github-app-setup-state', 'given');
        });
    })->with(function () {
        $valid = 'code=abc&state=given';
        $install = 'setup_action=install&installation_id=21&state=given';
        $cases = [];
        foreach (['redirect' => $valid, 'install' => $install] as $page => $query) {
            $rest = $page === 'install' ? [[], true, [], 'install'] : [[], false, [], 'redirect'];
            $cases["$page guest"] = ['guest', $query, [], ...$rest];
            $cases["$page state of another user"] = ['root', $query, [], ...$rest];
            $cases["$page state without a user"] = ['owner', $query, ['user_id' => null], ...$rest];
            $cases["$page member"] = ['member', $query, ['user_id' => 'users.member'], ...$rest];
            $cases["$page member with grants"] = ['granted', $query, ['user_id' => 'users.granted'], ...$rest];
            $cases["$page user of another team"] = ['new', $query, ['user_id' => 'users.new'], ...$rest];
            $cases["$page app of another team"] = ['owner', $query, ['team_id' => 'teams.garage'], ...$rest];
            $cases["$page deleted app"] = ['owner', $query, ['github_app_id' => 999], ...$rest];
            $cases["$page shared app"] = ['owner', $query, [], ['is_system_wide' => true], ...array_slice($rest, 1)];
            $cases["$page other action"] = ['owner', $query, ['action' => 'other'], ...$rest];
            $cases["$page unknown state"] = ['owner', str_replace('given', 'other', $query), [], ...$rest];
            $cases["$page no state"] = ['owner', str_replace('given', '%20', $query), [], ...$rest];
            $cases["$page unknown state as JSON"] = ['owner', str_replace('given', 'other', $query), [], $rest[0], $rest[1], ACCOUNT_JSON, $page];
        }

        return [
            ...$cases,
            'without a code' => ['owner', 'state=given'],
            'with an empty code' => ['owner', 'code=%20&state=given', [], [], false, ACCOUNT_JSON],
            'registered app' => ['owner', $valid, [], [], true],
            'app with an ID only' => ['owner', $valid, [], ['app_id' => 5]],
            'install without an action' => ['owner', 'installation_id=21&state=given', [], [], true, [], 'install'],
            'install with another action' => ['owner', 'setup_action=request&installation_id=21&state=given', [], [], true, [], 'install'],
            'install without an ID' => ['owner', 'setup_action=install&state=given', [], [], true, [], 'install'],
            'install with a path as ID' => ['owner', 'setup_action=install&installation_id=2/1&state=given', [], [], true, ACCOUNT_JSON, 'install'],
        ];
    });

    $installation = fn (int $id, array $body = [], int $status = 200, array $more = []): array => ['match' => "/app/installations/$id", 'status' => $status, 'body' => json_encode([...['app_id' => 10, 'account' => ['id' => 5, 'login' => 'acme'], 'permissions' => ['deployments' => 'write']], ...$body]), ...$more];

    it('stores an installation', function (array $http, array $attributes = [], string $user = 'owner', array $headers = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($http, $attributes, $user, $headers) {
            $browser->random(['Authorization', 'authorization', 'uuid']);
            $valid = ($attributes['key'] ?? 'valid') === 'valid';
            $foreign = ($attributes['key'] ?? '') === 'foreign' ? ['private_key_id' => sourceKey($lab, 'garage')] : [];
            sourceApp($lab, 'github', sourceRegistered($lab, [...array_diff_key($attributes, ['key' => 1]), ...($valid ? [] : ($foreign ?: ['private_key_id' => sourceKey($lab, name: 'Invalid', valid: false)]))]));
            $browser->login($user);
            gapsSetupState($lab, 'github', ['action' => 'install', 'user_id' => $lab->ids['users'][$user]]);
            $browser->outside(http: $http);
            $browser->get('/webhooks/source/github/install?setup_action=install&installation_id=21&state=given', $headers);
            gapsSourceSecrets($browser, 'github_apps');
        });
    })->with([
        'first' => [[$installation(21)], ['installation_id' => null]],
        'the same' => [[$installation(21, ['permissions' => null, 'account' => null])], ['installation_id' => 21, 'deployments' => 'read']],
        'again on the same account' => [[$installation(21), $installation(20)]],
        'after the old one is gone' => [[$installation(21), $installation(20, [], 404)]],
        'on another account' => [[$installation(21), $installation(20, ['account' => ['id' => 6]])], ['installation_account' => 'old', 'deployments' => 'read', 'runner_group_id' => 4]],
        'while GitHub does not tell the old one' => [[$installation(21), $installation(20, [], 500)]],
        'of another app' => [[$installation(21, ['app_id' => 11])]],
        'of another app as JSON' => [[$installation(21, ['app_id' => 11])], [], 'owner', ACCOUNT_JSON],
        'refused' => [[$installation(21, ['message' => 'Bad <b>credentials'], 401)]],
        'refused without a reason' => [[['match' => '/app/installations/21', 'status' => 404, 'body' => 'x']]],
        'not an object' => [[['match' => '/app/installations/21', 'status' => 200, 'body' => '"x"']]],
        'wrong key' => [[], ['key' => 'invalid']],
        'key of another team' => [[], ['key' => 'foreign']],
        'without a key' => [[], ['private_key_id' => null]],
        'without an app ID' => [[], ['app_id' => null]],
    ]);

    it('keeps one source for each installation', function () use ($installation) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($installation) {
            $browser->random(['Authorization', 'authorization']);
            $app = sourceRegistered($lab);
            sourceApp($lab, 'github', $app);
            sourceApp($lab, 'github', [...$app, 'uuid' => 'github-foreign', 'installation_id' => 21, 'team_id' => $lab->ids['teams']['garage']]);
            sourceApp($lab, 'github', [...$app, 'uuid' => 'github-two', 'installation_id' => 21, 'name' => 'Second']);
            $browser->login();
            gapsSetupState($lab, 'github', ['action' => 'install']);
            $browser->outside(http: [$installation(21, ['account' => ['id' => 7, 'login' => 'second']]), $installation(20)]);
            $browser->get('/webhooks/source/github/install?setup_action=install&installation_id=21&state=given');
        });
    });

    it('copies a shared source for an admin of the instance', function () use ($installation) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($installation) {
            $browser->random(['Authorization', 'authorization', 'uuid']);
            DB::table('team_user')->insert(['user_id' => $lab->ids['users']['root'], 'team_id' => $lab->ids['teams']['bakery'], 'role' => 'member', 'created_at' => now(), 'updated_at' => now()]);
            DB::table('users')->where('id', $lab->ids['users']['root'])->update(['current_team_id' => 0]);
            sourceApp($lab, 'github', sourceRegistered($lab, ['is_system_wide' => true]));
            $browser->login('root');
            gapsSetupState($lab, 'github', ['action' => 'install', 'user_id' => $lab->ids['users']['root']]);
            $browser->outside(http: [$installation(21, ['account' => ['id' => 7, 'login' => 'second']]), $installation(20)]);
            $browser->get('/webhooks/source/github/install?setup_action=install&installation_id=21&state=given');
        });
    });

    it('opens the team that started the setup', function () use ($made) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($made) {
            sourceApp($lab, 'github', ['team_id' => $lab->ids['teams']['garage']]);
            $browser->login();
            gapsSetupState($lab, 'github', ['action' => 'manifest', 'team_id' => $lab->ids['teams']['garage']]);
            $browser->outside(http: [['match' => '/app-manifests/abc/conversions', 'status' => 201, 'body' => json_encode($made())]]);
            $browser->get('/webhooks/source/github/redirect?code=abc&state=given');
        });
    });

    it('opens the source of a changed installation', function (string $user, string $id, array $attributes = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $id, $attributes) {
            sourceApp($lab, 'github', sourceRegistered($lab, $attributes));
            $browser->login($user);
            $browser->get("/webhooks/source/github/install?setup_action=update&installation_id=$id");
        });
    })->with([['owner', '20'], ['owner', '0020'], ['member', '20'], ['owner', '21'], ['root', '20'], ['root', '20', ['is_system_wide' => true]]]);
});

describe('the return from GitLab and Gitea', function () {
    $tokens = fn (string $body, int $status = 200): array => [['match' => 'token', 'status' => $status, 'body' => $body]];

    it('stores the tokens', function (string $kind, array $http, array $attributes = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($kind, $http, $attributes) {
            sourceApp($lab, $kind, sourceConnected($kind, ['access_token' => null, 'refresh_token' => null, 'expires_at' => now()->timestamp, 'redirect_uri' => "https://coolify.test/webhooks/source/$kind/redirect", ...$attributes]));
            $browser->login();
            gapsSetupState($lab, $kind);
            $browser->outside(http: $http);
            $browser->get("/webhooks/source/$kind/redirect?code=a%2Bb&state=given");
            gapsLifetime($kind);
            gapsSourceSecrets($browser, "{$kind}_apps");
            $browser->get("/webhooks/source/$kind/redirect?code=a%2Bb&state=given");
        });
    })->with(['gitlab', 'gitea'])->with([
        'works' => [$tokens('{"access_token":"new","refresh_token":"next","expires_in":600}')],
        'without a lifetime' => [$tokens('{"access_token":"new","refresh_token":"next"}'), ['redirect_uri' => null, 'html_url' => 'https://git.example.com/sub/']],
        'without a token' => [$tokens('{"refresh_token":"next"}')],
        'without a refresh token' => [$tokens('{"access_token":"new"}')],
        'not JSON' => [$tokens('<html>')],
        'refused' => [$tokens('{"error_description":"The grant is <b>gone"}', 400)],
        'refused without a reason' => [$tokens('x', 500)],
        'blocked address' => [[], ['html_url' => 'http://169.254.169.254']],
    ]);

    it('refuses other returns', function (string $kind, string $user, string $query, array $entry = [], array $attributes = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($kind, $user, $query, $entry, $attributes) {
            sourceApp($lab, $kind, sourceConnected($kind, $attributes));
            $browser->onlyRefusals($user === 'guest');
            if ($user !== 'guest') {
                $browser->login($user);
            }
            $entry = array_map(fn (mixed $value): mixed => is_string($value) ? data_get($lab->ids, $value) : $value, $entry);
            gapsSetupState($lab, $kind, isset($entry['id']) ? ["{$kind}_app_id" => $entry['id']] : $entry);
            $browser->get("/webhooks/source/$kind/redirect?$query");
            sourceState($browser, "$kind-app-oauth-state", 'given');
        });
    })->with(['gitlab', 'gitea'])->with([
        'guest' => ['guest', 'code=a&state=given'],
        'no code' => ['owner', 'state=given'],
        'zero as code' => ['owner', 'code=0&state=given'],
        'no state' => ['owner', 'code=a'],
        'unknown state' => ['owner', 'code=a&state=other'],
        'state of another user' => ['member', 'code=a&state=given'],
        'state without a user' => ['owner', 'code=a&state=given', ['user_id' => null]],
        'state of another team' => ['owner', 'code=a&state=given', ['team_id' => 'teams.garage']],
        'member' => ['member', 'code=a&state=given', ['user_id' => 'users.member']],
        'member with grants' => ['granted', 'code=a&state=given', ['user_id' => 'users.granted']],
        'shared source' => ['owner', 'code=a&state=given', [], ['is_system_wide' => true]],
        'deleted source' => ['owner', 'code=a&state=given', ['id' => 999]],
    ]);
});
