<?php

use Illuminate\Support\Arr;
use Illuminate\Support\Facades\DB;

/** Resources with every text that the search shows or matches. */
function searchShop(LaravelGoWebLab $lab): void
{
    openShop($lab);
    $setup = [
        ['applications', 'app-shop', ['name' => 'Web ÄPP', 'description' => 'The <b>Shop</b>', 'fqdn' => 'https://a.example, https://b.example/x,https://C.example', 'custom_labels' => null]],
        ['services', 'service-shop', ['name' => 'Stats', 'description' => null]],
        ['services', 'service-blog', ['name' => 'Analytics', 'description' => 'Numbers']],
        ['standalone_postgresqls', 'postgres-shop', ['name' => 'Shop DATA', 'description' => 'Orders']],
        ['environments', 'env-staging', ['description' => null]],
        ['servers', DB::table('servers')->where('name', 'Node 10')->value('uuid'), ['description' => 'Main <Node>', 'ip' => '10.0.0.10']],
    ];
    foreach ($setup as [$table, $uuid, $values]) {
        DB::table($table)->where('uuid', $uuid)->update($values);
    }
    $shop = DB::table('applications')->where('uuid', 'app-shop')->first();
    $copy = function (string $uuid, string $name, array $values, bool $readonly = true) use ($shop): void {
        $id = DB::table('applications')->insertGetId([...Arr::except((array) $shop, 'id'), 'uuid' => $uuid, 'name' => $name, ...$values]);
        DB::table('application_settings')->insert(['application_id' => $id, 'is_container_label_readonly_enabled' => $readonly, 'created_at' => now(), 'updated_at' => now()]);
    };
    $copy('app-compose', 'Compose', ['build_pack' => 'dockercompose', 'fqdn' => null, 'docker_compose_domains' => json_encode(['web' => ['domain' => 'https://web.example'], 'api' => ['domain' => 'https://api.example,https://api2.example'], 'none' => 'x'])]);
    $copy('app-broken', 'Compose broken', ['build_pack' => 'dockercompose', 'docker_compose_domains' => '{x']);
    $copy('app-labels', 'Labels', ['custom_labels' => base64_encode("traefik.enable=true\ntraefik.http.routers.a.rule=Host(`label.example`) && PathPrefix(`/x`)\ntraefik.http.routers.a.entryPoints=https")], false);
    $copy('app-deleted', 'Deleted', ['deleted_at' => now()]);
    $service = DB::table('services')->where('uuid', 'service-shop')->value('id');
    foreach (['web' => 'https://one.example:3000, https://two.example', 'worker' => null, 'docs' => 'https://docs.example'] as $name => $fqdn) {
        DB::table('service_applications')->insert(['uuid' => "part-$name", 'name' => $name, 'fqdn' => $fqdn, 'service_id' => $service, 'created_at' => now(), 'updated_at' => now()]);
    }
    DB::table('service_databases')->insert(['uuid' => 'part-db', 'name' => 'db', 'service_id' => $service, 'created_at' => now(), 'updated_at' => now()]);
}

