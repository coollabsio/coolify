<?php

use App\Models\EnvironmentVariable;
use App\Models\SharedEnvironmentVariable;
use Illuminate\Support\Facades\DB;

/** Shared variables of each scope, and resource variables that use them. */
function shareVariables(): void
{
    $id = fn (string $table, string $column, string $value): int => (int) DB::table($table)->where($column, $value)->value('id');
    $bakery = $id('teams', 'name', 'Bakery');
    $owners = [
        'team' => ['team_id' => $bakery],
        'project' => ['project_id' => $id('projects', 'uuid', 'project-shop')],
        'environment' => ['environment_id' => $id('environments', 'uuid', 'env-staging')],
        'server' => ['server_id' => $id('servers', 'name', 'Node 10')],
    ];
    foreach ($owners as $scope => $owner) {
        foreach ([
            ['key' => 'ZED', 'value' => 'last # one', 'comment' => 'Used <b>'],
            ['key' => 'alpha', 'value' => "it's"],
            ['key' => 'LOCKED', 'value' => 'hidden', 'is_shown_once' => true],
            ['key' => 'LONG', 'value' => "a\nb", 'is_multiline' => true],
            ['key' => 'SERVICE_URL_X', 'value' => '"quoted" and \'both\'', 'is_literal' => true],
            ['key' => 'RAW', 'value' => '$HOME', 'is_literal' => true],
            ['key' => 'NONE', 'value' => ''],
        ] as $i => $variable) {
            SharedEnvironmentVariable::forceCreate(['type' => $scope, 'team_id' => $bakery, ...$owner, ...$variable, 'updated_at' => fixtureNow()->subHours($i * 7)->subMinutes(5)]);
        }
    }
    SharedEnvironmentVariable::create(['type' => 'team', 'team_id' => $id('teams', 'name', 'Garage'), 'key' => 'OTHER', 'value' => 'x']);
    // PHP reads the rows without an order. With statistics, the planner reads them in the order of the table.
    DB::statement('ANALYZE shared_environment_variables');
    foreach ([
        ['app-shop', 'applications', 'App\Models\Application', ['A' => '{{team.ZED}} {{ team.GONE }}', 'B' => '{{project.alpha}}', 'C' => '{{server.RAW}}', 'D' => '{{environment.alpha}}', 'E' => '{{team.ZED}}']],
        ['postgres-shop', 'standalone_postgresqls', 'App\Models\StandalonePostgresql', ['A' => '{{team.ZED}}', 'B' => '{{environment.alpha}}{{environment.RAW}}', 'C' => 'plain', 'D' => null]],
    ] as [$uuid, $table, $class, $variables]) {
        foreach ($variables as $key => $value) {
            EnvironmentVariable::create(['key' => $key, 'value' => $value, 'is_preview' => false, 'resourceable_type' => $class, 'resourceable_id' => $id($table, 'uuid', $uuid)]);
        }
    }
}

function sharedVariableId(string $scope, string $key): int
{
    return (int) DB::table('shared_environment_variables')->where('type', $scope)->where('key', $key)->orderBy('id')->value('id');
}

const LARAVEL_GO_SHARED_PAGES = [
    'team' => '/shared-variables/team', 'project' => '/shared-variables/project/project-shop',
    'environment' => '/shared-variables/environments/project/project-shop/environment/env-staging', 'server' => '/shared-variables/server/SERVER',
];

function sharedPage(string $scope): string
{
    return str_replace('SERVER', (string) DB::table('servers')->where('name', 'Node 10')->value('uuid'), LARAVEL_GO_SHARED_PAGES[$scope]);
}

