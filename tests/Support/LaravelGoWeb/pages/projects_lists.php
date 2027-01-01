<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\Service;
use App\Models\StandaloneInfluxdb;
use App\Models\StandaloneRedis;
use App\Models\Tag;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

/** The time of the test for the fixtures of both runtimes. */
function fixtureNow(): Carbon
{
    static $test, $now;
    if ($test !== test()->nameWithDataSet()) {
        [$test, $now] = [test()->nameWithDataSet(), now()];
    }

    return $now->copy();
}

/**
 * More resources for the shop: statuses, logos, tags and domains.
 *
 * @return array<string, mixed>
 */
function stockShop(): array
{
    $environment = Environment::where('uuid', 'env-staging')->value('id');
    $ten = DB::table('standalone_dockers')->where('server_id', DB::table('servers')->where('name', 'Node 10')->value('id'))->value('id');
    $place = ['environment_id' => $environment, 'destination_type' => 'App\Models\StandaloneDocker', 'destination_id' => $ten];
    $applications = [
        ['name' => 'web 10', 'fqdn' => 'https://a.example.com:8080/x,http://b.example.com', 'status' => 'running:healthy', 'build_pack' => 'dockerimage', 'restart_count' => 2, 'max_restart_count' => 5],
        ['name' => 'Web 9', 'fqdn' => 'https://*.example.com', 'status' => 'exited:unhealthy', 'build_pack' => 'dockerfile', 'restart_count' => 1, 'max_restart_count' => 5, 'restart_limit_reached' => true, 'container_present' => true],
        ['name' => '<b>', 'fqdn' => null, 'status' => 'degraded (unhealthy)', 'build_pack' => 'dockercompose', 'description' => '0', 'config_key' => 'web'],
        ['name' => 'archive', 'fqdn' => '', 'status' => 'starting', 'build_pack' => 'static', 'is_archive_source' => true, 'description' => 'Files & more'],
        ['name' => 'private', 'fqdn' => 'https://secret.example.com', 'status' => '', 'build_pack' => 'railpack', 'is_http_basic_auth_enabled' => true, 'http_basic_auth_username' => 'a', 'http_basic_auth_password' => Crypt::encryptString('b')],
    ];
    foreach ($applications as $i => $attributes) {
        $app = Application::factory()->create(['uuid' => "more-app-$i", ...$place, 'git_repository' => 'https://github.com/shop/web', 'git_branch' => 'main', 'created_at' => '2026-01-01']);
        DB::table('applications')->where('id', $app->id)->update([...$attributes, ...array_fill_keys(['manual_webhook_secret_github', 'manual_webhook_secret_gitlab', 'manual_webhook_secret_bitbucket', 'manual_webhook_secret_gitea'], null)]);
    }
    foreach (['plausible' => 'plausible-xyz', 'unknown-type' => 'other', '' => 'ghost-abc'] as $type => $name) {
        Service::factory()->create(['uuid' => 'more-service-'.strtok($name, '-'), 'name' => $name, 'service_type' => $type ?: null, 'server_id' => DB::table('servers')->where('name', 'node 2')->value('id'), ...$place]);
    }
    StandaloneRedis::create(['uuid' => 'more-redis', 'name' => 'cache', 'redis_password' => 'x', 'status' => 'running (healthy)', 'description' => 'Hot', ...$place]);
    StandaloneInfluxdb::forceCreate(['uuid' => 'more-influx', 'name' => 'Metrics', 'influxdb_admin_password' => 'x', 'influxdb_admin_token' => 'y', 'status' => 'exited', ...$place]);

    return $place;
}

/** Tags with resources. The numeric names are equal for PHP. */
function tagShop(): void
{
    $team = DB::table('teams')->where('name', 'Bakery')->value('id');
    foreach (['web', 'Backend', '10', '9', '010', 'a&b', 'empty'] as $i => $name) {
        Tag::forceCreate(['uuid' => "tag-$i", 'name' => $name, 'team_id' => $team]);
    }
    Tag::forceCreate(['uuid' => 'tag-other', 'name' => 'garage', 'team_id' => DB::table('teams')->where('name', 'Garage')->value('id')]);
    $tag = fn (string $tag, string $class, string $table, string $uuid) => DB::table('taggables')->insert(['tag_id' => DB::table('tags')->where('uuid', $tag)->value('id'), 'taggable_type' => $class, 'taggable_id' => DB::table($table)->where('uuid', $uuid)->value('id')]);
    // PHP reads the resources of a tag without an order, so each tag has one of each type.
    foreach (['app-shop', 'more-app-0', null, 'more-app-3'] as $i => $uuid) {
        $uuid === null || $tag("tag-$i", Application::class, 'applications', $uuid);
    }
    $tag('tag-0', Service::class, 'services', 'service-shop');
    $tag('tag-3', Service::class, 'services', 'more-service-plausible');
    $tag('tag-0', StandaloneRedis::class, 'standalone_redis', 'more-redis');
    $tag('tag-2', Service::class, 'services', 'service-shop');
}

