<?php

use App\Support\Reicons;
use Illuminate\Support\Facades\DB;

const ACCOUNT_JSON = ['Accept' => 'application/json', 'X-Requested-With' => 'XMLHttpRequest'];

/** Signs in. "guarded", the admin of the bakery, has no second factor here, or the page would be the challenge. */
function accountLogin(LaravelGoWebBrowser $browser, string $user): void
{
    if ($user === 'guarded') {
        DB::table('users')->where('name', 'guarded')->update(['two_factor_secret' => null, 'two_factor_recovery_codes' => null, 'two_factor_confirmed_at' => null]);
    }
    expect($browser->login($user)->location())->not->toContain('two-factor');
}

/** The server that runs Coolify, with a key of its own team. Without the key, no command reaches it. */
function accountLocalhost(): void
{
    richWebServer();
    settingsLocalhost();
    DB::table('private_keys')->where('uuid', 'server-key')->update(['team_id' => 0]);
}

/** Two entries of the changelog, which a checkout does not have. */
function accountChangelog(): void
{
    $path = base_path('changelogs/2026-01.json');
    if (! is_dir(dirname($path))) {
        mkdir(dirname($path));
    }
    file_put_contents($path, json_encode(['entries' => [
        ['tag_name' => 'v4.0.1', 'title' => 'First', 'content' => "# Title\n\n## Fixes\n\n- one **bold** and *thin* https://coolify.io/docs text\n- [link](https://a.example/x)\n\n`code`", 'published_at' => '2026-01-02T03:04:05.000000Z'],
        ['tag_name' => 'v4.0.2', 'title' => 'Second', 'content' => "Plain https://coolify.io/a?b=1&c=2\n\n1. x", 'published_at' => '2026-01-03T03:04:05.000000Z'],
        ['tag_name' => 'v4.0.3', 'title' => 'Third', 'content' => 'Same time', 'published_at' => '2026-01-03T03:04:05.000000Z'],
        ['tag_name' => 'v9', 'title' => 'Future', 'content' => 'x', 'published_at' => '2099-01-03T03:04:05.000000Z'],
        ['tag_name' => 'v10', 'title' => '', 'content' => 'x', 'published_at' => '2026-01-03T03:04:05.000000Z'],
    ]]));
    register_shutdown_function(fn () => @unlink($path));
}

