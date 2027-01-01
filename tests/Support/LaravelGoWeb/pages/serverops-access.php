<?php

use App\Models\IntegrationToken;
use Illuminate\Support\Facades\DB;

const TUNNEL_API = 'https://api.cloudflare.com/client/v4';
const TUNNEL_ZONE = ['id' => 'cf-zone', 'name' => 'example.com', 'status' => 'active', 'account' => ['id' => 'acc', 'name' => 'Account']];

/** Three tokens of the team, one without the tunnel capability, and one token of another team. */
function tunnelTokens(bool $zone = true): int
{
    $team = DB::table('servers')->where('name', 'Node 10')->value('team_id');
    $token = fn (string $uuid, int $team, array $values): int => IntegrationToken::forceCreate(['uuid' => $uuid, 'team_id' => $team, 'provider' => 'cloudflare', 'token' => "secret-$uuid", ...$values])->id;
    $tunnel = $token('token-tunnel', $team, ['name' => 'Tunnel <b>', 'capabilities' => ['dns', 'tunnel']]);
    $token('token-dns', $team, ['name' => 'DNS', 'capabilities' => ['dns']]);
    $token('token-foreign', DB::table('servers')->where('name', 'Foreign')->value('team_id'), ['name' => 'Foreign', 'capabilities' => ['tunnel']]);
    if ($zone) {
        DB::table('dns_provider_zones')->insert(['uuid' => 'zone-tunnel', 'integration_token_id' => $tunnel, 'provider_zone_id' => 'cf-zone', 'name' => 'example.com', 'account_id' => 'acc', 'created_at' => now(), 'updated_at' => now()]);
    }

    return $tunnel;
}

/** Replies of Cloudflare: $change replaces a reply by its key, and null removes it. */
function tunnelReplies(array $change = []): array
{
    $ok = fn (mixed $result): array => ['body' => ['success' => true, 'result' => $result]];
    $tunnel = TUNNEL_API.'/accounts/acc/cfd_tunnel';

    return array_values(array_filter([...array_map(fn (array $reply): array => $reply + ['optional' => true], [
        'token' => ['match' => "GET $tunnel/tunnel-1/token", ...$ok('secret-of-tunnel')],
        'list' => ['match' => "GET $tunnel?", ...$ok([])],
        'create' => ['match' => "POST $tunnel", ...$ok(['id' => 'tunnel-1', 'token' => 'secret-of-tunnel'])],
        'configure' => ['match' => "PUT $tunnel/tunnel-1/configurations", ...$ok([])],
        'connections' => ['match' => "DELETE $tunnel/tunnel-1/connections", ...$ok(null)],
        'delete' => ['match' => "DELETE $tunnel/tunnel-1", ...$ok(null)],
        'records' => ['match' => 'GET '.TUNNEL_API.'/zones/cf-zone/dns_records?', ...$ok([])],
        'record' => ['match' => 'POST '.TUNNEL_API.'/zones/cf-zone/dns_records', ...$ok(['id' => 'record-1'])],
        'change' => ['match' => 'PUT '.TUNNEL_API.'/zones/cf-zone/dns_records', ...$ok(['id' => 'record-old'])],
        'patch' => ['match' => 'PATCH '.TUNNEL_API.'/zones/cf-zone/dns_records', ...$ok(['id' => 'record-old'])],
        'remove' => ['match' => 'DELETE '.TUNNEL_API.'/zones/cf-zone/dns_records', ...$ok(['id' => 'record-old'])],
        'zones' => ['match' => 'GET '.TUNNEL_API.'/zones?', 'body' => ['success' => true, 'result' => [TUNNEL_ZONE], 'result_info' => ['total_pages' => 1]]],
    ]), ...$change]));
}

function tunnelConflict(): array
{
    return ['records' => ['match' => 'GET '.TUNNEL_API.'/zones/cf-zone/dns_records?', 'body' => ['success' => true, 'result' => [
        ['id' => 'record-old', 'type' => 'A', 'name' => 'ssh.example.com', 'content' => '9.9.9.9', 'proxied' => false, 'ttl' => 1, 'comment' => null]]]]];
}