describe('shared variable pages', function () {
    // PHP reads the variables without an order. Without the indexes, PostgreSQL gives the order of the table.
    beforeEach(fn () => DB::statement('ALTER ROLE CURRENT_USER SET enable_indexscan = off'));
    beforeEach(fn () => DB::statement('ALTER ROLE CURRENT_USER SET enable_bitmapscan = off'));
    afterEach(fn () => DB::statement('ALTER ROLE CURRENT_USER RESET ALL'));

    it('have the same props for each access', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            shareVariables();
            accountLogin($browser, $user);
            $browser->visit('/projects');
            foreach (['', '/projects', '/environments', '/servers', '/project/project-blog', '/project/project-cars', '/project/none', '/environments/project/project-shop/environment/env-production',
                '/environments/project/project-blog/environment/env-staging', '/server/none'] as $path) {
                $browser->visit("/shared-variables$path");
            }
            foreach (array_keys(LARAVEL_GO_SHARED_PAGES) as $scope) {
                $browser->visit(sharedPage($scope));
                $browser->visit(sharedPage($scope).'/canvas');
                $browser->visit(sharedPage($scope));
                $browser->visit(sharedPage($scope).'?view=list');
            }
        });
    })->with(['owner', 'member', 'granted', 'guarded', 'root']);

    it('have the same props for a user with a grant', function (array $grant) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($grant) {
            shareVariables();
            grantInBakery($lab, $grant);
            $browser->login('granted');
            $browser->visit('/projects');
            foreach (['/shared-variables/projects', '/shared-variables/environments', sharedPage('team'), sharedPage('project'), sharedPage('environment'), sharedPage('project').'/canvas', sharedPage('environment').'/canvas'] as $path) {
                $browser->visit($path);
            }
        });
    })->with([
        'project' => [['project', 'project-shop', 'read']], 'project secrets' => [['project', 'project-shop', 'read:sensitive']], 'project write' => [['project', 'project-shop', 'write']],
        'environment' => [['environment', 'env-staging', 'write']], 'resource' => [['resource', 'postgres-shop', 'write']], 'team' => [['team', 'team', 'write']],
    ]);

    it('create a variable', function (string $user, string $scope, array $form, array $headers = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $scope, $form, $headers) {
            shareVariables();
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->post(sharedPage($scope), $form, ['Accept' => 'application/json', 'Content-Type' => 'application/json', ...$headers]);
            $browser->post(sharedPage($scope).'/canvas', $form, ['X-Inertia' => 'true', 'Referer' => 'http://coolify.test'.sharedPage($scope).'/canvas?ui=svelte', 'Content-Type' => 'application/json', ...$headers]);
        });
    })->with([
        'team' => ['owner', 'team', ['key' => ' NEW ', 'value' => 'v', 'is_literal' => true, 'comment' => 'c']], 'project' => ['owner', 'project', ['key' => 'NEW', 'value' => "a\nb", 'is_multiline' => true]],
        'environment' => ['granted', 'environment', ['key' => 'NEW', 'value' => 'e']], 'server' => ['owner', 'server', ['key' => 'NEW', 'value' => 5]], 'built in' => ['owner', 'server', ['key' => 'COOLIFY_SERVER_NAME', 'value' => 'x']],
        'taken' => ['owner', 'team', ['key' => 'ZED', 'value' => 'x']], 'bad key' => ['owner', 'team', ['key' => '1-a', 'value' => 'x', 'comment' => str_repeat('c', 257)]], 'no key' => ['owner', 'project', []],
        'long key' => ['owner', 'project', ['key' => str_repeat('A', 256)]], 'list' => ['owner', 'team', ['key' => 'NEW', 'value' => ['a']]],
        'member' => ['member', 'team', ['key' => 'NEW']], 'member on a project' => ['member', 'project', ['key' => 'NEW']], 'no token' => ['owner', 'team', ['key' => 'NEW'], ['X-XSRF-TOKEN' => null]],
        'granted team' => ['granted', 'team', ['key' => 'NEW']], 'granted project' => ['granted', 'project', ['key' => 'NEW']],
    ]);

    it('save the developer view', function (string $user, string $scope, mixed $text) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $scope, $text) {
            shareVariables();
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->post(sharedPage($scope).'/dev-view', ['variables' => $text], ['Accept' => 'application/json', 'Content-Type' => 'application/json']);
        });
    })->with([
        'team' => ['owner', 'team', "ZED=changed # comment\n# coolify: literal\nNEW='a b'\nLOCKED=x\nLONG=y\nalpha=\"it's\""], 'project' => ['owner', 'project', "# coolify: literal=false\nRAW=\$HOME\nZED=\"last # one\"\nB.C=1"],
        'environment' => ['granted', 'environment', 'ZED=1'], 'server' => ['owner', 'server', "COOLIFY_SERVER_NAME=mine\nZED=changed # comment\nNEW=1 # other"], 'empty' => ['owner', 'server', ''], 'null' => ['owner', 'team', null],
        'same' => ['owner', 'team', "# coolify: literal\nRAW=\$HOME\nZED='last # one'\nalpha=it's\nLOCKED=\nLONG=\nNONE=\n# coolify: literal\nSERVICE_URL_X=x"],
        'list' => ['owner', 'team', ['a']], 'flag' => ['owner', 'team', "\n# coolify: buildtime\nA=1"], 'flag value' => ['owner', 'team', "# coolify: literal=yes\nA=1"], 'no flag' => ['owner', 'team', "# coolify:\nA=1"], 'last flag' => ['owner', 'team', "A=1\n# coolify: literal"],
        'bad key' => ['owner', 'team', "GOOD=1\n1 bad=<b>"], 'space' => ['owner', 'team', ' ZED=1'], 'member' => ['member', 'team', 'A=1'], 'member on a project' => ['member', 'project', 'A=1'], 'granted' => ['granted', 'project', 'A=1'],
    ]);

    it('change a variable', function (string $user, string $scope, string $key, array $form = ['key' => 'NEXT', 'value' => 'next', 'comment' => 'new']) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $scope, $key, $form) {
            shareVariables();
            $id = sharedVariableId($scope, $key);
            accountLogin($browser, $user);
            $browser->visit('/projects');
            foreach (['values', 'copy', 'update', 'values', 'lock', 'copy', 'delete', 'delete'] as $action) {
                $browser->post("/shared-variables/variables/$id/$action", $action === 'update' ? $form : [], ['Accept' => 'application/json', 'Content-Type' => 'application/json']);
            }
        });
    })->with([
        ['owner', 'team', 'ZED'], ['owner', 'project', 'LONG', ['key' => 'LONG', 'value' => "c\nd", 'is_multiline' => true, 'is_literal' => true]], ['owner', 'environment', 'NONE'], ['owner', 'server', 'RAW'],
        'locked' => ['owner', 'team', 'LOCKED'], 'long key locked' => ['owner', 'environment', 'LOCKED', ['key' => 'OPEN', 'value' => 'ignored', 'is_shown_once' => false]], 'new locked value' => ['owner', 'project', 'LOCKED', ['key' => 'LOCKED', 'newLockedValue' => 'again', 'is_shown_once' => false]],
        'lock' => ['owner', 'team', 'ZED', ['key' => 'ZED', 'value' => 'x', 'is_shown_once' => true]], 'taken' => ['owner', 'team', 'ZED', ['key' => 'alpha', 'value' => 'x']],
        'invalid' => ['owner', 'team', 'ZED', ['key' => 'a b', 'value' => 'x', 'comment' => str_repeat('c', 257)]], 'list' => ['owner', 'team', 'ZED', ['key' => ['a']]],
        ['member', 'team', 'ZED'], ['member', 'project', 'ZED'], ['member', 'server', 'ZED'], ['granted', 'environment', 'ZED'], ['granted', 'project', 'ZED'], ['granted', 'team', 'ZED'], 'other team' => ['member', 'team', 'OTHER'],
    ]);
});