describe('account shell', function () {
    it('serves the icon sprite', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            expect($browser->get('/reicons.svg')->body)->toBe(Reicons::sprite());
        });
    });

    it('switches the team', function (string $user, mixed $team) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $team) {
            $browser->login($user);
            $browser->visit('/projects');
            $browser->post('/shell/team', ['team_id' => $lab->ids['teams'][$team] ?? $team], ['X-Inertia' => 'true']);
            $browser->visit('/projects');
        });
    })->with(['owner', 'member', 'undecided'])->with(['garage', 'bakery', 'strict', '', 'x', '999']);

    it('needs a user and a token', function (string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($path) {
            $runtime = $browser->runtime;
            $browser->on('php')->get('/login?ui=svelte');
            $browser->on($runtime)->post($path, [], ACCOUNT_JSON);
            $browser->login('owner');
            $browser->post($path, [], ['X-XSRF-TOKEN' => 'x', ...ACCOUNT_JSON]);
        });
    })->with(['/shell/team', '/shell/feedback', '/shell/whats-new/read', '/profile/appearance/interface', '/admin/search', '/select-team']);

    it('remembers the view of a list', function (string $page, mixed $view) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($page, $view) {
            $browser->login();
            $browser->post("/shell/list-view/$page", ['view' => $view], ACCOUNT_JSON);

            return $browser->cookie('coolify_'.$browser->lab->ids['users']['owner']."_{$page}_view");
        });
    })->with([['projects', 'table'], ['projects', 'grid'], ['projects', 'canvas'], ['unknown', 'grid'], ['servers', '']]);

    it('selects a team', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user) {
            $browser->login($user);
            $browser->get('/select-team?ui=svelte');
            foreach (['', '999', $lab->ids['teams']['strict'], $lab->ids['teams']['garage']] as $team) {
                $browser->post('/select-team?ui=svelte', ['team_id' => $team], ['Referer' => LaravelGoWebLab::ORIGIN.'/select-team?ui=svelte']);
                $browser->get('/select-team?ui=svelte');
            }
            $browser->visit('/projects');
        });
    })->with(['undecided', 'owner', 'member']);

    it('lists the running deployments that the user may see', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $app = DB::table('applications')->where('uuid', 'app-shop')->first();
            $other = (array) $app;
            unset($other['id']);
            $hidden = DB::table('applications')->insertGetId([...$other, 'uuid' => 'app-hidden', 'environment_id' => DB::table('environments')->where('uuid', 'env-blog')->value('id')]);
            $gone = DB::table('applications')->insertGetId([...$other, 'uuid' => 'app-gone', 'deleted_at' => now()]);
            $foreign = DB::table('applications')->insertGetId([...$other, 'uuid' => 'app-foreign', 'environment_id' => DB::table('environments')->where('uuid', 'env-cars')->value('id')]);
            foreach ([[$app->id, 'queued', 0], [$app->id, 'in_progress', 7], [$app->id, 'finished', 0], [$hidden, 'queued', 0], [$gone, 'in_progress', 0], [$foreign, 'queued', 0]] as $i => [$id, $status, $pull]) {
                DB::table('application_deployment_queues')->insert(['application_id' => $id, 'deployment_uuid' => "deployment-$i", 'status' => $status, 'pull_request_id' => $pull,
                    'application_name' => "App $i", 'server_name' => 'Node 10', 'deployment_url' => "/x/$i", 'server_id' => 1]);
            }
            $browser->login($user);
            $browser->get('/shell/deployments', ACCOUNT_JSON);
        });
    })->with(['owner', 'member', 'granted', 'root']);

    it('saves starred pages', function (array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form) {
            $browser->login();
            $token = rawurldecode($browser->cookies['XSRF-TOKEN-HTTP']);
            $browser->send('PUT', '/profile/starred-menu-items', $form, ['Content-Type' => 'application/json', 'X-XSRF-TOKEN' => $token, ...ACCOUNT_JSON]);
            $browser->send('PUT', '/profile/starred-menu-items', $form, ['Content-Type' => 'application/json', 'X-XSRF-TOKEN' => $token, ...ACCOUNT_JSON]);
        });
    })->with([
        'items' => [['menu' => 'server', 'items' => ['server.proxy', 'server.unknown', 'project.index', 'server.advanced']]],
        'new menu' => [['menu' => 'application', 'items' => ['project.application.deployment.index']]],
        'empty list' => [['menu' => 'server', 'items' => []]],
        'nothing' => [[]],
        'bad menu' => [['menu' => 'x', 'items' => 'x']],
        'bad items' => [['menu' => 'server', 'items' => ['a', 'a', '', 5, str_repeat('a', 101)]]],
        'too many' => [['menu' => 'server', 'items' => array_map(fn (int $i): string => "server.$i", range(1, 51))]],
    ]);

    it('keeps the interface', function (mixed $interface) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($interface) {
            $browser->login('member');
            $browser->get('/profile/appearance?ui=svelte');
            $browser->post('/profile/appearance/interface', ['interface' => $interface], ACCOUNT_JSON);
            $browser->post('/profile/appearance/interface', ['interface' => $interface], ['X-Forwarded-Proto' => 'https', ...ACCOUNT_JSON]);
            $browser->visit('/profile/appearance');

            return $browser->cookie('coolify_ui_stack');
        });
    })->with(['svelte', 'livewire', 'x', '', [['a']]])->skip(getenv('COOLIFY_GO_ONLY') === 'true', 'Without PHP there is one interface');

    it('hides the instance admin page', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $browser->login($user);
            $browser->get('/admin?ui=svelte');
            $browser->visit('/admin');
            foreach (['search', 'switch-user', 'back'] as $action) {
                $browser->post("/admin/$action", ['search' => 'a', 'userId' => 1], ACCOUNT_JSON);
            }
        });
    })->with(['root', 'owner']);
});

describe('account feedback', function () {
    it('goes to the Cloud API', function (array $form, array $http, int $times = 1) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $http, $times) {
            $browser->login();
            $browser->outside(http: $http);
            for ($i = 0; $i < $times; $i++) {
                $browser->post('/shell/feedback', $form, ACCOUNT_JSON);
            }
        });
    })->with([
        'sent' => [['subject' => ' A <b> & "c" ', 'description' => "It does\nnot work `x`"], [['match' => 'api/feedback', 'status' => 200]]],
        'refused' => [['subject' => 'Help', 'description' => 'It does not work'], [['match' => 'api/feedback', 'status' => 500]]],
        'empty' => [[], []],
        'short' => [['subject' => 'x', 'description' => 'y'], []],
        'long' => [['subject' => str_repeat('x', 601), 'description' => str_repeat('y', 1001)], []],
        'limit' => [['subject' => 'Help', 'description' => 'It does not work'], [['match' => 'api/feedback', 'status' => 200]], 4],
    ]);
});