describe('account search', function () {
    it('lists the pages and the resources', function (string $user, ?Closure $prepare = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $prepare) {
            searchShop($lab);
            $prepare && $prepare($lab);
            $runtime = $browser->runtime;
            $browser->login($user);
            $browser->get('/shell/search', ACCOUNT_JSON);
            DB::table('projects')->where('uuid', 'project-blog')->update(['name' => 'Changed in the database']);
            // Both runtimes read the entry that the first request saved.
            $browser->on('php')->get('/shell/search', ACCOUNT_JSON);
            $browser->on('go')->get('/shell/search', ACCOUNT_JSON);
            $browser->on($runtime);
        });
    })->with([
        ['owner'], ['member'], ['granted'], ['root'], ['undecided'],
        'team grant' => ['granted', fn (LaravelGoWebLab $lab) => DB::table('team_user')->where('user_id', $lab->ids['users']['granted'])->update(['access' => json_encode([['scope' => 'team', 'uuid' => null, 'levels' => ['write']]])])],
        'project grant' => ['granted', fn (LaravelGoWebLab $lab) => DB::table('team_user')->where('user_id', $lab->ids['users']['granted'])->update(['access' => json_encode([['scope' => 'project', 'uuid' => 'project-blog', 'levels' => ['read']]])])],
        'own address' => ['owner', fn () => DB::table('instance_settings')->update(['fqdn' => 'https://coolify.example'])],
        'public address' => ['owner', fn () => DB::table('instance_settings')->update(['fqdn' => null, 'public_ipv4' => '192.0.2.1'])],
    ]);

    it('gives the forms for new records', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user) {
            openShop($lab);
            sourceKey($lab, 'bakery', 'Storage key');
            $browser->random(['name'], false);
            $browser->login($user);
            foreach (['source', 'storage', 'private-key'] as $type) {
                $browser->get("/shell/search/create-form/$type", ACCOUNT_JSON);
            }
        });
    })->with(['owner', 'member', 'granted', 'root', 'undecided']);

    it('offers the places for a new resource', function (string $user, ?Closure $prepare = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $prepare) {
            openShop($lab);
            $prepare && $prepare($lab);
            $browser->login($user);
            $browser->get('/shell/search/servers', ACCOUNT_JSON);
            foreach (['Node 10', 'builder', 'swarm', 'gone', 'Foreign'] as $server) {
                $browser->get('/shell/search/destinations?server='.DB::table('servers')->where('name', $server)->value('id'), ACCOUNT_JSON);
            }
            foreach (['', '?server=', '?server=x', '?server=-1', '?server=99999', '?server[]=1'] as $query) {
                $browser->get("/shell/search/destinations$query", ACCOUNT_JSON);
            }
            $browser->get('/shell/search/projects', ACCOUNT_JSON);
            foreach (['', '?project=project-shop', '?project=project-empty', '?project=project-cars', '?project=none', '?project[]=1', '?project='.str_repeat('x', 256)] as $query) {
                $browser->get("/shell/search/environments$query", ACCOUNT_JSON);
            }
        });
    })->with([
        ['owner'], ['member'], ['granted'],
        'without projects' => ['owner', fn (LaravelGoWebLab $lab) => DB::table('projects')->where('team_id', $lab->ids['teams']['bakery'])->update(['team_id' => $lab->ids['teams']['strict']])],
        'member who can write' => ['member', fn (LaravelGoWebLab $lab) => DB::table('team_user')->where('user_id', $lab->ids['users']['member'])->update(['access' => json_encode([['scope' => 'team', 'uuid' => null, 'levels' => ['write']]])])],
    ]);

    it('creates the resource in the place', function (array $form, string $user = 'owner', array $grant = []) {
        $place = ['server' => 'server:Node 10', 'destination' => 'network:Node 10', 'project' => 'project-shop', 'environment' => 'env-staging'];
        createIn(fn (LaravelGoWebBrowser $browser) => $browser->post('/shell/search/choose', array_filter(fillCreate([...$place, ...$form]), fn (mixed $value): bool => $value !== null), CREATE_JSON), $user, grant: $grant);
    })->with([
        'mysql' => [['type' => 'mysql']], 'sqlite' => [['type' => 'sqlite']], 'postgresql' => [['type' => 'postgresql']], 'redis' => [['type' => 'redis']],
        'service' => [['type' => 'one-click-service-ghost']], 'unknown service' => [['type' => 'one-click-service-none']], 'public' => [['type' => 'public']], 'image' => [['type' => 'docker-image']],
        'project' => [['type' => 'project']], 'canvas' => [['type' => 'canvas']], 'other case' => [['type' => 'MySQL']], 'no type' => [['type' => null]], 'long type' => [['type' => str_repeat('x', 256)]],
        'nothing' => [['type' => null, 'server' => null, 'destination' => null, 'project' => null, 'environment' => null]], 'lists' => [['type' => ['a'], 'server' => ['a'], 'destination' => ['a'], 'project' => ['a'], 'environment' => ['a']]],
        'foreign server' => [['type' => 'mysql', 'server' => 'server:Foreign', 'destination' => 'network:Foreign']], 'other network' => [['type' => 'mysql', 'destination' => 'network:node 2']],
        'build server' => [['type' => 'mysql', 'server' => 'server:builder', 'destination' => 'network:builder']], 'form on a build server' => [['type' => 'public', 'server' => 'server:builder', 'destination' => 'network:builder']],
        'foreign project' => [['type' => 'mysql', 'project' => 'project-cars', 'environment' => 'env-cars']], 'environment of another project' => [['type' => 'mysql', 'environment' => 'env-blog']], 'no environment' => [['type' => 'mysql', 'environment' => 'none']],
        'by a member' => [['type' => 'mysql'], 'member'], 'with a grant on the environment' => [['type' => 'mysql'], 'granted'], 'with a grant on the team' => [['type' => 'mysql'], 'granted', ['team', null, 'write']],
    ]);

    it('creates a project or a team', function (string $user, array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form) {
            $browser->random(['uuid', 'project_uuid', 'environment_uuid', 'redirect']);
            $browser->login($user);
            $browser->post('/shell/search/project', $form, ACCOUNT_JSON);
            $browser->post('/shell/search/team', $form, ACCOUNT_JSON);
            $browser->visit('/team');
        });
    })->with(['owner', 'member', 'granted', 'root'])->with([
        'both' => [['name' => 'New (one)', 'description' => "A 'text' & more"]], 'markup' => [['name' => 'New <b>one</b>', 'description' => 'A text']], 'no text' => [['name' => 'New one']], 'nothing' => [[]], 'short' => [['name' => 'ab', 'description' => str_repeat('x', 256)]],
        'signs' => [['name' => 'a;b$c', 'description' => 'x`y']], 'lists' => [['name' => ['a'], 'description' => ['b']]],
    ]);

    it('needs a user', function (string $method, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($method, $path) {
            $runtime = $browser->runtime;
            $browser->on('php')->get('/login?ui=svelte');
            $browser->on($runtime)->send($method, "/shell/search$path", [], [...profileToken($browser), ...ACCOUNT_JSON]);
        });
    })->with([['GET', ''], ['GET', '/servers'], ['GET', '/create-form/storage'], ['POST', '/choose'], ['POST', '/team'], ['POST', '/project']]);
});
