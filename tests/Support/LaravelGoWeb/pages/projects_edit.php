<?php

use App\Models\Environment;
use App\Models\Project;
use Illuminate\Support\Facades\DB;

/** Gives the granted user more rights than the fixtures do. */
function grantInBakery(LaravelGoWebLab $lab, array ...$grants): void
{
    DB::table('team_user')->where('user_id', $lab->ids['users']['granted'])->where('team_id', $lab->ids['teams']['bakery'])
        ->update(['access' => json_encode(array_map(fn (array $grant): array => ['scope' => $grant[0], 'uuid' => $grant[1], 'levels' => array_slice($grant, 2)], $grants))]);
}

/** A coolify.json link in each state that a badge shows. */
function linkEnvironment(string $environment, ?string $status, array $revision = [], array $link = []): void
{
    $id = DB::table('environment_config_links')->insertGetId([
        'uuid' => "link-$environment", 'environment_id' => Environment::where('uuid', $environment)->value('id'), 'mode' => 'git', 'created_at' => now(), 'updated_at' => now(), ...$link,
    ]);
    if ($status !== null) {
        DB::table('environment_config_revisions')->insert([
            'uuid' => "revision-$environment", 'link_id' => $id, 'trigger' => 'push', 'status' => $status, 'commit_sha' => '0123456789abcdef', 'created_at' => now(), 'updated_at' => now(), ...$revision,
        ]);
    }
}

describe('project settings pages', function () {
    it('have the same props for each access', function (string $user, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $path) {
            accountLogin($browser, $user);
            $browser->get("$path?ui=svelte");
            $browser->visit($path);
        });
    })->with(LARAVEL_GO_WEB_ACCESS)->with([
        '/project/project-shop/edit', '/project/project-blog/edit', '/project/project-cars/edit', '/project/project-none/edit',
        '/project/project-shop/environment/env-staging/edit', '/project/project-shop/environment/env-production/edit',
        '/project/project-blog/environment/env-staging/edit', '/project/project-shop/environment/env-none/edit',
    ]);

    it('show the state of coolify.json', function (?string $status, array $revision = [], array $link = []) {
        $state = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($status, $revision, $link) {
            linkEnvironment('env-staging', $status, $revision, $link);
            $browser->login();
            $browser->visit('/project/project-shop/environment/env-staging');

            return $browser->visit('/project/project-shop/environment/env-staging/edit')->page()->props->configStatus->state;
        });
        expect($state)->toBeString();
    })->with([
        'no push' => [null], 'no file' => [null, [], ['mode' => 'manual']], 'paused' => ['applied', [], ['suspended_at' => '2026-01-01 00:00:00']],
        'applied' => ['applied'], 'applied without commit' => ['applied', ['commit_sha' => null]], 'planned' => ['planned'], 'skipped' => ['skipped'],
        'one change' => ['waiting_approval', ['plan' => '{"changes":[{"kind":"update","key":"web"}]}']],
        'changes' => ['waiting_approval', ['commit_sha' => null, 'plan' => '{"changes":[{"kind":"remove","key":"web"},{"kind":"remove","key":"db"},{"kind":"remove","key":"web"},{"kind":"update","key":"api"},{"kind":"create","key":"new"}]}']],
        'no plan' => ['waiting_approval'], 'failed' => ['failed', ['error' => 'Bad <b>file</b>']], 'failed without reason' => ['failed'],
    ]);
});