describe('account changelog', function () {
    it('has the read state of the user', function (string $user) {
        accountChangelog();
        $page = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            // PHP keeps the HTML of each entry in the cache, where Go reads it.
            $runtime = $browser->runtime;
            $browser->login($user);
            $browser->on('php')->get('/shell/whats-new', ACCOUNT_JSON);
            $browser->on($runtime);
            $first = $browser->get('/shell/whats-new', ACCOUNT_JSON);
            foreach (['v4.0.2', '', 'unknown', str_repeat('x', 256)] as $tag) {
                $browser->post('/shell/whats-new/read', ['identifier' => $tag], ACCOUNT_JSON);
            }
            $browser->get('/shell/whats-new', ACCOUNT_JSON);
            $browser->post('/shell/whats-new/read-all', [], ACCOUNT_JSON);
            $browser->get('/shell/whats-new', ACCOUNT_JSON);
            $browser->post('/shell/whats-new/fetch', [], ACCOUNT_JSON);
            $browser->post('/shell/whats-new/announcement/dismiss', [], ACCOUNT_JSON);
            $browser->post('/shell/whats-new/announcement/dismiss', [], ACCOUNT_JSON);
            $browser->visit('/projects');

            return json_decode($first->body);
        });
        expect($page->entries)->toHaveCount(3)->and($page->unreadCount)->toBe(3);
    })->with(['owner', 'member']);
});

describe('account upgrade status', function () {
    it('reads the status file of the instance server', function (string $user, string $content, array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $content, $settings) {
            accountLocalhost();
            DB::table('instance_settings')->update(['new_version_available' => true, ...$settings]);
            $browser->login($user);
            $browser->outside([['match' => '.upgrade-status', 'stdout' => $content]]);
            $browser->get('/shell/upgrade/status', ACCOUNT_JSON);
        });
    })->with([
        'no admin' => ['owner', ''],
        'nothing' => ['root', ''],
        'step' => ['root', '3|Pulling images|'.gmdate('c')],
        'old' => ['root', '3|Pulling images|2020-01-01T00:00:00+00:00'],
        'error' => ['root', 'error|No space left|'.gmdate('c')],
        'done' => ['root', '6|Done|'.gmdate('c')],
        'no time' => ['root', '3|Pulling images|'],
        'bad time' => ['root', '3|Pulling images|never'],
        'custom' => ['root', '6|Done|'.gmdate('c'), ['update_channel' => 'custom', 'update_custom_tag' => 'pr-12']],
    ]);
});

describe('account upgrade start', function () {
    it('starts after the answer', function (string $user, bool $starts, array $settings = [], array $ssh = [], array $http = [], bool $server = true) {
        $started = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $starts, $settings, $ssh, $http, $server) {
            if ($server) {
                accountLocalhost();
            }
            instanceSettingsRow(['new_version_available' => true, ...$settings]);
            $browser->login($user);
            $browser->outside($ssh, [...$http, ['match' => 'versions.json', 'body' => ['stable' => ['coolify' => ['version' => '99.1.0'], 'helper' => ['version' => '1.0.20']]]]]);
            $browser->post('/shell/upgrade/start', [], ACCOUNT_JSON);
            // The update runs after the answer. It is over when it made the calls of the case and does nothing more for two seconds.
            $seen = null;
            for ($quiet = 0, $i = 0; $quiet < 20 && $i < 200; $i++) {
                $calls = json_encode($browser->lab->world->transcript());
                $activities = DB::table('activity_log')->count();
                $waits = ($starts && $activities === 0) || ($ssh !== [] && ! str_contains($calls, '.upgrade-status'));
                $now = json_encode([$calls, $activities, DB::table('instance_settings')->value('new_version_available')]);
                $quiet = $now === $seen && ! $waits ? $quiet + 1 : 0;
                $seen = $now;
                usleep(100_000);
            }

            return DB::table('activity_log')->exists();
        });
        expect($started)->toBe($starts);
    })->with([
        'no admin' => ['owner', false],
        'new version' => ['root', true],
        'other registry' => ['root', true, ['docker_registry_url' => 'ghcr.io', 'helper_version' => '1.0.9']],
        'nightly' => ['root', true, ['update_channel' => 'nightly']],
        'custom image' => ['root', true, ['update_channel' => 'custom', 'update_custom_tag' => 'pr-12']],
        'custom image without a tag' => ['root', false, ['update_channel' => 'custom', 'update_custom_tag' => null]],
        'running upgrade' => ['root', false, [], [['match' => '.upgrade-status', 'stdout' => '3|Pulling images|'.gmdate('c')]]],
        'stopped upgrade' => ['root', true, [], [['match' => '.upgrade-status', 'stdout' => '3|Pulling images|2020-01-01T00:00:00+00:00']]],
        'older version' => ['root', false, [], [], [['match' => 'versions.json', 'body' => ['stable' => ['coolify' => ['version' => '4.0.0'], 'helper' => ['version' => '1.0.1']]]]]],
        'no CDN' => ['root', true, [], [], [['match' => 'versions.json', 'status' => 500]]],
        'no server' => ['root', false, [], [], [], false],
    ]);

    it('needs a user', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->get('/login?ui=svelte');
            $browser->post('/shell/upgrade/start', [], ACCOUNT_JSON);
        });
    });
});
