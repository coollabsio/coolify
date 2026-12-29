<?php

use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

/** "Node 10" with terminal access, and the resources of the shop run on it. */
function terminalServer(array $server = [], array $settings = []): string
{
    $uuid = richWebServer($server, ['is_terminal_enabled' => true, ...$settings]);
    $id = DB::table('servers')->where('uuid', $uuid)->value('id');
    $destination = DB::table('standalone_dockers')->where('server_id', $id)->value('id')
        ?? DB::table('standalone_dockers')->insertGetId(['uuid' => 'docker-node-10', 'name' => 'node-10', 'network' => 'coolify', 'server_id' => $id, 'created_at' => '2026-01-01 00:00:00', 'updated_at' => '2026-01-01 00:00:00']);
    DB::table('applications')->where('uuid', 'app-shop')->update(['destination_id' => $destination, 'destination_type' => StandaloneDocker::class]);
    DB::table('standalone_postgresqls')->where('uuid', 'postgres-shop')->update(['destination_id' => $destination, 'destination_type' => StandaloneDocker::class, 'status' => 'running:healthy']);
    DB::table('services')->where('uuid', 'service-shop')->update(['server_id' => $id]);
    $service = Service::firstWhere('uuid', 'service-shop');
    foreach (['web' => 'running:healthy', 'worker' => 'exited'] as $name => $status) {
        DB::table('service_applications')->updateOrInsert(['service_id' => $service->id, 'name' => $name], ['uuid' => "part-$name", 'status' => $status]);
    }
    DB::table('service_databases')->updateOrInsert(['service_id' => $service->id, 'name' => 'cache'], ['uuid' => 'part-cache', 'status' => 'running (unhealthy)']);

    return $uuid;
}

function terminalJson(LaravelGoWebBrowser $browser, string $path, array $body = [], array $headers = []): ?object
{
    $reply = $browser->send('POST', $path, $body, ['Accept' => 'application/json', 'Content-Type' => 'application/json', 'X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP'] ?? ''), ...$headers]);

    return json_decode($reply->body);
}

/** The query has no order, so the addresses are compared sorted. */
function terminalAddresses(LaravelGoWebBrowser $browser): void
{
    terminalJson($browser, '/terminal/auth/ips');
    $last = array_key_last($browser->log);
    $browser->log[$last] = json_decode(json_encode($browser->log[$last]));
    if (isset($browser->log[$last]->body->ipAddresses)) {
        sort($browser->log[$last]->body->ipAddresses);
    }
}

/** Adds the value and the lifetime of a cache entry to the comparison. */
function terminalCache(LaravelGoWebBrowser $browser, string $key): ?array
{
    $store = Cache::store('redis')->getStore();
    $value = Cache::store('redis')->get($key);
    $browser->log[] = ['cached' => is_array($value) && isset($value['started_at']) ? ['started_at' => abs(time() - $value['started_at']) < 60] + $value : $value, 'lifetime' => round($store->connection()->ttl($store->getPrefix().$key), -1)];

    return $value;
}

/** Redeems a token, and adds the SSH command without its random delimiter to the comparison. */
function redeemTerminal(LaravelGoWebBrowser $browser, ?string $token): ?object
{
    $browser->random(['token', 'command', 'session_id']);
    $reply = terminalJson($browser, '/terminal/session', ['token' => $token]);
    if (isset($reply->command)) {
        expect(preg_match('/<< \\\\(\S+)\n/', $reply->command, $match))->toBe(1)->and(strlen($match[1]))->toBe(80)
            ->and(substr_count($reply->command, $match[1]))->toBe(2);
        $browser->log[] = ['ssh' => str_replace($match[1], 'EOF', $reply->command)];
        terminalCache($browser, "terminal-live-session:{$reply->session_id}");
    }

    return $reply;
}

const TERMINAL_PS = '{"ID":"a1","Names":"zeta","State":"running","Labels":""}'."\n".'{"ID":"b2","Names":"alpha","State":"exited","Labels":""}'."\n".'{"ID":"c3","Names":"beta-1","State":"running","Labels":"coolify.applicationId=1,coolify.pullRequestId=7"}';