describe('server tunnel', function () {
    it('has the same page for each access', function (string $user, string $server, array $values = [], array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $server, $values, $settings) {
            serverOpsServer([], $values, $settings);
            tunnelTokens();
            $browser->login($user);
            $browser->visit("/server/$server/cloudflare-tunnel");
            $browser->get("/server/$server/cloudflare-tunnel?ui=svelte");
        });
    })->with([['owner', 'server-ten'], ['member', 'server-ten'], ['granted', 'server-ten'], ['guarded', 'server-ten'], ['root', 'server-ten'], ['owner', 'server-foreign'], ['owner', 'none'],
        ['owner', 'server-ten', ['ip' => 'host.docker.internal']], ['owner', 'server-ten', ['ip_previous' => '1.2.3.4', 'port' => 2222], ['is_cloudflare_tunnel' => true, 'cloudflare_tunnel_id' => 'x']],
        ['owner', 'server-ten', [], ['is_usable' => false]]]);

    it('refuses other users', function (string $user, string $server) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $server) {
            serverOpsServer();
            $browser->login($user);
            foreach (['manual', 'disable', 'update', 'automated', 'api', 'replace-dns', 'tokens'] as $action) {
                serverOpsPost($browser, "/server/$server/cloudflare-tunnel/$action", ['ssh_domain' => 'ssh.example.com', 'cloudflare_token' => 'x']);
            }
        });
    })->with([['member', 'server-ten'], ['granted', 'server-ten'], ['owner', 'none'], ['member', 'server-foreign']]);

    it('runs actions', function (string $action, array $form, array $values = [], array $settings = [], array $ssh = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($action, $form, $values, $settings, $ssh) {
            $uuid = serverOpsServer([], $values, $settings);
            $browser->random(['type_uuid'], false);
            $browser->login();
            $browser->outside($ssh);
            serverOpsPost($browser, "/server/$uuid/cloudflare-tunnel/$action", $form);
        });
    })->with(function () {
        $moved = ['server_metadata' => json_encode(['transfer' => ['status' => 'transferred']])];

        return ['manual' => ['manual', []], 'manual of a moved server' => ['manual', [], $moved],
            'disable' => ['disable', [], ['user' => 'ubuntu'], ['is_cloudflare_tunnel' => true]], 'disable with the previous address' => ['disable', [], ['ip_previous' => '10.9.8.7'], ['is_cloudflare_tunnel' => true]],
            'disable of a moved server' => ['disable', [], $moved], 'update' => ['update', [], ['user' => 'ubuntu'], [], [['match' => 'for dir in', 'stdout' => "/data/coolify/cloudflared\n"]]],
            'update without a configuration' => ['update', []], 'update of a moved server' => ['update', [], $moved, [], [['match' => 'for dir in', 'stdout' => '/tmp/cloudflared']]],
            'automated' => ['automated', ['cloudflare_token' => "it's: <x>", 'ssh_domain' => ' https://SSH.example.com/ '], ['user' => 'ubuntu']], 'automated of a moved server' => ['automated', ['cloudflare_token' => 'x', 'ssh_domain' => 'x'], $moved],
            'automated without values' => ['automated', []], 'automated with lists' => ['automated', ['cloudflare_token' => ['x'], 'ssh_domain' => 5]]];
    });

    it('is created with a token', function (array $form, array $replies = [], array $values = [], bool $zone = true, ?string $then = null, array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $replies, $values, $zone, $then, $settings) {
            $uuid = serverOpsServer([], $values, $settings);
            $token = tunnelTokens($zone);
            $browser->random(['type_uuid'], false);
            $browser->login();
            $browser->outside(http: tunnelReplies($replies));
            serverOpsPost($browser, "/server/$uuid/cloudflare-tunnel/api", array_map(fn ($value) => match ($value) {
                'tunnel' => $token, 'dns' => $token + 1, 'foreign' => $token + 2, default => $value
            }, $form));
            if ($then !== null) {
                $partial = ['X-Inertia' => 'true', 'X-Inertia-Partial-Component' => 'Server/CloudflareTunnel', 'X-Inertia-Partial-Data' => 'dnsConflict,tunnel'];
                $browser->get("/server/$uuid/cloudflare-tunnel", $partial);
                $then === 'visit' && $browser->visit("/server/$uuid/cloudflare-tunnel");
                $then === 'changed' && $browser->outside(http: tunnelReplies());
                serverOpsPost($browser, "/server/$uuid/cloudflare-tunnel/replace-dns");
                serverOpsPost($browser, "/server/$uuid/cloudflare-tunnel/replace-dns");
            }
        });
    })->with(function () {
        $form = ['cloudflare_integration_token_id' => 'tunnel', 'api_ssh_domain' => 'https://SSH.example.com/'];
        $tunnel = TUNNEL_API.'/accounts/acc/cfd_tunnel';
        $failed = fn (string $match, int $status = 200, array $body = ['success' => false, 'errors' => [['message' => 'No <b>']]]): array => compact('match', 'status', 'body');

        return ['new' => [$form], 'existing' => [$form, ['list' => ['match' => "GET $tunnel?", 'body' => ['success' => true, 'result' => [['id' => 'x', 'name' => 'other'], ['id' => 'tunnel-1', 'name' => 'coolify-server-ten']]]]], ['port' => 2222, 'user' => 'ubuntu']],
            'unknown zone' => [$form, [], [], false], 'no zone' => [$form, ['zones' => ['match' => 'GET '.TUNNEL_API.'/zones?', 'body' => ['success' => true, 'result' => []]]], [], false],
            'other hostname' => [['api_ssh_domain' => 'ssh.other.test'] + $form], 'zones fail' => [$form, ['zones' => $failed('GET '.TUNNEL_API.'/zones?', 500)], [], false],
            'forbidden' => [$form, ['list' => $failed("GET $tunnel?", 403)]], 'failed list' => [$form, ['list' => $failed("GET $tunnel?")]], 'failed without a reason' => [$form, ['create' => $failed("POST $tunnel", 500, [])]],
            'no tunnel token' => [$form, ['create' => ['match' => "POST $tunnel", 'body' => ['success' => true, 'result' => ['id' => 'tunnel-1']]]]],
            'failed configuration of a new tunnel' => [$form, ['configure' => $failed("PUT $tunnel/tunnel-1/configurations", 400)]],
            'failed record' => [$form, ['record' => $failed('POST '.TUNNEL_API.'/zones/cf-zone/dns_records', 400)]],
            'conflict replaced' => [$form, tunnelConflict(), [], true, 'replace'], 'conflict forgotten by a visit' => [$form, tunnelConflict(), [], true, 'visit'], 'conflict that changed' => [$form, tunnelConflict(), [], true, 'changed'],
            'moved server' => [$form, [], ['server_metadata' => json_encode(['transfer' => ['status' => 'transferred']])]], 'dns token' => [['cloudflare_integration_token_id' => 'dns'] + $form], 'foreign token' => [['cloudflare_integration_token_id' => 'foreign'] + $form],
            'nothing' => [[]], 'wrong values' => [['cloudflare_integration_token_id' => 'x', 'api_ssh_domain' => 'not a host']], 'lists' => [['cloudflare_integration_token_id' => ['x'], 'api_ssh_domain' => ['x']]]];
    });

    it('is deleted with its token', function (array $replies, bool $hasToken = true, bool $record = true, string $content = 'tunnel-1.cfargotunnel.com') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($replies, $hasToken, $record, $content) {
            $uuid = serverOpsServer();
            $token = tunnelTokens();
            DB::table('server_settings')->where('server_id', $server = DB::table('servers')->where('uuid', $uuid)->value('id'))
                ->update(['is_cloudflare_tunnel' => true, 'cloudflare_tunnel_id' => 'tunnel-1', 'cloudflare_tunnel_account_id' => 'acc', 'cloudflare_tunnel_integration_token_id' => $hasToken ? $token : null]);
            if ($record) {
                $id = DB::table('managed_dns_records')->insertGetId(['uuid' => 'managed', 'team_id' => DB::table('servers')->where('id', $server)->value('team_id'), 'integration_token_id' => $token,
                    'dns_provider_zone_id' => DB::table('dns_provider_zones')->value('id'), 'provider_record_id' => 'record-1', 'type' => 'CNAME', 'name' => 'ssh.example.com', 'content' => 'tunnel-1.cfargotunnel.com', 'owned' => true, 'created_at' => now(), 'updated_at' => now()]);
                DB::table('managed_dns_record_references')->insert(['managed_dns_record_id' => $id, 'resource_type' => 'App\Models\Server', 'resource_id' => $server, 'created_at' => now(), 'updated_at' => now()]);
            }
            $browser->login();
            $browser->outside(http: tunnelReplies($replies + ['one' => ['optional' => ! $record, 'match' => 'GET '.TUNNEL_API.'/zones/cf-zone/dns_records/record-1', 'body' => ['success' => true, 'result' => ['id' => 'record-1', 'type' => 'CNAME', 'name' => 'ssh.example.com', 'content' => $content, 'proxied' => true, 'ttl' => 1]]]]));
            serverOpsPost($browser, "/server/$uuid/cloudflare-tunnel/disable");
        });
    })->with(function () {
        $delete = 'DELETE '.TUNNEL_API.'/accounts/acc/cfd_tunnel/tunnel-1';

        return ['both' => [[]], 'no token' => [[], false], 'no record' => [[], true, false], 'changed record' => [[], true, true, 'other.example.com'],
            'gone' => [['delete' => ['match' => $delete, 'status' => 404]]], 'forbidden' => [['delete' => ['match' => $delete, 'status' => 403]]],
            'still connected' => [['delete' => ['match' => $delete, 'status' => 400]]]];
    });

    it('creates an integration token', function (array $form, string $user = 'owner', int $status = 200) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $user, $status) {
            $uuid = serverOpsServer();
            $browser->login($user);
            $browser->visit("/server/$uuid/cloudflare-tunnel");
            $browser->outside(http: tunnelReplies(['verify' => ['match' => 'GET '.TUNNEL_API.'/user/tokens/verify', 'status' => $status, 'body' => ['success' => true, 'result' => ['id' => 'x', 'status' => 'active']]]]));
            inertiaForm($browser, "/server/$uuid/cloudflare-tunnel/tokens", $form + ['teamId' => DB::table('teams')->where('name', 'Bakery')->value('id')], page: "/server/$uuid/cloudflare-tunnel");
        });
    })->with(function () {
        $form = ['provider' => 'cloudflare', 'name' => 'New', 'token' => 'cf-token', 'capabilities' => ['dns', 'tunnel']];

        return ['accepted' => [$form], 'refused by Cloudflare' => [$form, 'owner', 401], 'nothing' => [[]], 'another team' => [['teamId' => 999] + $form], 'member' => [$form, 'member']];
    });
});