describe('project forms', function () {
    it('create a project', function (string $user, array $form, array $headers = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form, $headers) {
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->post('/projects', $form, ['X-Inertia' => 'true', 'Referer' => 'http://coolify.test/projects?ui=svelte', ...$headers]);
            $browser->visit('/projects');
        });
    })->with([
        'owner' => ['owner', ['name' => 'New shop', 'description' => 'About it']],
        'markup in the description' => ['owner', ['name' => 'New shop', 'description' => 'About <b>it</b>']],
        'no description' => ['owner', ['name' => 'New shop']],
        'markup in the name' => ['owner', ['name' => 'A <i>shop</i>']],
        'member' => ['member', ['name' => 'New shop']],
        'granted' => ['granted', ['name' => 'New shop']],
        'no name' => ['owner', ['description' => 'x']],
        'two errors' => ['owner', ['name' => 'ab', 'description' => 'emoji ☃ {}']],
        'three errors' => ['owner', ['name' => '{', 'description' => str_repeat('[', 300)]],
        'list as name' => ['owner', ['name' => ['a', 'b']]],
        'no referer' => ['owner', ['name' => 'ab'], ['Referer' => null]],
        'another host' => ['owner', ['name' => 'ab'], ['Referer' => 'http://evil.test/projects?ui=svelte']],
        'no token' => ['owner', ['name' => 'New shop'], ['X-XSRF-TOKEN' => null]],
    ]);

    it('create an environment', function (string $user, string $project, array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $project, $form) {
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->post("/project/$project/environments", $form, ['X-Inertia' => 'true', 'Referer' => "http://coolify.test/project/$project?ui=svelte&view=table"]);
        });
    })->with([
        'owner' => ['owner', 'project-shop', ['name' => 'QA/One', 'description' => 'ignored']],
        'other session team' => ['owner', 'project-cars', ['name' => 'testing']],
        'member' => ['member', 'project-shop', ['name' => 'qa']],
        'grant on an environment' => ['granted', 'project-shop', ['name' => 'qa']],
        'hidden project' => ['granted', 'project-blog', ['name' => 'qa']],
        'other team' => ['member', 'project-cars', ['name' => 'qa']],
        'taken' => ['owner', 'project-shop', ['name' => 'staging']],
        'taken in other case' => ['owner', 'project-shop', ['name' => 'STAGING']],
        'taken and bad description' => ['owner', 'project-shop', ['name' => 'staging', 'description' => '{}☃']],
        'name of another project' => ['owner', 'project-blog', ['name' => 'staging']],
        'empty' => ['owner', 'project-shop', []],
    ]);

    it('save a project', function (string $user, string $project, array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $project, $form) {
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->post("/project/$project/edit", $form, ['X-Inertia' => 'true', 'Referer' => "http://coolify.test/project/$project/edit?ui=svelte"]);
            $browser->visit("/project/$project/edit");
        });
    })->with([
        'owner' => ['owner', 'project-shop', ['name' => 'Renamed & more', 'description' => 'New']],
        'quotes in the name' => ['owner', 'project-shop', ['name' => 'Renamed & "more"', 'description' => 'New']],
        'same' => ['owner', 'project-blog', ['name' => 'blog']],
        'other session team' => ['owner', 'project-cars', ['name' => 'Bikes', 'description' => '']],
        'member' => ['member', 'project-shop', ['name' => 'Renamed']],
        'granted' => ['granted', 'project-shop', ['name' => 'Renamed']],
        'hidden' => ['granted', 'project-blog', ['name' => 'Renamed']],
        'other team' => ['member', 'project-cars', ['name' => 'Renamed']],
        'invalid' => ['owner', 'project-shop', ['name' => '', 'description' => '{}']],
    ]);

    it('save an environment', function (string $user, string $path, array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $path, $form) {
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->post("/project/$path/edit", $form, ['X-Inertia' => 'true', 'Referer' => "http://coolify.test/project/$path/edit?ui=svelte"]);
            // PHP lists the environments without an order. This gives the order of their IDs.
            DB::statement('CLUSTER environments USING environments_pkey');
            $browser->visit("/project/$path/edit");
        });
    })->with([
        'owner' => ['owner', 'project-shop/environment/env-staging', ['name' => 'Next/Stage', 'description' => 'New']],
        'own name' => ['owner', 'project-shop/environment/env-staging', ['name' => 'staging']],
        'taken' => ['owner', 'project-shop/environment/env-staging', ['name' => 'production']],
        'taken in other case' => ['owner', 'project-shop/environment/env-staging', ['name' => 'Production']],
        'granted' => ['granted', 'project-shop/environment/env-staging', ['name' => 'mine']],
        'read grant' => ['granted', 'project-shop/environment/env-production', ['name' => 'mine']],
        'member' => ['member', 'project-shop/environment/env-staging', ['name' => 'mine']],
        'other project' => ['owner', 'project-blog/environment/env-staging', ['name' => 'mine']],
        'other team' => ['member', 'project-cars/environment/env-cars', ['name' => 'mine']],
        'invalid' => ['owner', 'project-shop/environment/env-staging', ['description' => '{}']],
    ]);

    it('delete a project or an environment', function (string $user, string $path, ?array $grant = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $path, $grant) {
            if ($grant !== null) {
                grantInBakery($lab, $grant);
            }
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->send('DELETE', "/project/$path", [], ['X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP']), 'Accept' => 'application/json']);
            $browser->visit('/projects');
        });
    })->with([
        'project with resources' => ['owner', 'project-shop'],
        'project without environments' => ['owner', 'project-empty'],
        'other session team' => ['owner', 'project-cars'],
        'environment with resources' => ['owner', 'project-shop/environment/env-staging'],
        'environment' => ['owner', 'project-shop/environment/env-release-2'],
        'member' => ['member', 'project-empty'],
        'write grant' => ['granted', 'project-shop/environment/env-staging'],
        'delete grant' => ['granted', 'project-shop/environment/env-release-2', ['environment', 'env-release-2', 'delete']],
        'project grant' => ['granted', 'project-cars', ['project', 'project-shop', 'delete']],
        'hidden project' => ['granted', 'project-blog'],
        'other team' => ['member', 'project-cars'],
    ]);

    it('delete a deleted resource with its project', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            DB::table('services')->where('uuid', 'service-blog')->delete();
            Project::where('uuid', 'project-blog')->sole()->environments()->create(['uuid' => 'env-second', 'name' => 'second']);
            $browser->login();
            $browser->visit('/projects');
            $browser->send('DELETE', '/project/project-blog', [], ['X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP']), 'Accept' => 'application/json']);
        });
    });

    it('change the icon', function (string $user, string $project, ?string $file) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $project, $file) {
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $picture = accountPicture();
            foreach ([$file === 'picture' ? $picture : $file, null] as $contents) {
                accountUpload($browser, "/project/$project/icon", ['a' => 'b'], $contents, 'icon.jpg', 'icon');
            }
            $shown = $browser->get("/project/$project/icon", ['Accept' => 'application/json']);
            expect($shown->body === $picture)->toBe($file === 'picture' && $shown->status === 200);
            $browser->visit("/project/$project/edit");
            $browser->send('DELETE', "/project/$project/icon", [], ['X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP']), 'X-Inertia' => 'true', 'Referer' => LaravelGoWebLab::ORIGIN."/project/$project/edit?ui=svelte"]);
            $browser->visit("/project/$project/edit");
        });
    })->with([
        ['owner', 'project-shop', 'picture'], ['owner', 'project-shop', 'not a picture'], ['member', 'project-shop', 'picture'], ['owner', 'project-cars', 'picture'],
        ['granted', 'project-shop', 'picture'], ['member', 'project-cars', 'picture'],
    ]);

    it('shows the icon only to a member who can open the project', function (string $user, int $status) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $status) {
            $browser->login();
            $browser->visit('/projects');
            accountUpload($browser, '/project/project-blog/icon', [], accountPicture(), 'icon.jpg', 'icon');
            $browser->cookies = [];
            accountLogin($browser, $user);
            expect($browser->get('/project/project-blog/icon', ['Accept' => 'application/json'])->status)->toBe($status);
        });
    })->with([['member', 200], ['granted', 404]]);
});