/** @param  array<string, mixed>  $attributes */
function deploymentRow(string $app, array $attributes = []): void
{
    $row = DB::table('applications')->where('uuid', $app)->first();
    DB::table('application_deployment_queues')->insert([
        'application_id' => (string) $row->id, 'deployment_uuid' => 'deployment-'.(DB::table('application_deployment_queues')->max('id') + 1), 'status' => 'finished', 'application_name' => $row->name,
        'server_name' => 'Node 10', 'server_id' => DB::table('servers')->where('name', 'Node 10')->value('id'), 'deployment_url' => '/project/x', 'created_at' => fixtureNow()->subHours(3), 'updated_at' => fixtureNow(), ...$attributes,
    ]);
}

function deployShop(): void
{
    foreach (['queued', 'in_progress', 'finished', 'failed', 'cancelled-by-user', 'skipped', 'odd_status'] as $i => $status) {
        deploymentRow($i % 2 ? 'app-shop' : 'more-app-0', ['status' => $status, 'server_name' => ['Node 10', 'node 2', null][$i % 3], 'pull_request_id' => $i % 4, 'commit' => "abc$i",
            'commit_message' => "Fix 100% of $i", 'git_type' => ['github', null, 'gitlab'][$i % 3], 'created_at' => fixtureNow()->subDays($i * 9)->subMinutes(5)]);
    }
    deploymentRow('more-app-3', ['status' => 'failed', 'scan_gate_result' => '{"blocked":true}', 'deployment_url' => null, 'created_at' => '2026-02-03 14:05:06']);
    deploymentRow('more-app-1', ['status' => 'in_progress']);
    DB::table('applications')->where('uuid', 'more-app-1')->update(['deleted_at' => fixtureNow()]);
}

describe('project resources', function () {
    it('have the same rows', function (string $user, bool $linked) {
        $rows = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $linked) {
            stockShop();
            tagShop();
            if ($linked) {
                linkEnvironment('env-staging', 'applied');
            }
            DB::table('servers')->where('name', 'Node 10')->update(['ip' => '1.2.3.4']);
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->visit('/project/project-shop/environment/env-production');

            $browser->get('/environments/env-staging/resources', ['Accept' => 'application/json']);
            $browser->get('/environments/env-cars/resources', ['Accept' => 'application/json']);

            return $browser->visit('/project/project-shop/environment/env-staging')->page()->props->resources;
        });
        expect(count($rows))->toBe(11);
    })->with([['owner', false], ['member', true], ['granted', true]]);

    it('remember the view', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->login();
            foreach (['?view=grid', '', '?view=table', '?view=canvas'] as $query) {
                $browser->visit("/project/project-shop/environment/env-staging$query");
            }
            $browser->setCookie('coolify_1_environment_view', 'canvas');
            $browser->visit('/project/project-shop/environment/env-staging');
        });
    });
});