/** What `cat config.json` prints on a server with logins. */
function registryConfig(): array
{
    return ['match' => 'config.json', 'stdout' => json_encode(['auths' => ['https://index.docker.io/v1/' => ['auth' => base64_encode('baker:pw')], 'ghcr.io' => ['auth' => base64_encode('octo:pw')], '123456789012.dkr.ecr.eu-west-1.amazonaws.com' => [],
        'europe-docker.pkg.dev' => ['auth' => base64_encode('_json_key:x')], 'x.azurecr.io' => ['auth' => '!']], 'credHelpers' => ['registry.example.com:5000' => 'helper']])];
}

describe('registry logins', function () {
    it('have the same pages for each access', function (string $user, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $path) {
            serverOpsServer();
            $browser->login($user);
            $browser->visit($path);
            $browser->get("$path?ui=svelte");
        });
    })->with(['owner', 'member', 'granted', 'guarded', 'root'])->with(['/registries', '/server/server-ten/registries', '/server/server-foreign/registries', '/server/none/registries']);

    it('refuse other users', function (string $user, string $server) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $server) {
            serverOpsServer();
            $browser->login($user);
            serverOpsPost($browser, "/servers/registries/$server", method: 'GET');
            foreach (['test', 'logout', 'login'] as $action) {
                serverOpsPost($browser, "/servers/registries/$server/$action", ['registry' => 'ghcr.io']);
            }
            serverOpsPost($browser, '/registries/login', ['selectedServers' => [$server], 'provider' => 'ghcr', 'username' => 'x', 'password' => 'x']);
        });
    })->with([['member', 'server-ten'], ['granted', 'server-ten'], ['owner', 'server-foreign'], ['member', 'server-foreign'], ['owner', 'none']]);

    it('are listed with the resources that use them', function (array $ssh, array $settings = [], array $values = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($ssh, $settings, $values) {
            $uuid = serverOpsServer([], $values, $settings);
            DB::table('applications')->where('uuid', 'app-shop')->update(['build_pack' => 'dockerimage', 'docker_registry_image_name' => 'ghcr.io/shop/web', 'docker_registry_image_tag' => '1']);
            $browser->login();
            $browser->outside($ssh);
            serverOpsPost($browser, "/servers/registries/$uuid", method: 'GET');
        });
    })->with(fn () => [[[registryConfig()]], [[registryConfig()], ['is_build_server' => true], ['user' => 'ubuntu']], [[]], [[['match' => 'config.json', 'stdout' => 'x']]], [[['match' => 'config.json', 'exit_code' => 255, 'stderr' => 'no <x>']]], [[registryConfig()], ['is_usable' => false]]]);

    it('are tested and removed', function (string $action, mixed $registry, array $ssh = [], array $settings = [], array $values = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($action, $registry, $ssh, $settings, $values) {
            $uuid = serverOpsServer([], $values, $settings);
            $browser->login();
            // A logout does not read the logins.
            $browser->outside([...$ssh, registryConfig() + ['optional' => $action === 'logout' || $settings !== []]]);
            serverOpsPost($browser, "/servers/registries/$uuid/$action", ['registry' => $registry]);
        });
    })->with(['test', 'logout'])->with([
        ['ghcr.io'], ['https://index.docker.io/v1/'], ['none.example.com'], ['$(id)'], [''], [['x']], [str_repeat('a', 256)], ['ghcr.io', [], ['is_usable' => false]], ['ghcr.io', [], [], ['user' => 'ubuntu']],
        ['ghcr.io', [['match' => '.docker" log', 'exit_code' => 1, 'stderr' => 'unauthorized: <b>']]], ['ghcr.io', [], [], ['server_metadata' => json_encode(['transfer' => ['status' => 'transferred']])]],
    ]);

    it('are created and changed', function (string $path, array $form, array $ssh = [], array $values = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($path, $form, $ssh, $values) {
            serverOpsServer([], $values);
            DB::table('servers')->where('name', 'node 2')->update(['uuid' => 'server-two']);
            $browser->login();
            $browser->outside($ssh);
            serverOpsPost($browser, $path, $form);
        });
    })->with(function () {
        $one = '/servers/registries/server-ten/login';
        $login = ['username' => 'octo', 'password' => "p'w \$x"];
        $failed = [['match' => '.docker" login', 'exit_code' => 1, 'stderr' => 'Error response from daemon: <b>denied</b>']];

        return ['docker hub' => [$one, ['provider' => 'dockerhub'] + $login], 'github' => [$one, ['provider' => 'ghcr', 'registry' => 'x'] + $login, [], ['user' => 'ubuntu']], 'other' => [$one, ['provider' => 'custom', 'registry' => 'https://Registry.example.com:5000/v2/'] + $login],
            'unknown provider' => [$one, ['provider' => 'x', 'registry' => 'registry.example.com'] + $login], 'google' => [$one, ['provider' => 'google', 'registry' => 'europe-west1-docker.pkg.dev'] + $login], 'wrong google' => [$one, ['provider' => 'google', 'registry' => 'example.com'] + $login],
            'wrong aws' => [$one, ['provider' => 'aws', 'registry' => 'ecr.aws'] + $login], 'azure' => [$one, ['provider' => 'azure', 'registry' => 'x.azurecr.io'] + $login], 'invalid host' => [$one, ['provider' => 'custom', 'registry' => 'a b;id'] + $login],
            'nothing' => [$one, []], 'spaces and lists' => [$one, ['provider' => 'ghcr', 'username' => 'a b', 'password' => ['x']]], 'failed' => [$one, ['provider' => 'ghcr'] + $login, $failed],
            'edit' => [$one, ['editRegistry' => 'https://index.docker.io/v1/', 'registry' => 'ghcr.io'] + $login], 'edit invalid' => [$one, ['editRegistry' => '$(id)'] + $login], 'failed edit' => [$one, ['editRegistry' => 'ghcr.io'] + $login, $failed],
            'several servers' => ['/registries/login', ['selectedServers' => ['server-ten', 'server-two', 'server-ten'], 'provider' => 'ghcr'] + $login], 'several servers that fail' => ['/registries/login', ['selectedServers' => ['server-ten', 'server-two'], 'provider' => 'ghcr'] + $login, $failed],
            'one of several fails' => ['/registries/login', ['selectedServers' => ['server-ten', 'server-two'], 'provider' => 'ghcr'] + $login, [['match' => '.docker" login', 'sequence' => [['exit_code' => 1, 'stderr' => 'no'], ['exit_code' => 0]]]]],
            'no server' => ['/registries/login', ['selectedServers' => []] + $login], 'wrong servers' => ['/registries/login', ['selectedServers' => 'x'] + $login], 'server list of lists' => ['/registries/login', ['selectedServers' => [['x']]] + $login], 'server of another team' => ['/registries/login', ['selectedServers' => ['server-ten', 'server-foreign'], 'provider' => 'ghcr'] + $login]];
    });
});
