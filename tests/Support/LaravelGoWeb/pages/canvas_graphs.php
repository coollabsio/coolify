<?php

use App\Models\ResourceLink;
use Illuminate\Support\Facades\DB;

/** The shop with every kind of card, links, saved places, deployments, tags and shared variables. */
function canvasShop(LaravelGoWebBrowser $browser): void
{
    stockShop();
    tagShop();
    deployShop();
    shareVariables();
    $id = fn (string $table, string $uuid): int => (int) DB::table($table)->where('uuid', $uuid)->value('id');
    DB::table('applications')->where('uuid', 'more-app-0')->update(['docker_registry_image_name' => 'nginx', 'docker_registry_image_tag' => '1.27']);
    foreach (['web' => ['service_applications', 'https://a.example.com, https://b.example.com,https://a.example.com', 'running:healthy'], 'db' => ['service_databases', null, 'running:unhealthy']] as $name => [$table, $domains, $status]) {
        DB::table($table)->insert(['uuid' => "part-$name", 'name' => $name, 'service_id' => $id('services', 'more-service-plausible'), 'status' => $status, 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01'] + ($domains === null ? [] : ['fqdn' => $domains]));
    }
    // PHP reads the resources without an order, and an update moves a row to the end.
    DB::statement('CLUSTER applications USING applications_pkey');
    $staging = $id('environments', 'env-staging');
    $link = fn (string $uuid, int $environment, array $source, array $target, ?string $label) => ResourceLink::forceCreate(['uuid' => $uuid, 'environment_id' => $environment, 'source_type' => $source[0], 'source_id' => $source[1], 'target_type' => $target[0], 'target_id' => $target[1], 'label' => $label]);
    $database = ['App\Models\StandalonePostgresql', $id('standalone_postgresqls', 'postgres-shop')];
    $link('link-one', $staging, ['App\Models\Application', $id('applications', 'more-app-0')], $database, 'reads <b>');
    $link('link-two', $staging, $database, ['App\Models\StandaloneRedis', $id('standalone_redis', 'more-redis')], null);
    $link('link-gone', $staging, $database, ['App\Models\Application', 999], 'x');
    DB::table('environments')->where('uuid', 'env-staging')->update(['canvas_positions' => json_encode(['postgres-shop' => ['x' => 5, 'y' => '7.9'], 'more-app-0' => ['x' => 'a', 'y' => 1], 'none' => ['x' => 1, 'y' => 1], 'more-redis' => 5])]);
    DB::table('projects')->where('uuid', 'project-shop')->update(['canvas_position' => '{"x":-40,"y":"12"}']);
    DB::table('servers')->where('name', 'Node 10')->update(['canvas_position' => '{"x":10,"y":20}', 'server_metadata' => json_encode(['os' => 'Debian 13', 'arch' => 'x86_64', 'cpus' => '4', 'memory_bytes' => 8000000000, 'uptime_since' => '2026-01-01 00:00:00']),
        'proxy' => '{"type":"TRAEFIK","status":"running"}']);
    DB::table('server_settings')->where('server_id', DB::table('servers')->where('name', 'Node 10')->value('id'))->update(['is_metrics_enabled' => true]);
}

const CANVAS_STAGING = '/projects/project-shop/environments/env-staging/canvas';

const CANVAS_GRAPHS = [
    'projects' => '/projects/canvas', 'project' => '/projects/project-shop/canvas', 'empty project' => '/projects/project-empty/canvas', 'environment' => CANVAS_STAGING, 'environment by its name' => '/projects/project-shop/environments/staging/canvas',
    'empty environment' => '/projects/project-shop/environments/env-development/canvas', 'servers' => '/servers/canvas', 'dashboard' => '/dashboard/canvas', 'server' => '/servers/<server:Node 10>/canvas', 'additional server' => '/servers/<server:node 2>/canvas',
    'bare server' => '/servers/create-builder/canvas', 'tags' => '/tags/canvas', 'team variables' => '/shared-variables/team/canvas', 'project variables' => '/shared-variables/project/project-shop/canvas',
    'environment variables' => '/shared-variables/environment/env-staging/canvas', 'server variables' => '/shared-variables/server/<server:Node 10>/canvas',
];

/** The status of each canvas for a user with grants. The canvases of the whole team are closed. */
const CANVAS_GRANTED = ['projects' => 200, 'project' => 200, 'empty project' => 404, 'environment' => 200, 'environment by its name' => 200, 'empty environment' => 404, 'environment variables' => 200, 'project variables' => 403];

function teamCanvas(LaravelGoWebLab $lab): array
{
    return ['X-Canvas-Team' => (string) $lab->ids['teams']['garage']];
}

describe('canvas graphs', function () {
    it('show the cards for each access', function (string $user, string $page) {
        canvasRuns([['GET', CANVAS_GRAPHS[$page], $user === 'granted' ? CANVAS_GRANTED[$page] ?? 403 : 200, null]], $user, before: canvasShop(...));
    })->with(['owner', 'member', 'granted'])->with(array_keys(CANVAS_GRAPHS));

    it('have the cards, the links and the places', function () {
        createIn(function (LaravelGoWebBrowser $browser) {
            canvasShop($browser);
            $canvas = json_decode(canvasCall($browser, 'GET', CANVAS_STAGING)->body, true);
            expect(array_column($canvas['nodes'], 'id'))->toContain('more-app-0', 'more-service-plausible', 'more-redis', 'postgres-shop')
                ->and(array_column($canvas['links'], 'id'))->toBe(['link-one', 'link-two'])
                ->and($canvas['positions'])->toBe(['postgres-shop' => ['x' => 5, 'y' => 7]]);
            $servers = json_decode(canvasCall($browser, 'GET', '/dashboard/canvas')->body, true);
            expect($servers['deployments'])->not->toBeEmpty()->and(array_filter(array_column($servers['nodes'], 'deployment')))->not->toBeEmpty();
            expect(json_decode(canvasCall($browser, 'GET', '/tags/canvas')->body, true)['links'])->toHaveCount(7);
            expect(array_column(json_decode(canvasCall($browser, 'GET', '/shared-variables/team/canvas')->body, true)['links'], 'missing'))->toContain(true, false);
        });
    });

    it('are not there for records of another team', function (string $path) {
        canvasRuns([['GET', $path, 404, null]], before: canvasShop(...));
    })->with(['/projects/project-cars/canvas', '/projects/project-cars/environments/env-cars/canvas', '/projects/project-shop/environments/env-cars/canvas', '/servers/<server:Foreign>/canvas', '/servers/<server:Foreign>/canvas/usage',
        '/servers/<server:Foreign>/canvas/containers', '/shared-variables/project/project-cars/canvas', '/shared-variables/environment/env-cars/canvas', '/shared-variables/server/<server:Foreign>/canvas']);

    it('belong to the team of the header', function () {
        createIn(function (LaravelGoWebBrowser $browser) {
            canvasShop($browser);
            $browser->post('/shell/team', ['team_id' => $browser->lab->ids['teams']['garage']], ['X-Inertia' => 'true']);
            foreach (['/projects/canvas', '/servers/canvas', '/dashboard/canvas', '/tags/canvas', '/shared-variables/team/canvas', CANVAS_STAGING] as $path) {
                expect(canvasCall($browser, 'GET', $path)->status)->toBe(200);
            }
            foreach (['/projects/canvas' => 200, '/servers/canvas' => 200, '/tags/canvas' => 200, CANVAS_STAGING => 404] as $path => $status) {
                $reply = canvasCall($browser, 'GET', $path, headers: teamCanvas($browser->lab));
                expect($reply->status)->toBe($status)->and($reply->body)->not->toContain('postgres-shop');
            }
        });
    });

    it('list the unmanaged containers', function (string $user, ?string $output) {
        $server = fn () => richWebServer();
        canvasRuns([['GET', '/servers/<server:Node 10>/canvas/containers', $user === 'granted' ? 403 : 200, null]], $user, ssh: $output === null ? [] : [['match' => 'docker ps', 'stdout' => $output]], before: $server);
    })->with([
        ['owner', implode("\n", array_map(json_encode(...), [
            ['ID' => 'c10', 'Names' => 'web10', 'Image' => 'nginx:1', 'State' => 'running', 'Status' => 'Up 2 days (healthy)', 'Labels' => 'a=b'], ['ID' => 'c9', 'Names' => 'web9', 'Image' => 'nginx:2', 'State' => 'exited', 'Status' => 'Exited (1)', 'Labels' => ''],
            ['ID' => 'm', 'Names' => 'managed', 'Image' => 'x', 'State' => 'running', 'Status' => 'Up', 'Labels' => 'coolify.managed=true'], ['ID' => '', 'Names' => 'none'], ['ID' => 'c1', 'Names' => 'Alone', 'Status' => 'Up (unhealthy)']]))."\n"],
        ['member', '{"ID":"c1","Names":"one","Image":"nginx","State":"running","Status":"Up"}'], ['owner', 'not JSON'], ['granted', null],
    ]);

    it('have no unmanaged containers when the server does not answer', function (array $ssh, array $settings) {
        canvasRuns([['GET', '/servers/<server:Node 10>/canvas/containers', 200, null]], ssh: $ssh, before: function () use ($settings) {
            richWebServer(settings: $settings);
        });
    })->with([[[['match' => 'docker ps', 'exit_code' => 1, 'stderr' => 'no Docker']], []], [[], ['is_reachable' => false]]]);

    it('read the use of a server one time for some seconds', function (string $answer) {
        canvasRuns([['GET', '/servers/<server:Node 10>/canvas/usage', 200, null], ['GET', '/servers/<server:Node 10>/canvas/usage', 200, null], ['GET', '/servers/<server:node 2>/canvas/usage', 200, null]], ssh: [['match' => 'cpu/history', 'stdout' => value(function () use ($answer): string {
            $at = fn (int $minutes): int => (fixtureNow()->getTimestamp() - $minutes * 60) * 1000;
            $rows = fn (string $field, int $minutes, float $value): string => json_encode([['time' => $at($minutes + 1), $field => 1], ['time' => $at($minutes), $field => $value, 'mount' => '/']]);

            return implode("\x1e", $answer === 'values' ? [$rows('percent', 0, 12.345), $rows('usedPercent', 3, 50), $rows('usedPercent', 6, 81.25)] : ['{"error":"Unauthorized"}', '[]', 'x']);
        })]], before: function () {
            richWebServer(settings: ['is_metrics_enabled' => true]);
        });
    })->with(['values', 'nothing']);
});

describe('canvas changes', function () {
    it('save the places of cards', function (string $user, int $status) {
        canvasRuns([
            ['PATCH', CANVAS_STAGING.'/positions', $status, ['positions' => ['more-redis' => ['x' => 1, 'y' => '2'], 'app-shop' => ['x' => 1, 'y' => 1], 'none' => 'x']]],
            ['PATCH', CANVAS_STAGING.'/positions', $status, ['positions' => []]],
            ...array_map(fn (array $body): array => ['PATCH', CANVAS_STAGING.'/positions', $status === 200 ? ($body === [] ? 400 : 422) : $status, $body], [[], ['none' => 1], ['positions' => 'x'], ['positions' => [], 'other' => 1], ['positions' => ['more-redis' => ['x' => 100001, 'y' => 1.5]]], ['positions' => ['more-redis' => 5]]]),
            ['GET', CANVAS_STAGING, 200, null],
            ['PATCH', '/projects/project-shop/environments/env-development/canvas/positions', $user === 'granted' ? 404 : $status, ['positions' => ['more-redis' => ['x' => 1, 'y' => 2]]]],
            ['PATCH', '/projects/project-cars/environments/env-cars/canvas/positions', $user === 'member' ? 403 : 404, ['positions' => []]],
        ], $user, before: canvasShop(...));
    })->with([['owner', 200], ['member', 403], ['granted', 200]]);

    it('save the places of zones', function (string $path, string $known, string $user, int $status, int $foreign) {
        canvasRuns([
            ['PATCH', $path, $foreign, ['positions' => ['project-cars' => ['x' => 1, 'y' => 2], 'nothing' => ['x' => 1, 'y' => 2]]]],
            ['PATCH', $path, $status, ['positions' => [$known => ['x' => -7, 'y' => '8']], 'other' => 1]],
            ...array_map(fn (array $body): array => ['PATCH', $path, $foreign === 403 ? 403 : ($body === [] ? 400 : 422), $body], [[], ['none' => 1], ['positions' => []], ['positions' => [$known => ['x' => 1]]], ['positions' => [$known => ['x' => -100001, 'y' => 'a']]]]),
        ], $user, before: canvasShop(...));
    })->with([
        ['/projects/canvas/positions', 'project-shop', 'owner', 200, 200], ['/projects/canvas/positions', 'project-shop', 'member', 403, 403], ['/projects/canvas/positions', 'project-shop', 'granted', 403, 200],
        ['/servers/canvas/positions', 'create-builder', 'owner', 200, 200], ['/dashboard/canvas/positions', 'create-builder', 'guarded', 200, 200], ['/servers/canvas/positions', 'create-builder', 'member', 403, 403],
        ['/dashboard/canvas/positions', 'create-builder', 'granted', 403, 403],
    ]);

    it('draw, rename and remove links', function (string $user, int $status) {
        $refused = fn (int $code): int => $status === 200 ? $code : 403;
        canvasRuns([
            ['POST', CANVAS_STAGING.'/links', $refused(201), ['source' => 'more-redis', 'target' => 'more-app-1', 'label' => '  cache  ']],
            ['POST', CANVAS_STAGING.'/links', $refused(422), ['source' => 'more-app-0', 'target' => 'postgres-shop']],
            ['POST', CANVAS_STAGING.'/links', $refused(422), ['source' => 'more-redis', 'target' => 'more-redis', 'label' => str_repeat('a', 65), 'other' => 1]],
            ['POST', CANVAS_STAGING.'/links', $refused(422), ['source' => 'app-shop', 'target' => 'none']],
            ['PATCH', CANVAS_STAGING.'/links/link-one', $refused(200), ['label' => 'writes']],
            ['PATCH', CANVAS_STAGING.'/links/link-one', $refused(200), ['label' => null]],
            ['PATCH', CANVAS_STAGING.'/links/link-one', $refused(422), ['none' => 1]],
            ['PATCH', CANVAS_STAGING.'/links/link-gone', $refused(404), ['label' => 'x']],
            ['DELETE', CANVAS_STAGING.'/links/link-two', $refused(200), null],
            ['DELETE', CANVAS_STAGING.'/links/link-two', $refused(404), null],
            ['DELETE', '/projects/project-shop/environments/env-production/canvas/links/link-one', $user === 'granted' ? 403 : $refused(404), null],
        ], $user, before: function (LaravelGoWebBrowser $browser) {
            canvasShop($browser);
            DB::table('applications')->where('uuid', 'more-app-1')->update(['deleted_at' => null]);
        });
    })->with([['owner', 200], ['member', 403], ['granted', 200]]);

    it('tag a resource', function (string $user, int $status) {
        $refused = fn (int $code): int => $status === 200 ? $code : 403;
        canvasRuns([
            ['POST', '/tags/canvas/links', $refused(201), ['source' => 'tag:tag-6', 'target' => 'app-shop']],
            ['POST', '/tags/canvas/links', $refused(422), ['source' => 'tag:tag-0', 'target' => 'app-shop']],
            ['POST', '/tags/canvas/links', $refused(422), ['source' => 'tag:tag-other', 'target' => 'none']],
            ['POST', '/tags/canvas/links', $refused(422), ['source' => 5]],
            ['DELETE', '/tags/canvas/links/tag:tag-0%7Cservice-shop', $refused(200), null],
            ['DELETE', '/tags/canvas/links/tag:tag-0%7Cservice-shop', $refused(404), null],
            ['DELETE', '/tags/canvas/links/x', $refused(404), null],
        ], $user, before: canvasShop(...));
    })->with([['owner', 200], ['member', 403], ['granted', 403]]);

    it('use and drop a shared variable', function (string $user, string $scope, int $status) {
        $refused = fn (int $code): int => $status === 200 ? $code : 403;
        $base = "/shared-variables/$scope/canvas/links";
        $node = 'variable:<shared:'.strtok($scope, '/').':NONE>';
        canvasRuns([
            ['POST', $base, $refused(201), ['source' => $node, 'target' => 'postgres-shop']],
            ['POST', $base, $refused(422), ['source' => $node, 'target' => 'postgres-shop']],
            ['POST', $base, $refused(422), ['source' => 'variable:999', 'target' => 'service-blog']],
            ['POST', $base, $refused(422), ['none' => 1]],
            ['DELETE', "$base/$node%7Cpostgres-shop", $refused(200), null],
            ['DELETE', "$base/$node%7Cpostgres-shop", $refused(404), null],
            ['DELETE', "$base/x%7Cpostgres-shop", $refused(404), null],
        ], $user, before: canvasShop(...));
    })->with([
        ['owner', 'team', 200], ['owner', 'project/project-shop', 200], ['owner', 'environment/env-staging', 200], ['owner', 'server/<server:Node 10>', 200], ['member', 'team', 403], ['member', 'project/project-shop', 403],
        ['granted', 'team', 403], ['granted', 'environment/env-staging', 200],
    ]);

    it('keep a variable that is part of a value or that Compose uses', function () {
        canvasRuns([
            ['POST', '/shared-variables/team/canvas/links', 422, ['source' => 'variable:<shared:team:TAKEN>', 'target' => 'app-shop']],
            ['DELETE', '/shared-variables/team/canvas/links/variable:<shared:team:ZED>%7Capp-shop', 422, null],
            ['DELETE', '/shared-variables/team/canvas/links/missing:GONE%7Capp-shop', 422, null],
            ['DELETE', '/shared-variables/team/canvas/links/missing:USED%7Cservice-shop', 422, null],
            ['DELETE', '/shared-variables/team/canvas/links/missing:NAMED%7Cservice-shop', 422, null],
            ['DELETE', '/shared-variables/team/canvas/links/missing:FREE%7Cservice-shop', 200, null],
            ['POST', '/shared-variables/team/canvas/links', 201, ['source' => 'variable:<shared:team:LONG>', 'target' => 'app-shop']],
            ['DELETE', '/shared-variables/team/canvas/links/variable:<shared:team:LONG>%7Capp-shop', 200, null],
            ['POST', '/shared-variables/project/project-cars/canvas/links', 404, ['source' => 'variable:1', 'target' => 'app-shop']],
        ], before: function (LaravelGoWebBrowser $browser) {
            canvasShop($browser);
            DB::table('shared_environment_variables')->insert(['key' => 'TAKEN', 'value' => encrypt('x', false), 'type' => 'team', 'team_id' => $browser->lab->ids['teams']['bakery'], 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
            dataVariable('application', 'TAKEN', 'own');
            DB::table('services')->where('uuid', 'service-shop')->update(['docker_compose' => "services:\n  web:\n    image: nginx\n    environment:\n      USED: a\n      OTHER: \"\$NAMED\"\n"]);
            foreach (['USED', 'NAMED', 'FREE'] as $key) {
                dataVariable('service', $key, "{{team.$key}}");
            }
        });
    });

    it('leave a resource alone that coolify.json manages', function () {
        canvasRuns([
            ['POST', '/tags/canvas/links', 403, ['source' => 'tag:tag-6', 'target' => 'more-app-2']],
            // The user can manage the variables. The model refuses the new one, as a validation error.
            ['POST', '/shared-variables/team/canvas/links', 422, ['source' => 'variable:<shared:team:ZED>', 'target' => 'more-app-2']],
            ['GET', CANVAS_STAGING, 200, null],
        ], before: function (LaravelGoWebBrowser $browser) {
            canvasShop($browser);
            linkEnvironment('env-staging', 'applied', link: ['file_path' => 'coolify.json', 'branch' => 'main', 'repository' => 'shop/web']);
        });
    });
});
