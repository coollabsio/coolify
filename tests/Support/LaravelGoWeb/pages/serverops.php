<?php

use App\Models\PrivateKey;
use Illuminate\Support\Facades\DB;

/** Every server gets a key, so that the SSH commands run. */
function serverOpsKey(): void
{
    static $pair;
    $pair ??= PrivateKey::generateNewKeyPair('ed25519');
    DB::table('private_keys')->insertOrIgnore(['id' => 1, 'uuid' => 'server-key', 'name' => 'Servers', 'private_key' => encrypt($pair['private_key'], false),
        'team_id' => DB::table('servers')->where('name', 'Node 10')->value('team_id'), 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
    DB::table('servers')->update(['private_key_id' => 1]);
}

/** The team of the destinations gets a network with resources and a Swarm network. */
function serverOpsDestinations(): void
{
    serverOpsKey();
    $server = DB::table('servers')->where('name', 'Node 10')->value('id');
    DB::table('standalone_dockers')->where('server_id', $server)->update(['uuid' => 'network-ten']);
    DB::table('standalone_dockers')->insert(['uuid' => 'network-empty', 'name' => 'Empty <b>', 'network' => 'empty', 'server_id' => $server]);
    DB::table('standalone_dockers')->where('server_id', DB::table('servers')->where('name', 'Foreign')->value('id'))->update(['uuid' => 'network-foreign']);
    DB::table('swarm_dockers')->insert(['uuid' => 'network-swarm', 'name' => 'Overlay', 'network' => 'overlay', 'server_id' => $server]);
    DB::table('server_settings')->whereIn('server_id', DB::table('servers')->whereIn('name', ['Node 10', 'Internal', 'Foreign'])->select('id'))
        ->update(['is_reachable' => true, 'is_usable' => true]);
}

describe('destination pages', function () {
    it('have the same props for each access', function (string $user, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $path) {
            serverOpsDestinations();
            $browser->login($user);
            $browser->get("$path?ui=svelte");
            $browser->visit($path);
            $user === 'granted' && $browser->refusedWithoutTeamList();
        });
    })->with(['root', 'owner', 'member', 'granted', 'guarded'])->with([
        '/destination/network-ten', '/destination/network-ten/danger', '/destination/network-ten/resources', '/destination/network-empty/resources',
        '/destination/network-swarm', '/destination/network-swarm/resources', '/destination/network-foreign', '/destination/unknown',
    ]);

    it('list the networks of usable servers', function (string $user, array $settings) {
        $pages = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $settings) {
            serverOpsDestinations();
            $browser->random(['network']);
            DB::table('server_settings')->where('server_id', DB::table('servers')->where('name', 'Node 10')->value('id'))->update(['is_reachable' => true, ...$settings]);
            $browser->login($user);

            return $browser->visit('/destinations')->page();
        });
        expect($pages->props)->not->toBeNull();
    })->with(['owner', 'member'])->with([
        'both' => [[]], 'worker' => [['is_swarm_worker' => true]], 'disabled' => [['force_disabled' => true]], 'build role' => [['server_role' => 'build']],
        'deployment role' => [['server_role' => 'deployment', 'is_build_server' => true]], 'old build server' => [['server_role' => null, 'is_build_server' => true]],
        'unreachable' => [['is_reachable' => false]],
    ]);
});

const SERVER_OPS_JSON = ['Accept' => 'application/json', 'Content-Type' => 'application/json', 'X-Requested-With' => 'XMLHttpRequest'];

/** Sends JSON as the pages do. An array body becomes a DELETE or POST with these fields. */
function serverOpsPost(LaravelGoWebBrowser $browser, string $path, array $body = [], string $method = 'POST'): object
{
    $reply = $browser->send($method, $path, $body, [...SERVER_OPS_JSON, 'X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP'] ?? '')]);

    return (object) ['status' => $reply->status, 'body' => json_decode($reply->body)];
}

describe('destination actions', function () {
    it('create a destination', function (string $user, string $server, mixed $name, mixed $network, bool $created) {
        $found = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $server, $name, $network) {
            serverOpsDestinations();
            $browser->random(['network'], false);
            DB::table('servers')->where('name', 'node 2')->update(['user' => 'ubuntu']);
            DB::table('server_settings')->where('server_id', DB::table('servers')->where('name', 'node 2')->value('id'))->update(['is_reachable' => true, 'is_usable' => true]);
            $id = is_numeric($server) ? $server : DB::table('servers')->where('name', $server)->value('id');
            $browser->login($user);
            $browser->visit('/destinations');
            $browser->post('/destinations', ['serverId' => $id, 'name' => $name, 'network' => $network], ['X-Inertia' => 'true', 'X-Requested-With' => 'XMLHttpRequest', 'Referer' => LaravelGoWebLab::ORIGIN.'/destinations?ui=svelte']);

            return DB::table('standalone_dockers')->where('network', $network)->where('name', trim(strip_tags((string) $name)))->exists();
        });
        expect($found)->toBe($created && $user === 'owner');
    })->with(['owner', 'member'])->with([
        'root user' => ['Node 10', ' Shop <b>net</b> ', 'shop-net', true],
        'other user' => ['node 2', 'Shop', 'shop-net', true],
        'taken network' => ['Node 10', 'Shop', 'empty', false],
        'empty form' => ['Node 10', '', '', false],
        'bad network' => ['Node 10', 'Shop', "a b';id", false],
        'long network' => ['Node 10', 'Shop', str_repeat('a', 256), false],
        'other team' => ['Foreign', 'Shop', 'shop-net', false],
        'unknown server' => ['999', 'Shop', 'shop-net', false],
        'no number' => ['1x', 'Shop', 'shop-net', false],
    ]);

    it('rename a destination', function (string $user, string $destination, mixed $name) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $destination, $name) {
            serverOpsDestinations();
            $browser->login($user);
            serverOpsPost($browser, "/destination/$destination", ['name' => $name]);
            serverOpsPost($browser, "/destination/$destination", ['name' => $name]);
            $browser->cookies['XSRF-TOKEN-HTTP'] = 'x';
            serverOpsPost($browser, "/destination/$destination", ['name' => 'Without a token']);
        });
    })->with([['owner', 'network-ten'], ['owner', 'network-swarm'], ['owner', 'network-foreign'], ['member', 'network-ten'], ['granted', 'network-ten'], ['root', 'network-ten']])
        ->with(['text' => ['  New <i>name</i> & "x" '], 'empty' => [''], 'spaces' => ['   '], 'number' => [12], 'true' => [true], 'list' => [['a']], 'null' => [null]]);

    it('delete a destination', function (string $user, string $destination, array $ssh, bool $gone) {
        $left = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $destination, $ssh) {
            serverOpsDestinations();
            $browser->login($user);
            $browser->outside($ssh);
            serverOpsPost($browser, "/destination/$destination", [], 'DELETE');

            return DB::table('standalone_dockers')->where('uuid', $destination)->count() + DB::table('swarm_dockers')->where('uuid', $destination)->count();
        });
        expect($left === 0)->toBe($gone);
    })->with([
        'network' => ['owner', 'network-empty', [], true],
        'refused by Docker' => ['owner', 'network-empty', [['match' => 'docker network rm', 'exit_code' => 1, 'stderr' => "error: network <empty> has active endpoints\n"]], false],
        'swarm' => ['owner', 'network-swarm', [], true],
        'in use' => ['owner', 'network-ten', [], false],
        'member' => ['member', 'network-empty', [], false],
        'other team' => ['root', 'network-empty', [], false],
    ]);
});
