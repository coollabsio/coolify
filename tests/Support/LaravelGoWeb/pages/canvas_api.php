<?php

use Illuminate\Support\Facades\DB;

/** The API of the canvas (canvas/api), which the page calls with the browser session and the team that it shows. */
function canvasCall(LaravelGoWebBrowser $browser, string $method, string $path, ?array $body = null, array $headers = []): LaravelGoWebReply
{
    $headers += [
        'Accept' => 'application/json', 'X-Canvas-Team' => (string) $browser->lab->ids['teams']['bakery'],
        'X-XSRF-TOKEN' => $method === 'GET' ? null : rawurldecode($browser->cookies['XSRF-TOKEN-HTTP']), 'Content-Type' => $body === null ? null : 'application/json',
    ];

    return $browser->send($method, "/canvas/api$path", $body, $headers);
}

/** Sends the requests as the user, and checks the status of each one: [method, path, status, body]. */
function canvasRuns(array $requests, string $user = 'owner', array $http = [], array $ssh = [], ?Closure $before = null, array $grants = []): void
{
    createIn(function (LaravelGoWebBrowser $browser) use ($requests, $before, $grants) {
        if ($before !== null) {
            $before($browser);
        }
        if ($grants !== []) {
            grantInBakery($browser->lab, ...$grants);
        }
        $changes = array_filter($requests, fn (array $request): bool => $request[0] !== 'GET');
        $browser->onlyRefusals($changes !== [] && min(array_column($changes, 2)) >= 400);
        $browser->random(['internal_db_url', 'sentinel_token'], false);
        foreach ($requests as [$method, $path, $status, $body]) {
            $fill = fn (string $text): string => preg_replace_callback('/<(network|server|id|key|shared):([^>]+)>/', fn (array $match): string => (string) match ($match[1]) {
                'network' => networkOf($match[2]),
                'server' => webServerUuid($match[2]),
                'id' => DB::table('servers')->where('name', $match[2])->value('id'),
                'shared' => sharedVariableId(...explode(':', $match[2])),
                'key' => DB::table('private_keys')->where('name', $match[2])->value('uuid'),
            }, $text);
            $body = $body === null ? null : json_decode($fill(json_encode($body, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE)), true);
            $reply = canvasCall($browser, $method, $fill($path), $body);
            expect([$method, $path, $reply->status, $reply->status === $status ? '' : substr($reply->body, 0, 600)])->toBe([$method, $path, $status, '']);
        }
    }, $user, $http, $ssh);
}

const CANVAS_GITHUB_TOKEN = ['match' => 'access_tokens', 'status' => 201, 'body' => '{"token":"t"}'];
const CANVAS_PLACE = ['project_uuid' => 'project-shop', 'server_uuid' => '<server:Node 10>', 'environment_uuid' => 'env-staging', 'destination_uuid' => '<network:Node 10>'];
const CANVAS_GIT = [...CANVAS_PLACE, 'git_repository' => 'https://github.com/acme/web', 'git_branch' => 'main', 'build_pack' => 'railpack', 'ports_exposes' => '3000', 'name' => 'Web'];
const CANVAS_READS = ['/projects', '/projects/project-shop/environments', '/servers', '/servers/<server:Node 10>/destinations', '/github-apps', '/security/keys', '/applications/app-shop'];