describe('tag pages', function () {
    it('have the same props for each access', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            stockShop();
            tagShop();
            deployShop();
            accountLogin($browser, $user);
            $browser->visit('/projects');
            foreach (['/tags', '/tags/web', '/tags/010', '/tags/9', '/tags/a&b', '/tags/WEB', '/tags/garage', '/tags/none', '/tags?view=table', '/tags'] as $path) {
                $browser->visit($path);
            }
            foreach (['web', 'empty', 'garage'] as $tag) {
                $browser->get("/tags/$tag/deployments", ['Accept' => 'application/json']);
                $browser->get("/tags/$tag/resources", ['Accept' => 'application/json']);
            }
            $browser->setCookie('coolify_'.$browser->lab->ids['users'][$user].'_tags_view', 'canvas');
            $browser->visit('/tags');
            $browser->visit('/tags/web');
        });
    })->with(['owner', 'member', 'granted', 'root']);

    it('create a tag', function (string $user, array $form, array $headers = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form, $headers) {
            DB::table('tags')->insert(['uuid' => 'tag-taken', 'name' => 'web', 'team_id' => $browser->lab->ids['teams']['bakery']]);
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->post('/tags', $form, ['X-Inertia' => 'true', 'Referer' => 'http://coolify.test/tags?ui=svelte', ...$headers]);
            $browser->visit('/tags');
        });
    })->with([
        'owner' => ['owner', ['newTagName' => 'New']], 'markup' => ['owner', ['newTagName' => '<b>x</b>yz']], 'only markup' => ['owner', ['newTagName' => '<bc>x']],
        'spaces' => ['owner', ['newTagName' => 'a b']], 'short' => ['owner', ['newTagName' => 'a']], 'long' => ['owner', ['newTagName' => str_repeat('é', 256)]],
        'missing' => ['owner', []], 'list' => ['owner', ['newTagName' => ['a']]], 'taken' => ['owner', ['newTagName' => 'WEB']],
        'member' => ['member', ['newTagName' => 'new']], 'granted' => ['granted', ['newTagName' => 'new']], 'no token' => ['owner', ['newTagName' => 'new'], ['X-XSRF-TOKEN' => null]],
        'json' => ['owner', ['newTagName' => 'a'], ['Accept' => 'application/json']],
    ]);

    it('connect a resource', function (string $user, string $tag, mixed $uuid) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $tag, $uuid) {
            stockShop();
            tagShop();
            linkEnvironment('env-staging', 'applied');
            accountLogin($browser, $user);
            $browser->visit('/projects');
            foreach ([1, 2] as $_) {
                $browser->post("/tags/$tag/resources", ['uuid' => $uuid], ['Accept' => 'application/json', 'Content-Type' => 'application/json']);
            }
        });
    })->with([
        'application' => ['owner', 'web', 'app-shop'], 'database' => ['owner', 'empty', 'more-influx'], 'service' => ['owner', 'web', 'service-shop'],
        'managed' => ['owner', 'web', 'more-app-2'], 'unknown' => ['owner', 'web', 'nothing'], 'other team' => ['member', 'web', 'service-cars'], 'list' => ['owner', 'web', ['app-shop']],
        'empty' => ['owner', 'web', null], 'member' => ['member', 'web', 'app-shop'], 'other tag' => ['owner', 'garage', 'app-shop'], 'granted' => ['granted', 'web', 'postgres-shop'],
    ]);

    it('delete a tag', function (string $user, string $tag) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $tag) {
            stockShop();
            tagShop();
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->send('DELETE', "/tags/$tag", [], ['X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP']), 'Accept' => 'application/json']);
        });
    })->with([['owner', 'web'], ['member', 'web'], ['granted', 'web'], ['owner', 'garage']]);

    it('redeploy a tag', function (string $user, string $tag) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $tag) {
            stockShop();
            tagShop();
            DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true]);
            DB::table('applications')->update(['docker_registry_image_name' => 'registry.example.com/shop']); // An application on two servers needs it.
            DB::table('taggables')->where('taggable_type', Service::class)->delete();
            deploymentRow('more-app-3', ['status' => 'queued', 'commit' => 'HEAD']);
            $browser->random(['deployment_uuid']);
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->post("/tags/$tag/redeploy", [], ['Accept' => 'application/json']);
        });
    })->with([['owner', 'web'], ['member', 'web']]); // An intended difference: PHP reports a start also when a tag has no resource.
});

describe('deployments page', function () {
    it('has the same props', function (string $user, string $query) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $query) {
            stockShop();
            deployShop();
            foreach (range(1, 16) as $i) {
                deploymentRow('app-shop', ['commit_message' => "Bulk $i"]);
            }
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $browser->visit("/deployments$query");
        });
    })->with([
        ['owner', ''], ['member', ''], ['granted', ''], ['root', ''],
        ['owner', '?page=2'], ['owner', '?page=3&perPage=10'], ['owner', '?page=99'], ['owner', '?page=0'], ['owner', '?page=x&perPage=x'], ['owner', '?perPage=25'], ['owner', '?perPage=5000'],
        ['owner', '?search=100%25'], ['owner', '?search=+NODE+2+'], ['owner', '?search=abc3'], ['owner', '?search=_'], ['owner', '?search[]=x&status[]=failed'],
        ['owner', '?status=failed'], ['owner', '?status=nothing'], ['owner', '?source=gitlab'], ['owner', '?server=1'], ['owner', '?server=2&project=1'], ['owner', '?project=2'], ['owner', '?project=x'], ['owner', '?project=&status='],
    ]);
});
