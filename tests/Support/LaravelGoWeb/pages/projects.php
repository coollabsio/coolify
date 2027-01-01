<?php

use Illuminate\Support\Facades\DB;

describe('project pages', function () {
    it('have the same props for each access', function (string $user, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $path) {
            accountLogin($browser, $user);
            $browser->get("$path?ui=svelte");
            $browser->visit($path);
        });
    })->with(['root', 'owner', 'member', 'granted', 'guarded'])->with(['/projects', '/project/project-shop', '/project/project-empty']);

    it('hide records without a grant', function () {
        $page = inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->login('granted');

            return [$browser->visit('/projects')->page(), $browser->visit('/project/project-shop')->page(), $browser->visit('/project/project-blog')->status];
        });
        expect(array_column($page[0]->props->projects, 'uuid'))->toBe(['project-shop'])
            ->and($page[0]->props->projects[0]->resourceCount)->toBe(2)
            ->and(array_column($page[1]->props->environments, 'uuid'))->toBe(['env-production', 'env-staging'])
            ->and($page[1]->props->environments[0]->settingsHref)->toBeNull()
            ->and($page[1]->props->environments[1]->settingsHref)->not->toBeNull()
            ->and($page[2])->toBe(404);
    });

    it('answer 404 for a project of another team', function (string $user, string $uuid, array $headers) {
        $status = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $uuid, $headers) {
            accountLogin($browser, $user);

            return $browser->visit("/project/$uuid", $headers)->status;
        });
        expect($status)->toBe(404);
    })->with([
        'other team' => ['member', 'project-cars'], 'instance admin' => ['root', 'project-shop'], 'grant in the wrong team' => ['granted', 'project-cars'],
        'unknown' => ['owner', 'project-none'],
    ])->with(['page' => [[]], 'json' => [['Accept' => 'application/json']]]);

    it('open a project of another team of the user in that team', function () {
        $team = inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->login();
            $browser->visit('/project/project-cars', ['Purpose' => 'prefetch']);
            $before = $browser->session()['data']['currentTeam'];
            $page = $browser->visit('/project/project-cars')->page();
            $browser->visit('/projects');

            return [$before, $page->props->auth->team->name, $browser->session()['data']['currentTeam'], array_column($page->props->breadcrumbs->switchers[0]->items, 'uuid')];
        });
        expect($team[0])->not->toBe($team[2])->and($team[1])->toBe('Garage')->and($team[3])->toBe(['project-cars']);
    });

    it('remember the view', function (string $page, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($page, $path) {
            $browser->login();
            foreach (['table', 'list', 'grid', 'canvas', '<script>'] as $view) {
                $browser->visit("$path?view=".rawurlencode($view));
                $browser->visit($path);
            }
            $name = "coolify_1_{$page}_view";
            foreach (['canvas', 'table', 'nothing'] as $view) {
                $browser->cookies[$name] = $view;
                $browser->visit($path);
                $browser->setCookie($name, $view);
                $browser->visit($path);
            }
            $browser->visit("$path?view[]=table");
        });
    })->with([['projects', '/projects'], ['project', '/project/project-shop']]);

    it('show the coolify.json state', function (?array $revision, array $link, string $label) {
        $config = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($revision, $link) {
            $id = DB::table('environment_config_links')->insertGetId([
                'uuid' => 'link-one', 'environment_id' => DB::table('environments')->where('uuid', 'env-production')->value('id'), 'mode' => 'git', ...$link,
            ]);
            foreach ($revision === null ? [] : [['status' => 'failed'], $revision, ['status' => 'skipped'], ['status' => 'superseded']] as $i => $row) {
                DB::table('environment_config_revisions')->insert(['uuid' => "revision-$i", 'link_id' => $id, 'trigger' => 'push', ...$row]);
            }
            $browser->login('member');

            return $browser->visit('/project/project-shop')->page()->props->environments[0]->config;
        });
        expect($config->label)->toBe($label);
    })->with([
        'suspended' => [['status' => 'applied'], ['suspended_at' => '2026-01-01 00:00:00'], 'Sync paused'],
        'first push' => [null, [], 'Not synced yet'],
        'first file' => [null, ['mode' => 'api'], 'Not synced yet'],
        'applied' => [['status' => 'applied', 'commit_sha' => '0123456789abcdef'], [], 'Synced'],
        'applying' => [['status' => 'applying'], [], 'Applying'],
        'planned' => [['status' => 'planned', 'commit_sha' => '0123456789abcdef'], [], 'Applying'],
        'one change' => [['status' => 'waiting_approval', 'plan' => '{"changes":[{"kind":"remove","key":"a"}]}'], [], 'Needs approval'],
        'two changes' => [['status' => 'waiting_approval', 'plan' => '{"changes":[{},{}]}'], [], 'Needs approval'],
        'no changes' => [['status' => 'waiting_approval'], [], 'Needs approval'],
        'failed' => [['status' => 'failed', 'error' => 'x'], [], 'Sync failed'],
    ]);

    it('sort and shorten names as PHP does', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $project = DB::table('projects')->where('uuid', 'project-shop')->value('id');
            foreach (['v1.10', 'v1.9', 'V1.010', 'a 01', 'a1', 'a001', 'b  2', 'b 10', 'x0.5', 'x0.05', 'éa', 'Production', 'zz', 'z', '1-2', '1-02', '010', '9'] as $i => $name) {
                DB::table('environments')->insert(['uuid' => "sorted-$i", 'name' => $name, 'project_id' => $project, 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
            }
            $browser->login();
            foreach (['short', '1234567890', '12345678901', '123456789 0', '日本語のプロジェクト', '12345678日本', '123456789日', 'ééééééééééé', '🚀🚀🚀🚀🚀🚀', "<b>'\"&amp;</b>"] as $name) {
                DB::table('projects')->where('id', $project)->update(['name' => $name]);
                $browser->get('/project/project-shop?ui=svelte');
            }
        });
    });
});
