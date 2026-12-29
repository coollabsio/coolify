<?php

use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

function newServerJson(LaravelGoWebBrowser $browser, string $path, array $body = [], string $method = 'POST'): object
{
    return $browser->send($method, $path, $method === 'GET' ? null : $body, ['Accept' => 'application/json', 'Content-Type' => 'application/json', 'X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP'] ?? '')]);
}

function newServerTeam(): int
{
    $team = DB::table('teams')->where('name', 'Bakery')->value('id');
    DB::table('teams')->where('id', $team)->update(['scan_images_on_new_servers' => true]);
    foreach (['hetzner' => 'token-hetzner', 'digitalocean' => 'token-ocean'] as $provider => $uuid) {
        DB::table('cloud_provider_tokens')->insert(['uuid' => $uuid, 'team_id' => $team, 'provider' => $provider, 'token' => encrypt('secret', false), 'name' => "My $provider", 'created_at' => now(), 'updated_at' => now()]);
    }
    DB::table('cloud_provider_tokens')->insert(['uuid' => 'token-foreign', 'team_id' => DB::table('teams')->where('name', 'Garage')->value('id'), 'provider' => 'hetzner', 'token' => encrypt('secret', false), 'name' => 'Foreign', 'created_at' => now(), 'updated_at' => now()]);
    foreach (['Bakery' => 'Mine', 'Garage' => 'Theirs'] as $owner => $name) {
        DB::table('private_keys')->insert(['uuid' => "key-$name", 'name' => "Key $name", 'private_key' => encrypt(webServerKey('ed25519')['private_key'], false), 'team_id' => DB::table('teams')->where('name', $owner)->value('id'), 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
        DB::table('cloud_init_scripts')->insert(['team_id' => DB::table('teams')->where('name', $owner)->value('id'), 'name' => $name, 'script' => encrypt("#cloud-config\n# $name", false), 'created_at' => now(), 'updated_at' => now()]);
    }

    return $team;
}

/** @return list<array<string, mixed>> the lists of an account at each provider, and the replies to an order */
/** What each provider answers. One case needs only a few of them. */
function newServerProviders(): array
{
    $hetzner = 'https://api.hetzner.cloud/v1';
    $vultr = 'https://api.vultr.com/v2';
    $ocean = 'https://api.digitalocean.com/v2';
    $hostinger = 'https://developers.hostinger.com/api';
    $bought = ['id' => 42, 'status' => 'initializing', 'public_net' => ['ipv4' => ['ip' => '203.0.113.7'], 'ipv6' => ['ip' => '2001:db8:1::/64']]];

    return array_map(fn (array $reply): array => $reply + ['optional' => true], [
        ['match' => "GET $hetzner/locations", 'body' => ['locations' => [['id' => 1, 'name' => 'fsn1']]]],
        ['match' => "GET $hetzner/server_types", 'body' => ['server_types' => [
            ['id' => 1, 'name' => 'cx22', 'locations' => [['name' => 'fsn1', 'available' => true], ['name' => 'hel1', 'available' => false]]],
            ['id' => 2, 'name' => 'old', 'deprecated' => true, 'locations' => [['name' => 'fsn1']]],
        ]]],
        ['match' => "GET $hetzner/images", 'body' => ['images' => [
            ['id' => 3, 'name' => 'ubuntu-24.04', 'type' => 'system', 'labels' => []], ['id' => 4, 'name' => 'debian-13', 'type' => 'system', 'deprecated' => null],
            ['id' => 5, 'name' => 'alma', 'type' => 'system', 'deprecated' => true], ['id' => 6, 'name' => 'backup', 'type' => 'snapshot'],
        ]]],
        ['match' => "GET $hetzner/ssh_keys", 'body' => ['ssh_keys' => [['id' => 8, 'name' => 'Laptop', 'fingerprint' => 'aa:bb']]]],
        ['match' => "GET $hetzner/firewalls", 'body' => ['firewalls' => [['id' => 2, 'name' => 'web'], ['id' => 3, 'name' => 'db']]]],
        ['match' => "GET $hetzner/networks", 'body' => ['networks' => []]],
        ['match' => "POST $hetzner/ssh_keys", 'status' => 201, 'body' => ['ssh_key' => ['id' => 9]]],
        ['match' => "POST $hetzner/servers/42/actions/enable_backup", 'status' => 500, 'body' => []],
        ['match' => "POST $hetzner/servers", 'status' => 201, 'body' => ['server' => $bought]],
        ['match' => "GET $vultr/regions", 'body' => ['regions' => [['id' => 'ewr'], ['id' => 'ams']]]],
        ['match' => "GET $vultr/plans", 'body' => ['plans' => [['id' => 'b', 'monthly_cost' => 10], ['id' => 'a', 'monthly_cost' => 2.5], ['id' => 'c', 'monthly_cost' => 6]]]],
        ['match' => "GET $vultr/os", 'body' => ['os' => [['id' => 1743, 'name' => 'Ubuntu'], ['id' => 2136, 'name' => 'Debian']]]],
        ['match' => "GET $vultr/ssh-keys", 'body' => ['ssh_keys' => [['id' => 'k1', 'ssh_key' => 'ssh-rsa AAAA x']]]],
        ['match' => "POST $vultr/ssh-keys", 'status' => 201, 'body' => ['ssh_key' => ['id' => 'k2']]],
        ['match' => "POST $vultr/instances", 'status' => 202, 'body' => ['instance' => ['id' => 'v-1', 'status' => 'pending', 'main_ip' => '0.0.0.0', 'v6_main_ip' => '']]],
        ['match' => "GET $vultr/instances/v-1", 'body' => ['instance' => ['id' => 'v-1', 'status' => 'active', 'main_ip' => '203.0.113.8', 'v6_main_ip' => '']]],
        ['match' => "GET $ocean/regions", 'body' => ['regions' => [['slug' => 'nyc1', 'available' => true], ['slug' => 'sfo1', 'available' => false]]]],
        ['match' => "GET $ocean/sizes", 'body' => ['sizes' => [['slug' => 's-1vcpu-1gb', 'available' => true, 'price_monthly' => 6.0]]]],
        ['match' => "GET $ocean/images", 'body' => ['images' => [['id' => 1, 'distribution' => 'Ubuntu', 'name' => '24.04', 'public' => true], ['id' => 2, 'distribution' => 'Debian', 'name' => '13', 'public' => true], ['id' => 3, 'distribution' => 'Debian', 'name' => '12', 'public' => true]]]],
        ['match' => "GET $ocean/account/keys", 'body' => ['ssh_keys' => []]],
        ['match' => "POST $ocean/account/keys", 'status' => 201, 'body' => ['ssh_key' => ['id' => 11]]],
        ['match' => "POST $ocean/droplets", 'status' => 202, 'body' => ['droplet' => ['id' => 77, 'status' => 'new', 'networks' => ['v4' => [], 'v6' => []]]]],
        ['match' => "GET $ocean/droplets/77", 'body' => ['droplet' => ['id' => 77, 'status' => 'active', 'networks' => ['v4' => [['type' => 'public', 'ip_address' => '203.0.113.9']], 'v6' => []]]]],
        ['match' => "GET $hostinger/vps/v1/data-centers", 'body' => [['id' => 12, 'name' => 'phx'], ['id' => 13, 'name' => 'bos']]],
        ['match' => "GET $hostinger/vps/v1/templates", 'body' => [['id' => 1002, 'name' => 'Ubuntu 24.04 LTS'], ['id' => 1003, 'name' => 'Ubuntu 24.04 with Docker'], ['id' => 1001, 'name' => 'Debian 13']]],
        ['match' => "GET $hostinger/billing/v1/catalog", 'body' => [
            ['id' => 'hostingercom-vps-kvm2', 'name' => 'KVM 2', 'prices' => [['id' => 'kvm2-1y', 'currency' => 'usd', 'price' => 16789, 'first_period_price' => 8388, 'period' => 1, 'period_unit' => 'year'], ['id' => 'kvm2-1m', 'currency' => 'USD', 'price' => 1799, 'period' => 1, 'period_unit' => 'month']]],
            ['id' => 'hostingercom-vps-kvm1', 'prices' => [['id' => 'kvm1-2y', 'currency' => 'EUR', 'price' => 100, 'first_period_price' => 5, 'period' => 2, 'period_unit' => 'year'], ['id' => 'kvm1-w', 'price' => 99, 'period' => 3, 'period_unit' => 'week']]],
            ['id' => 'hostingercom-vps-game1', 'name' => 'Game', 'prices' => [['id' => 'game', 'price' => 1]]],
        ]],
        ['match' => "GET $hostinger/vps/v1/public-keys", 'body' => ['data' => [['id' => 5, 'name' => 'Laptop']]]],
        ['match' => "GET $hostinger/vps/v1/post-install-scripts", 'status' => 403, 'body' => ['message' => 'No access']],
        ['match' => "GET $hostinger/vps/v1/virtual-machines/900", 'body' => ['id' => 900, 'state' => 'running', 'ipv4' => [['address' => '203.0.113.10']]]],
        ['match' => "GET $hostinger/vps/v1/virtual-machines", 'body' => []],
        ['match' => "POST $hostinger/vps/v1/virtual-machines", 'body' => ['virtual_machine' => ['id' => 900, 'state' => 'creating', 'ipv4' => null]]],
        ['match' => "POST $hostinger/vps/v1/public-keys/attach", 'body' => []],
    ]);
}

const NEW_CLOUD_SERVERS = [
    'hetzner' => ['server_name' => 'Web.Example.com', 'selected_location' => 'fsn1', 'selected_image' => '3', 'selected_server_type' => 'cx22', 'selectedHetznerSshKeyIds' => ['8', 8], 'selectedHetznerFirewallIds' => [2],
        'enable_ipv4' => true, 'enable_ipv6' => '1', 'enable_backups' => false],
    'vultr' => ['server_name' => 'Web', 'selected_region' => 'ewr', 'selected_plan' => 'a', 'selected_os_id' => 1743, 'selectedVultrSshKeyIds' => ['k1'], 'enable_ipv6' => false, 'disable_public_ipv4' => false],
    'digital-ocean' => ['server_name' => 'Web', 'selected_region' => 'nyc1', 'selected_image' => 1, 'selected_size' => 's-1vcpu-1gb', 'selectedDigitalOceanSshKeyIds' => [], 'enable_ipv6' => true, 'monitoring' => '1'],
    'hostinger' => ['server_name' => 'Web.example.com', 'selected_data_center_id' => 12, 'selected_template_id' => 1002, 'selected_price_id' => 'kvm2-1m', 'enable_backups' => false, 'selected_public_key_ids' => [5]],
];

const NEW_SERVER_TOKENS = ['hetzner' => 'token-hetzner', 'digital-ocean' => 'token-ocean', 'vultr' => 'token-vultr', 'hostinger' => 'token-hostinger'];

function newCloudServerTeam(): int
{
    $team = newServerTeam();
    foreach (['vultr', 'hostinger'] as $provider) {
        DB::table('cloud_provider_tokens')->insert(['uuid' => "token-$provider", 'team_id' => $team, 'provider' => $provider, 'token' => encrypt('secret', false), 'name' => $provider, 'created_at' => now(), 'updated_at' => now()]);
    }

    return $team;
}

describe('new server', function () {
    it('has the same props for each access', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            newServerTeam();
            // The proposed name of the server is random.
            accountLogin($browser->random(['name', 'serverName'], sameLength: false), $user);
            $browser->get('/servers/new?ui=svelte');
            foreach (['', '/manual', '/hetzner', '/vultr', '/digital-ocean', '/hostinger', '/hetzner/token-hetzner', '/digital-ocean/token-ocean', '/hetzner/token-ocean', '/hetzner/token-foreign'] as $path) {
                $browser->visit("/servers/new$path");
            }
        });
    })->with(['owner', 'guarded', 'member', 'granted', 'root']);

    it('connects a server by its address', function (array $change, string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($change, $user) {
            newServerTeam();
            $keys = DB::table('private_keys')->join('teams', 'teams.id', '=', 'private_keys.team_id')->pluck('private_keys.id', 'teams.name');
            $change = array_map(fn (mixed $value): mixed => $value === 'FOREIGN' ? $keys['Garage'] : $value, $change);
            $browser->login($user);
            newServerJson($browser, '/servers/new/manual', [...['private_key_id' => $keys['Bakery'], 'name' => 'New node', 'description' => 'Rack 4', 'ip' => ' 192.0.2.44 ', 'user' => 'deploy', 'port' => '2222', 'server_role' => 'deployment'], ...$change]);
        });
    })->with([
        'valid' => [['scan_images' => 'on']],
        'build server' => [['server_role' => 'build', 'description' => null]],
        'both, IPv6' => [['server_role' => 'both', 'ip' => '[2001:DB8::1]']],
        'used address' => [['ip' => '10.0.0.10', 'port' => 22]],
        'no key' => [['private_key_id' => null]],
        'key of another team' => [['private_key_id' => 'FOREIGN']],
        'key as text' => [['private_key_id' => 'abc']],
        'empty' => [['name' => '', 'ip' => '', 'user' => '', 'port' => '', 'server_role' => '']],
        'invalid' => [['name' => '<b>', 'description' => '<script>', 'ip' => '-oProxyCommand=id', 'user' => 'root; id', 'port' => 99999, 'server_role' => 'root']],
        'member' => [[], 'member'],
    ]);

    it('creates and inspects private keys', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $team = newServerTeam();
            $private = webServerKey('ed25519')['private_key'];
            $browser->login($user);
            foreach ([['name' => '', 'value' => ''], ['name' => 'Mine', 'description' => 'x', 'value' => 'no key', 'teamId' => $team], ['name' => 'Mine', 'value' => $private, 'teamId' => $team + 1], ['name' => 'Mine', 'value' => $private, 'teamId' => $team]] as $form) {
                newServerJson($browser, '/servers/new/private-keys/inspect', $form);
                newServerJson($browser, '/servers/new/private-keys', $form);
            }
            newServerJson($browser, '/servers/new/private-keys/generate', ['type' => 'dsa']);
        });
    })->with(['owner', 'member']);

    it('saves a token that the provider accepts', function (int $status, array $form, string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($status, $form, $user) {
            $team = newServerTeam();
            $browser->outside(http: [['match' => 'GET https://api.hetzner.cloud/v1/servers', 'status' => $status, 'body' => ['servers' => []]]]);
            $browser->login($user);
            $browser->post('/servers/new/hetzner/tokens', ['teamId' => $team, 'token' => 'abc', 'name' => 'New', ...$form], ['X-Inertia' => 'true', 'Referer' => 'http://'.LaravelGoWebLab::HOST.'/servers/new/hetzner?ui=svelte']);
            $browser->visit('/servers/new/hetzner');
        });
    })->with([
        'accepted' => [200, ['description' => 'For tests']],
        'refused' => [401, []],
        'incomplete' => [200, ['token' => '', 'name' => '']],
        'other team' => [200, ['teamId' => 999999]],
        'member' => [200, [], 'member'],
    ]);

    it('reads a saved script of the team', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $team = newServerTeam();
            $browser->login($user);
            foreach (DB::table('cloud_init_scripts')->orderBy('id')->pluck('id') as $id) {
                foreach (["?teamId=$team", '?teamId='.($team + 1), ''] as $query) {
                    newServerJson($browser, "/servers/new/hetzner/token-hetzner/cloud-init-scripts/$id$query", method: 'GET');
                }
                newServerJson($browser, "/servers/new/hetzner/token-foreign/cloud-init-scripts/$id?teamId=$team", method: 'GET');
            }
        });
    })->with(['owner', 'member']);

    it('lists what the provider sells', function (string $type, string $user = 'owner', array $http = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type, $user, $http) {
            $team = newCloudServerTeam();
            accountLogin($browser, $user);
            $browser->outside(http: [...$http, ...newServerProviders()]);
            $token = NEW_SERVER_TOKENS[$type];
            if ($user === 'owner' && $http === []) {
                expect(newServerJson($browser, "/servers/new/$type/$token/data", ['teamId' => $team])->body)->toContain('"data":{');
            }
            foreach ([[$token, $team], [$token, $team + 1], ['token-foreign', $team], ['none', $team]] as [$uuid, $id]) {
                newServerJson($browser, "/servers/new/$type/$uuid/data", ['teamId' => $id]);
            }
        });
    })->with(array_keys(NEW_SERVER_TOKENS))->with([
        'owner' => ['owner'], 'admin' => ['guarded'], 'member' => ['member'],
        'refused token' => ['owner', [['match' => 'GET', 'status' => 401, 'body' => ['error' => 'Invalid <token>', 'message' => 'Invalid <token>']]]],
        'rate limit' => ['owner', [['match' => 'GET', 'status' => 429, 'headers' => ['Retry-After' => '0'], 'body' => []]]],
    ]);

    it('buys a server', function (string $type, array $change = [], array $teamRow = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type, $change, $teamRow) {
            $team = newCloudServerTeam();
            $keys = DB::table('private_keys')->join('teams', 'teams.id', '=', 'private_keys.team_id')->pluck('private_keys.id', 'teams.name');
            $change = array_map(fn (mixed $value): mixed => $value === 'FOREIGN' ? $keys['Garage'] : $value, $change);
            accountLogin($browser, 'owner');
            $teamRow === [] || DB::table('teams')->where('id', $team)->update($teamRow);
            Cache::flush();
            $servers = DB::table('servers')->count();
            $browser->outside(http: newServerProviders());
            newServerJson($browser, "/servers/new/$type/".NEW_SERVER_TOKENS[$type], $change + ['teamId' => $team, 'private_key_id' => (string) $keys['Bakery']] + NEW_CLOUD_SERVERS[$type]);
            expect(DB::table('servers')->count())->toBe($servers + 1);
            $browser->visit('/servers');
        });
    })->with([
        'Hetzner' => ['hetzner'], 'Vultr' => ['vultr'], 'DigitalOcean' => ['digital-ocean'], 'Hostinger' => ['hostinger'],
        'Hetzner with a script' => ['hetzner', ['cloud_init_script' => "#cloud-config\npackages: [git]", 'save_cloud_init_script' => true, 'cloud_init_script_name' => 'Git', 'scan_images' => 'on', 'enable_backups' => '1']],
        'Hetzner with backups' => ['hetzner', ['enable_backups' => 1, 'scan_images' => 'on', 'enable_ipv4' => false]],
        'Vultr with a script' => ['vultr', ['cloud_init_script' => "#cloud-config\npackages: [git]", 'save_cloud_init_script' => '1', 'cloud_init_script_name' => '', 'enable_ipv6' => true, 'disable_public_ipv4' => true]],
        'onboarding' => ['digital-ocean', ['scan_images' => 'on'], ['show_boarding' => true]],
    ]);

    it('does not buy a server', function (string $type, array $change = [], array $http = [], string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type, $change, $http, $user) {
            $team = newCloudServerTeam();
            $keys = DB::table('private_keys')->join('teams', 'teams.id', '=', 'private_keys.team_id')->pluck('private_keys.id', 'teams.name');
            $change = array_map(fn (mixed $value): mixed => $value === 'FOREIGN' ? $keys['Garage'] : $value, $change);
            accountLogin($browser, $user);
            Cache::flush();
            $servers = DB::table('servers')->count();
            $browser->outside(http: [...$http, ...newServerProviders()]);
            newServerJson($browser, "/servers/new/$type/".NEW_SERVER_TOKENS[$type], $change + ['teamId' => $team, 'private_key_id' => (string) $keys['Bakery']] + NEW_CLOUD_SERVERS[$type]);
            expect(DB::table('servers')->count())->toBe($servers);
            $browser->visit('/servers');
        });
    })->with([
        'out of stock' => ['hetzner', ['selected_location' => 'hel1']],
        'no address' => ['hetzner', ['enable_ipv4' => false, 'enable_ipv6' => false]],
        'Vultr without an address' => ['vultr', ['disable_public_ipv4' => true]],
        'provider says no' => ['hetzner', ['cloud_init_script' => "#cloud-config\n", 'save_cloud_init_script' => true, 'cloud_init_script_name' => 'Kept'], [['match' => 'POST https://api.hetzner.cloud/v1/servers', 'status' => 403, 'body' => ['error' => ['message' => 'server limit <5>', 'code' => 'resource_limit_exceeded']]]]],
        'Vultr says no' => ['vultr', [], [['match' => 'POST https://api.vultr.com/v2/instances', 'status' => 400, 'body' => ['error' => 'No <plan>']]]],
        'nothing of Hostinger is sold' => ['hostinger', ['selected_data_center_id' => 1, 'selected_template_id' => 1, 'selected_price_id' => 'x', 'selected_public_key_ids' => [5, 6]]],
        'Hostinger script' => ['hostinger', ['selected_post_install_script_id' => 4]],
        'Hostinger takes no payment' => ['hostinger', [], [['match' => 'POST https://developers.hostinger.com/api/vps/v1/virtual-machines', 'status' => 402, 'body' => ['message' => 'Card <declined>']]]],
        'invalid Hetzner' => ['hetzner', ['server_name' => 'a_b;', 'selected_image' => 'x', 'private_key_id' => 'FOREIGN', 'selectedHetznerSshKeyIds' => ['x', 'y'], 'enable_backups' => 'maybe', 'cloud_init_script' => 'a: [', 'selected_cloud_init_script_id' => 999999]],
        'invalid Vultr' => ['vultr', ['server_name' => '', 'selected_region' => '', 'selected_os_id' => null, 'private_key_id' => 'abc', 'selectedVultrSshKeyIds' => 'k']],
        'invalid DigitalOcean' => ['digital-ocean', ['selected_image' => null, 'selected_size' => ['x'], 'monitoring' => null, 'private_key_id' => null]],
        'invalid Hostinger' => ['hostinger', ['selected_public_key_ids' => null, 'selected_price_id' => 4, 'selected_post_install_script_id' => 'x']],
        'other team' => ['hetzner', ['teamId' => 999999]],
        'member' => ['hetzner', [], [], 'member'],
    ]);
});