describe('canvas api', function () {
    it('reads for each access', function (string $user, array $statuses) {
        canvasRuns(array_map(fn (string $path, int $status): array => ['GET', $path, $status, null], CANVAS_READS, $statuses), $user);
    })->with([
        'owner' => ['owner', [200, 200, 200, 200, 200, 200, 200]], 'admin' => ['guarded', [200, 200, 200, 200, 200, 200, 200]], 'member' => ['member', [200, 200, 200, 200, 200, 200, 200]],
        'grants' => ['granted', [200, 200, 403, 403, 403, 403, 200]],
    ]);

    it('writes for each access', function (string $user, int $status, int $production, int $deploy) {
        canvasRuns([
            ['POST', '/projects/project-shop/environments', $user === 'granted' ? 403 : $status, ['name' => 'canvas']],
            ['POST', '/databases/redis', $status, [...CANVAS_PLACE, 'name' => 'Cache']],
            ['POST', '/databases/redis', $production, [...CANVAS_PLACE, 'environment_uuid' => 'env-production', 'name' => 'Cache']],
            ['PATCH', '/applications/app-shop', $production === 201 ? 200 : $production, ['name' => 'Renamed']],
            ['POST', '/deploy', $deploy, ['uuid' => 'app-shop']],
        ], $user);
    })->with([['owner', 201, 201, 200], ['guarded', 201, 201, 200], ['member', 403, 403, 403], ['granted', 201, 403, 200]]);

    it('keeps the levels of a member to their place', function (array $grants, array $statuses) {
        canvasRuns([
            ['PATCH', '/applications/app-shop', $statuses[0], ['name' => 'Renamed']],
            ['PATCH', '/applications/app-shop/envs/bulk', $statuses[0] === 200 ? 201 : $statuses[0], ['data' => [['key' => 'TOKEN', 'value' => 'a']]]],
            ['POST', '/databases/redis', $statuses[1], [...CANVAS_PLACE, 'name' => 'Cache']],
            ['POST', '/projects/project-shop/environments', $statuses[2], ['name' => 'canvas']],
            ['POST', '/projects', $statuses[3], ['name' => 'Canvas']],
            ['GET', '/applications/app-shop', 200, null],
        ], 'granted', grants: $grants, before: fn () => DB::table('applications')->where('uuid', 'app-shop')->update(['http_basic_auth_password' => encrypt('basic', false), 'manual_webhook_secret_github' => encrypt('hook', false)]));
    })->with([
        'read of the application, write of an environment' => [[['resource', 'app-shop', 'read'], ['environment', 'env-staging', 'write']], [403, 201, 403, 403]],
        'read of the team, write of an environment' => [[['team', 'team', 'read'], ['environment', 'env-staging', 'write']], [403, 201, 403, 403]],
        'write of the application' => [[['resource', 'app-shop', 'write']], [200, 422, 403, 403]],
        'secrets of the team, write of a project' => [[['team', 'team', 'read:sensitive'], ['project', 'project-shop', 'write']], [200, 201, 201, 403]],
        'write of the team' => [[['team', 'team', 'write']], [200, 201, 201, 201]],
    ]);

    it('creates each database', function (string $type) {
        canvasRuns([['POST', "/databases/$type", 201, [...CANVAS_PLACE, 'name' => 'Data', 'description' => 'From the canvas']], ['POST', "/databases/$type", 422, [...CANVAS_PLACE, 'unknown' => 'x']], ['POST', "/databases/$type", 404, [...CANVAS_PLACE, 'project_uuid' => 'project-cars']]]);
    })->with(['postgresql', 'mysql', 'mariadb', 'mongodb', 'redis', 'clickhouse', 'influxdb', 'dragonfly', 'keydb']);

    it('creates each application', function (string $kind, array $body, string $user = 'owner') {
        canvasRuns([['POST', "/applications/$kind", 201, $body], ['POST', "/applications/$kind", 422, [...$body, 'unknown' => 'x']], ['POST', "/applications/$kind", 404, [...$body, 'project_uuid' => 'project-cars']]], $user, $kind === 'private-github-app' ? [CANVAS_GITHUB_TOKEN, ['match' => '/repos/acme/web', 'status' => 200, 'body' => '{"id":3,"full_name":"acme/web"}']] : []);
    })->with([
        'public' => ['public', CANVAS_GIT], 'public with a grant' => ['public', CANVAS_GIT, 'granted'], 'GitHub App' => ['private-github-app', [...CANVAS_GIT, 'github_app_uuid' => 'github-one', 'git_repository' => 'acme/web']],
        'deploy key' => ['private-deploy-key', [...CANVAS_GIT, 'private_key_uuid' => '<key:Git key>', 'git_repository' => 'git@github.com:acme/web.git']],
        'Dockerfile' => ['dockerfile', [...CANVAS_PLACE, 'dockerfile' => 'RlJPTSBuZ2lueApFWFBPU0UgODAK', 'ports_exposes' => '80', 'name' => 'File']],
        'image' => ['dockerimage', [...CANVAS_PLACE, 'docker_registry_image_name' => 'nginx', 'docker_registry_image_tag' => '1.27', 'ports_exposes' => '80', 'name' => 'Image']],
    ]);

    it('creates projects, environments and services, and sets variables', function () {
        canvasRuns([
            ['POST', '/projects', 201, ['name' => 'Canvas', 'description' => 'New']],
            ['POST', '/projects', 422, ['name' => '']],
            ['POST', '/projects/project-shop/environments', 201, ['name' => 'canvas']],
            ['POST', '/projects/project-shop/environments', 409, ['name' => 'canvas']],
            ['POST', '/projects/project-cars/environments', 404, ['name' => 'canvas']],
            ['POST', '/services', 201, [...CANVAS_PLACE, 'type' => 'uptime-kuma', 'name' => 'Stats']],
            ['POST', '/services', 422, [...CANVAS_PLACE, 'type' => 'uptime-kuma', 'unknown' => 'x']],
            ['PATCH', '/services/service-shop/envs/bulk', 201, ['data' => [['key' => 'TOKEN', 'value' => 'a b'], ['key' => 'OTHER', 'value' => '{{team.X}}', 'is_literal' => true]]]],
            ['PATCH', '/applications/app-shop/envs/bulk', 201, ['data' => [['key' => 'TOKEN', 'value' => 'a b'], ['key' => 'TOKEN', 'value' => 'c', 'is_preview' => true]]]],
            ['PATCH', '/applications/app-shop/envs/bulk', 400, ['data' => []]],
            ['PATCH', '/applications/app-shop', 200, ['name' => 'Renamed', 'ports_exposes' => '8080']],
            ['PATCH', '/applications/app-shop', 422, ['name' => 5, 'unknown' => 'x']],
            ['PATCH', '/applications/none', 404, ['name' => 'Renamed']],
        ]);
    });

    it('deploys and follows the deployment', function (string $user, int $status, int $read) {
        canvasRuns([
            ['POST', '/deploy', $status, ['uuid' => 'app-shop', 'force' => true]],
            ['POST', '/deploy', $status === 200 ? 404 : $status, ['uuid' => 'none']],
            ['GET', '/deployments/canvas-deployment', $read, null],
            ['GET', '/deployments/none', 404, null],
        ], $user, before: fn () => DB::table('application_deployment_queues')->insert([
            'application_id' => DB::table('applications')->where('uuid', 'app-shop')->value('id'), 'deployment_uuid' => 'canvas-deployment', 'status' => 'finished', 'server_id' => DB::table('servers')->where('name', 'Node 10')->value('id'),
            'server_name' => 'Node 10', 'application_name' => 'shop', 'logs' => json_encode([['command' => null, 'output' => 'Done', 'type' => 'stdout', 'timestamp' => '2026-01-01T00:00:00Z', 'hidden' => false, 'batch' => 1]]), 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01',
        ]));
    })->with([['owner', 200, 200], ['member', 403, 200], ['granted', 200, 200]]);

    it('reads the repositories of a GitHub App', function (string $user, int $status) {
        canvasRuns([['GET', '/github-apps/5/repositories', $status, null], ['GET', '/github-apps/5/repositories/acme/web/branches', $status, null], ['GET', '/github-apps/9/repositories', $status === 200 ? 404 : $status, null]], $user, $status === 200 ? [CANVAS_GITHUB_TOKEN, ['match' => 'installation/repositories', 'status' => 200, 'body' => json_encode(['total_count' => 1, 'repositories' => [['id' => 3, 'name' => 'web', 'full_name' => 'acme/web', 'owner' => ['login' => 'acme'], 'default_branch' => 'main']]])], ['match' => '/branches', 'status' => 200, 'body' => json_encode([['name' => 'trunk'], ['name' => 'main']])]] : []);
    })->with([['owner', 200], ['granted', 403]]);

    it('acts for the team of the header', function (string $user, ?string $team, array $statuses) {
        createIn(function (LaravelGoWebBrowser $browser) use ($team, $statuses) {
            $header = ['X-Canvas-Team' => (string) ($browser->lab->ids['teams'][$team] ?? $team)];
            $browser->onlyRefusals($statuses[1] >= 400);
            $found = [];
            foreach ([['GET', '/projects', null], ['POST', '/projects', ['name' => 'Canvas']], ['GET', '/projects/project-cars/environments', null], ['GET', '/servers/'.webServerUuid('Node 10').'/destinations', null]] as [$method, $path, $body]) {
                $found[] = canvasCall($browser, $method, $path, $body, $header)->status;
            }
            expect($found)->toBe($statuses);
        }, $user);
    })->with([
        'missing' => ['owner', '', [400, 400, 400, 400]], 'text' => ['owner', '1a', [400, 400, 400, 400]], 'signed' => ['owner', '-1', [400, 400, 400, 400]], 'too large' => ['owner', '99999999999999999999', [401, 401, 401, 401]],
        'own second team' => ['owner', 'garage', [200, 201, 200, 404]], 'team of others' => ['owner', 'strict', [401, 401, 401, 401]], 'root team' => ['owner', '0', [401, 401, 401, 401]],
        'team of others for a member' => ['member', 'garage', [401, 401, 401, 401]],
    ]);

    it('keeps the team of the header after a switch in another tab', function () {
        createIn(function (LaravelGoWebBrowser $browser) {
            $browser->post('/shell/team', ['team_id' => $browser->lab->ids['teams']['garage']], ['X-Inertia' => 'true']);
            expect($browser->visit('/projects')->body)->toContain('project-cars')->not->toContain('project-shop');
            expect(canvasCall($browser, 'GET', '/projects')->body)->toContain('project-shop')->not->toContain('project-cars')
                ->and(canvasCall($browser, 'POST', '/projects', ['name' => 'Canvas'])->status)->toBe(201)
                ->and(canvasCall($browser, 'PATCH', '/applications/app-shop', ['name' => 'Renamed'])->status)->toBe(200)
                ->and(canvasCall($browser, 'POST', '/deploy', ['uuid' => 'app-shop'])->status)->toBe(200);
        });
        expect(DB::table('projects')->where('name', 'Canvas')->value('team_id'))->toBe(LaravelGoWebLab::get()->ids['teams']['bakery']);
    });

    it('asks for two-factor authentication', function () {
        createIn(function (LaravelGoWebBrowser $browser) {
            DB::table('team_user')->insert(['user_id' => $browser->lab->ids['users']['owner'], 'team_id' => $browser->lab->ids['teams']['strict'], 'role' => 'owner']);
            $browser->onlyRefusals();
            foreach ([['GET', null], ['POST', ['name' => 'Canvas']]] as [$method, $body]) {
                expect(canvasCall($browser, $method, '/projects', $body, ['X-Canvas-Team' => (string) $browser->lab->ids['teams']['strict']])->status)->toBe(403);
            }
        });
    });

    it('refuses a guest and a request without the CSRF token', function () {
        createIn(function (LaravelGoWebBrowser $browser) {
            $browser->onlyRefusals();
            expect(canvasCall($browser, 'POST', '/projects', ['name' => 'Canvas'], ['X-XSRF-TOKEN' => 'x'])->status)->toBe(419)
                ->and(canvasCall($browser, 'PATCH', '/applications/app-shop', ['name' => 'Renamed'], ['X-XSRF-TOKEN' => null])->status)->toBe(419);
        });
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->onlyRefusals()->get('/login?ui=svelte');
            expect(canvasCall($browser, 'GET', '/projects')->status)->toBe(401)
                ->and(canvasCall($browser, 'POST', '/projects', ['name' => 'Canvas'])->status)->toBe(401);
        });
    });
});