/** Rules of a server with containers. A console container keeps its input open. */
function terminalReplies(bool $shell = true, bool $console = false, string $status = 'running'): array
{
    return optionalReplies([
        ['match' => 'docker ps', 'stdout' => TERMINAL_PS],
        ['match' => 'OpenStdin', 'stdout' => $console ? "true\n" : "false\n"],
        ['match' => 'docker exec', 'exit_code' => $shell ? 0 : 126],
        ['match' => 'docker inspect', 'stdout' => json_encode(['State' => ['Status' => $status]])],
    ]);
}

const TERMINAL_RESOURCES = [
    'application' => '/project/project-shop/environment/env-production/application/app-shop',
    'service' => '/project/project-shop/environment/env-production/service/service-shop',
    'database' => '/project/project-shop/environment/env-staging/database/postgres-shop',
];

describe('terminal pages', function () {
    it('have the same props and answers for each access', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $uuid = terminalServer();
            $browser->outside(ssh: terminalReplies());
            accountLogin($browser->random(['token']), $user);
            $browser->get('/terminal?ui=svelte');
            $browser->visit('/terminal');
            $browser->visit("/server/$uuid/terminal");
            $browser->visit('/server/'.webServerUuid('Foreign').'/terminal');
            foreach (TERMINAL_RESOURCES as $path) {
                $browser->visit("$path/terminal");
            }
            terminalJson($browser, '/terminal/targets');
            terminalJson($browser, '/terminal/auth');
            terminalAddresses($browser);
            foreach (['application' => 'app-shop', 'service' => 'service-shop', 'database' => 'postgres-shop', 'server' => $uuid] as $type => $id) {
                if ($type !== 'server') {
                    terminalJson($browser, "/terminal/$type/$id/containers");
                }
                terminalJson($browser, "/terminal/$type/$id/connect");
            }
            terminalJson($browser, '/terminal/connect', ['target' => $uuid]);
            terminalJson($browser, '/terminal/connect', ['target' => webServerUuid('Foreign')]);
        });
    })->with(['owner', 'guarded', 'member', 'granted', 'root', 'undecided']);

    it('refuse a guest and a request without a CSRF token', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $uuid = terminalServer();
            foreach (['/terminal/auth', '/terminal/auth/ips', '/terminal/session', '/terminal/session/check', '/terminal/connect', "/terminal/server/$uuid/connect"] as $path) {
                terminalJson($browser, $path, ['target' => $uuid]);
            }
            $browser->login();
            foreach (['/terminal/auth', '/terminal/session', '/terminal/connect', "/terminal/server/$uuid/connect"] as $path) {
                terminalJson($browser, $path, ['target' => $uuid], ['X-XSRF-TOKEN' => null]);
            }
        });
    });

    it('show the state of the server', function (array $server, array $settings, array $ssh = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($server, $settings, $ssh) {
            $uuid = terminalServer($server, $settings);
            $browser->outside(ssh: $ssh ?: terminalReplies());
            $browser->random(['token'])->login();
            $browser->visit('/terminal');
            $browser->visit("/server/$uuid/terminal");
            terminalJson($browser, '/terminal/targets');
            terminalAddresses($browser);
            terminalJson($browser, '/terminal/connect', ['target' => $uuid]);
            terminalJson($browser, '/terminal/connect', ['target' => "$uuid:zeta"]);
            terminalJson($browser, "/terminal/server/$uuid/connect");
            foreach (['application' => 'app-shop', 'service' => 'service-shop', 'database' => 'postgres-shop'] as $type => $id) {
                terminalJson($browser, "/terminal/$type/$id/containers");
            }
        });
    })->with([
        'without terminal access' => [[], ['is_terminal_enabled' => false]],
        'disabled' => [[], ['force_disabled' => true]],
        'unreachable' => [[], ['is_reachable' => false]],
        'transferred' => [['server_metadata' => '{"transfer":{"status":"transferred"}}'], []],
        'placeholder address' => [['ip' => '1.2.3.4'], []],
        'no answer' => [[], [], [['match' => 'docker', 'exit_code' => 1, 'stderr' => 'Cannot connect to <docker>']]],
        'broken list' => [[], [], [['match' => 'docker', 'stdout' => "{\"Names\":\"zeta\",\"State\":\"running\"}\nnot json"]]],
        'Swarm' => [[], ['is_swarm_manager' => true], [['match' => 'service ls', 'stdout' => '{"Replicas":"1/1"}'], ['match' => 'docker ps', 'stdout' => TERMINAL_PS], ['match' => 'docker', 'stdout' => 'false']]],
    ]);
});