describe('canvas pages', function () {
    it('have the same props for each access', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            accountLogin($browser, $user);
            $browser->visit('/projects');
            foreach (['/canvas', '/canvas/tags', '/projects/canvas', '/projects', '/project/project-shop/canvas', '/project/project-shop', '/project/project-blog/canvas', '/project/project-cars/canvas',
                '/project/project-shop/environment/env-staging/canvas', '/project/project-shop/environment/env-production/canvas', '/project/project-shop/environment/env-production', '/project/project-shop/environment/none/canvas',
                '/servers/canvas', '/tags'] as $path) {
                $browser->visit($path);
            }
        });
    })->with(LARAVEL_GO_WEB_ACCESS);

    it('answer the forms', function (string $user, string $path, array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $path, $form) {
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->post($path, $form, ['X-Inertia' => 'true', 'Referer' => 'http://coolify.test/projects/canvas?ui=svelte']);
        });
    })->with([
        ['owner', '/canvas/tags', ['newTagName' => 'new']], ['owner', '/canvas/tags', ['newTagName' => 'n']], ['member', '/canvas/tags', ['newTagName' => 'new']],
        ['owner', '/projects/canvas', ['name' => 'New']], ['owner', '/projects/canvas', ['name' => '']], ['member', '/projects/canvas', ['name' => 'New']],
        ['owner', '/project/project-shop/canvas/environments', ['name' => 'new']], ['owner', '/project/project-shop/canvas/environments', ['name' => 'staging']],
        ['owner', '/project/project-cars/canvas/environments', ['name' => 'new']], ['member', '/project/project-shop/canvas/environments', ['name' => 'new']], ['granted', '/project/project-blog/canvas/environments', ['name' => 'new']],
    ]);
});