describe('terminal sessions', function () {
    it('open a container in the same mode with the same command', function (string $sshUser, ?string $mode, bool $shell, bool $console, string $status) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($sshUser, $mode, $shell, $console, $status) {
            $uuid = terminalServer(['user' => $sshUser]);
            $browser->outside(ssh: terminalReplies($shell, $console, $status));
            $browser->random(['token'])->login();
            $reply = terminalJson($browser, '/terminal/connect', ['target' => "$uuid:zeta", 'mode' => $mode]);
            if ($reply->token !== null) {
                terminalCache($browser, "terminal-session:{$reply->token}");
                redeemTerminal($browser, $reply->token);
            }
        });
    })->with([
        'shell' => ['root', null, true, false, 'running'],
        'console by default' => ['root', null, true, true, 'running'],
        'console without a shell' => ['deploy', 'attach', false, true, 'running'],
        'shell of a console container' => ['deploy', 'shell', true, true, 'running'],
        'attach is not possible' => ['root', 'attach', true, false, 'running'],
        'no shell' => ['root', 'shell', false, false, 'running'],
        'stopped' => ['root', null, true, false, 'exited'],
    ]);

    it('open a container of a resource', function (string $type, string $id, ?string $target, bool $opens = false, array $change = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type, $id, $target, $opens, $change) {
            $uuid = terminalServer(settings: $change);
            $browser->outside(ssh: terminalReplies());
            $browser->random(['token'])->login();
            terminalJson($browser, "/terminal/$type/$id/containers");
            $reply = terminalJson($browser, "/terminal/$type/$id/connect", ['target' => $target === null ? null : str_replace('NODE', $uuid, $target)]);
            expect(isset($reply->token))->toBe($opens);
        });
    })->with([
        'application' => ['application', 'app-shop', 'NODE:zeta', true],
        'preview' => ['application', 'app-shop', 'NODE:beta-1', true],
        'stopped' => ['application', 'app-shop', 'NODE:alpha'],
        'no target' => ['application', 'app-shop', null],
        'command as name' => ['application', 'app-shop', 'NODE:zeta; id'],
        'other server' => ['application', 'app-shop', 'none:zeta'],
        'service' => ['service', 'service-shop', 'NODE:web-service-shop', true],
        'stopped part' => ['service', 'service-shop', 'NODE:worker-service-shop'],
        'database' => ['database', 'postgres-shop', 'NODE:postgres-shop', true],
        'unknown resource' => ['database', 'none', 'NODE:postgres-shop'],
        'wrong type' => ['service', 'app-shop', 'NODE:zeta'],
        'no terminal access' => ['database', 'postgres-shop', 'NODE:postgres-shop', false, ['is_terminal_enabled' => false]],
    ]);

    it('answer invalid input', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $uuid = terminalServer();
            $browser->outside(ssh: terminalReplies());
            $browser->login();
            foreach ([[], ['target' => ['a']], ['target' => str_repeat('a', 513)], ['target' => $uuid, 'mode' => 'root'], ['target' => "$uuid:-v"], ['target' => ':zeta'], ['target' => "$uuid:"]] as $form) {
                terminalJson($browser, '/terminal/connect', $form);
                terminalJson($browser, '/terminal/application/app-shop/connect', $form);
            }
            foreach ([[], ['token' => 'short', 'session_id' => 'short'], ['token' => str_repeat('a', 64), 'session_id' => str_repeat('a', 64)], ['token' => ['a'], 'session_id' => ['a']]] as $form) {
                terminalJson($browser, '/terminal/session', $form);
                terminalJson($browser, '/terminal/session/check', $form);
                terminalJson($browser, '/terminal/session/end', $form + ['reason' => 'exited']);
            }
        });
    });

    it('accept a token one time, only from its user and team, and only while the server allows it', function (string $case) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($case) {
            $uuid = terminalServer();
            $browser->outside(ssh: terminalReplies());
            $browser->random(['token'])->login();
            $token = terminalJson($browser, '/terminal/connect', ['target' => $uuid])->token;
            $id = Server::where('uuid', $uuid)->value('id');
            $key = "terminal-session:$token";
            $payload = Cache::store('redis')->get($key);
            $other = $browser;
            match ($case) {
                'used' => redeemTerminal($browser, $token),
                'other user' => accountLogin($other = new LaravelGoWebBrowser($lab, $browser->runtime), 'guarded'),
                'other team' => Cache::store('redis')->put($key, ['team_id' => $payload['team_id'] + 1] + $payload, 60),
                'text ids' => Cache::store('redis')->put($key, ['user_id' => (string) $payload['user_id']] + $payload, 60),
                'no container key' => Cache::store('redis')->put($key, Arr::except($payload, 'container'), 60),
                'bad container' => Cache::store('redis')->put($key, ['container' => 'a; id'] + $payload, 60),
                'locked' => Cache::store('redis')->lock("$key:lock", 60)->get(),
                'terminal off' => DB::table('server_settings')->where('server_id', $id)->update(['is_terminal_enabled' => false]),
                'disabled' => DB::table('server_settings')->where('server_id', $id)->update(['force_disabled' => true]),
                'transferred' => DB::table('servers')->where('id', $id)->update(['server_metadata' => '{"transfer":{"status":"transferred"}}']),
                'moved' => DB::table('servers')->where('id', $id)->update(['team_id' => DB::table('teams')->where('name', 'Garage')->value('id')]),
                'foreign key' => DB::table('private_keys')->where('id', DB::table('servers')->where('id', $id)->value('private_key_id'))->update(['team_id' => DB::table('teams')->where('name', 'Garage')->value('id')]),
                'demoted' => DB::table('team_user')->where('user_id', $payload['user_id'])->update(['role' => 'member']),
                'valid' => null,
            };
            redeemTerminal($other, $token);
            if ($other !== $browser) {
                array_push($browser->log, ...$other->log);
            }
            $browser->log[] = ['left' => Cache::store('redis')->has($key)];
        });
    })->with(['valid', 'used', 'other user', 'other team', 'text ids', 'no container key', 'bad container', 'locked', 'terminal off', 'disabled', 'transferred', 'moved', 'foreign key', 'demoted']);

    it('check and end a running session', function (string $case) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($case) {
            $uuid = terminalServer();
            $browser->outside(ssh: terminalReplies());
            $browser->random(['token'])->login();
            $session = redeemTerminal($browser, terminalJson($browser, '/terminal/connect', ['target' => $uuid])->token)->session_id;
            $id = Server::where('uuid', $uuid)->value('id');
            $live = Cache::store('redis')->get("terminal-live-session:$session");
            $form = ['session_id' => $session];
            $other = $browser;
            match ($case) {
                'other user' => accountLogin($other = new LaravelGoWebBrowser($lab, $browser->runtime), 'guarded'),
                'terminal off' => DB::table('server_settings')->where('server_id', $id)->update(['is_terminal_enabled' => false]),
                'disabled' => DB::table('server_settings')->where('server_id', $id)->update(['force_disabled' => true]),
                'moved' => DB::table('servers')->where('id', $id)->update(['team_id' => DB::table('teams')->where('name', 'Garage')->value('id')]),
                'demoted' => DB::table('team_user')->where('user_id', $live['user_id'])->update(['role' => 'member']),
                'left the team' => DB::table('team_user')->where(['user_id' => $live['user_id'], 'team_id' => $live['team_id']])->delete(),
                'team needs 2FA' => DB::table('teams')->where('id', $live['team_id'])->update(['is_two_factor_required' => true]),
                'password reset' => DB::table('users')->where('id', $live['user_id'])->update(['force_password_reset' => true]),
                'deleted server' => DB::table('servers')->where('id', $id)->update(['deleted_at' => '2026-01-01 00:00:00']),
                'active' => null,
            };
            terminalJson($other, '/terminal/session/check', $form);
            if ($other !== $browser) {
                array_push($browser->log, ...$other->log);
            }
            // The terminal server has no cookies.
            $server = new LaravelGoWebBrowser($lab, $browser->runtime);
            foreach (['none', 'exited', 'exited'] as $reason) {
                $server->send('POST', '/terminal/session/end', $form + ['reason' => $reason], ['Accept' => 'application/json', 'Content-Type' => 'application/json', 'User-Agent' => 'axios/1.7']);
            }
            array_push($browser->log, ...$server->log);
            terminalJson($browser, '/terminal/session/check', $form);
            DB::update("UPDATE audit_events SET metadata=jsonb_set(metadata::jsonb,'{duration_seconds}','0') WHERE (metadata->>'duration_seconds')::int<5");
        });
    })->with(['active', 'other user', 'terminal off', 'disabled', 'moved', 'demoted', 'left the team', 'team needs 2FA', 'password reset', 'deleted server']);
});
