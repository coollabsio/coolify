<?php

use App\Models\Server;
use Illuminate\Support\Facades\DB;

/** One action of the onboarding with the progress that the browser has in the address. */
function boarding(LaravelGoWebBrowser $browser, string $action, array $state = [], array $form = []): LaravelGoWebReply
{
    return $browser->post("/onboarding/$action", ['state' => $state, ...$form], ['X-Inertia' => 'true', 'X-Requested-With' => 'XMLHttpRequest', 'Accept' => 'text/html, application/xhtml+xml',
        'X-Inertia-Version' => hash_file('xxh128', getenv('LARAVEL_GO_WEB_DIR').'/public/build/manifest.json'), 'Content-Type' => 'application/json', 'Referer' => LaravelGoWebLab::ORIGIN.'/onboarding?ui=svelte']);
}

function boardingId(string $table, string $name): int
{
    return DB::table($table)->where('name', $name)->value('id');
}

/** An unchecked server, keys and provider tokens of two teams. */
function boardingShop(LaravelGoWebBrowser $browser, string $user = 'owner'): void
{
    richWebServer(['server_metadata' => null], ['is_reachable' => false, 'is_usable' => false]);
    DB::table('private_keys')->insert(['uuid' => 'garage-key', 'name' => 'Garage', 'private_key' => encrypt(webServerKey('rsa')['private_key'], false), 'team_id' => DB::table('teams')->where('name', 'Garage')->value('id'), 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
    foreach (['hetzner' => 'Bakery', 'vultr' => 'Bakery', 'digitalocean' => 'Garage'] as $provider => $team) {
        DB::table('cloud_provider_tokens')->insert(['uuid' => "token-$provider", 'name' => "Token <$provider>", 'description' => $provider === 'vultr' ? 'Main' : null, 'token' => encrypt('t', false),
            'team_id' => DB::table('teams')->where('name', $team)->value('id'), 'provider' => $provider, 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
    }
    $browser->random(['privateKeyName', 'remoteServerName'], false);
    $browser->login($user);
}

/** The server that runs Coolify, with a key of its own team. */
function boardingLocalhost(): void
{
    DB::table('private_keys')->where('name', 'Servers')->update(['team_id' => 0]);
    Server::factory()->create(['id' => 0, 'uuid' => 'server-localhost', 'name' => 'localhost', 'ip' => 'host.docker.internal', 'user' => 'root', 'team_id' => 0, 'private_key_id' => boardingId('private_keys', 'Servers')]);
}

const BOARDING_READY = [['match' => 'command -v', 'stdout' => '/usr/bin/x'], ['match' => 'docker version|head -2', 'stdout' => '28.1.0']];

describe('account onboarding', function () {
    it('shows each step', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            boardingShop($browser, $user);
            $browser->get('/onboarding?ui=svelte');
            [$server, $foreign, $key, $other] = [boardingId('servers', 'Node 10'), boardingId('servers', 'Foreign'), boardingId('private_keys', 'Servers'), boardingId('private_keys', 'Garage')];
            $project = boardingId('projects', 'blog');
            foreach (['', 'step=explanation', 'step=select-server-type', 'step=none&selectedServerType=remote', "step=create-server&selectedServerType=remote&selectedExistingPrivateKey=$key",
                "step=create-server&selectedServerType=remote&selectedExistingPrivateKey=$other", "step=validate-server&selectedServerType=remote&selectedExistingServer=$server",
                "step=validate-server&selectedServerType=remote&selectedExistingServer=$foreign", 'step=validate-server&selectedServerType=localhost&selectedExistingServer=0',
                "step=create-project&selectedProject=$project", "step=create-resource&selectedProject=$project", 'step=create-resource&selectedProject='.boardingId('projects', 'Cars'),
                'step[]=a&selectedProject=x&selectedExistingServer=007&selectedExistingPrivateKey=%201%20', 'selectedProject=-1&selectedExistingServer=99999999999999999999&privateKeyType=own&selectedServerType=a%26b%20c'] as $query) {
                $browser->visit("/onboarding?$query");
            }
        });
    })->with(['owner', 'member', 'granted', 'root', 'new']);

    it('needs a user', function (string $method, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($method, $path) {
            $browser->get('/login?ui=svelte');
            $method === 'GET' ? $browser->get($path) : $browser->post($path);
        });
    })->with([['GET', '/onboarding?ui=svelte'], ['POST', '/onboarding/skip'], ['POST', '/onboarding/server/x/validation-step'], ['GET', '/onboarding/server/x/activity/1']]);

    it('makes a key pair', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $browser->random(['name', 'private', 'public'], false);
            boardingShop($browser);
            $browser->visit('/onboarding?step=create-private-key&selectedServerType=remote&privateKeyType=create');
        });
    });

    it('goes on', function (string $action, array $state = [], array $form = [], string $user = 'owner', bool $localhost = false) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($action, $state, $form, $user, $localhost) {
            boardingShop($browser, $user);
            if ($localhost) {
                boardingLocalhost();
                $browser->outside(ssh: optionalReplies(BOARDING_READY));
            }
            $ids = fn (array $values): array => array_map(fn (mixed $value): mixed => is_string($value) && str_contains($value, ':') && ! str_contains($value, '::') ? boardingId(...explode(':', $value)) : $value, $values);
            boarding($browser, $action, $ids($state), $ids($form));
            $browser->visit('/onboarding');
        });
    })->with([
        'explanation' => ['explanation', ['step' => 'explanation']],
        'skip' => ['skip'],
        'skip a new team' => ['skip', [], [], 'new'],
        'skip as member' => ['skip', [], [], 'member'],
        'skip as member with grants' => ['skip', [], [], 'granted'],
        'unknown action' => ['nothing'],
        'localhost without a server' => ['server-type', [], ['type' => 'localhost']],
        'localhost of another team' => ['server-type', [], ['type' => 'localhost'], 'owner', true],
        'localhost' => ['server-type', [], ['type' => 'localhost'], 'root', true],
        'remote' => ['server-type', ['step' => 'select-server-type'], ['type' => 'remote']],
        'remote without a key' => ['server-type', [], ['type' => 'remote'], 'new'],
        'another type' => ['server-type', ['selectedServerType' => 'remote'], ['type' => 'x']],
        'no type' => ['server-type', ['selectedServerType' => 'remote']],
        'existing key' => ['existing-private-key', ['step' => 'private-key', 'selectedServerType' => 'remote'], ['privateKeyId' => 'private_keys:Servers']],
        'no key' => ['existing-private-key', ['step' => 'private-key', 'selectedServerType' => 'remote']],
        'key of another team' => ['existing-private-key', ['selectedServerType' => 'remote'], ['privateKeyId' => 'private_keys:Garage']],
        'own key' => ['private-key-type', ['selectedServerType' => 'remote', 'selectedExistingPrivateKey' => 'private_keys:Servers'], ['type' => 'x']],
        'existing project' => ['existing-project', ['step' => 'create-project'], ['projectId' => 'projects:blog']],
        'foreign project' => ['existing-project', ['step' => 'create-project'], ['projectId' => 'projects:Cars']],
        'no project' => ['existing-project', ['step' => 'create-project'], ['projectId' => '']],
        'new resource' => ['new-resource', ['selectedServerType' => 'remote', 'selectedExistingServer' => 'servers:Node 10', 'selectedProject' => 'projects:blog']],
        'new resource of a foreign project' => ['new-resource', ['selectedServerType' => 'remote', 'selectedExistingServer' => 'servers:Node 10', 'selectedProject' => 'projects:Cars']],
        'new resource without a project' => ['new-resource', ['selectedServerType' => 'remote', 'selectedExistingServer' => 'servers:Node 10']],
        'new resource on a foreign server' => ['new-resource', ['selectedServerType' => 'remote', 'selectedExistingServer' => 'servers:Foreign', 'selectedProject' => 'projects:blog']],
        'new resource without an environment' => ['new-resource', ['selectedServerType' => 'remote', 'selectedExistingServer' => 'servers:Node 10', 'selectedProject' => 'projects:Archive']],
    ]);

    it('makes a project', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $browser->random(['uuid', 'project_uuid', 'resource_uuid'], false);
            boardingShop($browser, $user);
            boarding($browser, 'project', ['step' => 'create-project']);
        });
    })->with(['owner', 'new', 'member']);

    it('saves a key', function (array $form, string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $user) {
            $browser->random(['uuid', 'resource_uuid'], false);
            boardingShop($browser, $user);
            $state = ['step' => 'create-private-key', 'selectedServerType' => 'remote', 'privateKeyType' => 'create'];
            $form['privateKey'] = match ($form['privateKey'] ?? '') {
                'new' => webServerKey('new')['private_key'],
                'used' => webServerKey('ed25519')['private_key'],
                default => $form['privateKey'] ?? null,
            };
            boarding($browser, 'private-key', $state, $form);
        });
    })->with([
        'new' => [['privateKeyName' => 'Mine', 'privateKeyDescription' => 'For <servers>', 'privateKey' => 'new']],
        'used' => [['privateKeyName' => 'Mine', 'privateKey' => 'used']],
        'not a key' => [['privateKeyName' => 'Mine', 'privateKey' => 'text']],
        'nothing' => [[]],
        'wrong types' => [['privateKeyName' => ['a'], 'privateKeyDescription' => 3, 'privateKey' => 'new']],
        'long' => [['privateKeyName' => str_repeat('ä', 256), 'privateKeyDescription' => str_repeat('a', 256), 'privateKey' => 'new']],
        'member' => [['privateKeyName' => 'Mine', 'privateKey' => 'new'], 'member'],
    ]);

    it('saves a server', function (array $form, string $key = 'Servers', string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $key, $user) {
            $browser->random(['uuid', 'resource_uuid', 'sentinel_token'], false);
            boardingShop($browser, $user);
            boarding($browser, 'server', ['step' => 'create-server', 'selectedServerType' => 'remote', 'selectedExistingPrivateKey' => $key === '' ? null : boardingId('private_keys', $key)],
                $form + ['remoteServerName' => 'web', 'remoteServerHost' => '192.0.2.10', 'remoteServerPort' => '22', 'remoteServerUser' => 'root']);
        });
    })->with([
        'server' => [['remoteServerDescription' => 'Main']],
        'other user and port' => [['remoteServerUser' => 'deploy', 'remoteServerPort' => 2222, 'remoteServerDescription' => ['x'], 'remoteServerHost' => 'Node.Example.com']],
        'used' => [['remoteServerHost' => '10.0.0.10']],
        'nothing' => [['remoteServerName' => '', 'remoteServerHost' => '', 'remoteServerPort' => '', 'remoteServerUser' => '']],
        'bad values' => [['remoteServerName' => 3, 'remoteServerHost' => 'a b', 'remoteServerPort' => 70000, 'remoteServerUser' => 'a;b']],
        'foreign key' => [[], 'Garage'],
        'no key' => [[], ''],
        'member' => [[], 'Servers', 'member'],
    ]);

    it('checks the server', function (array $ssh, array $form = [], array $server = [], string $action = 'validate', string $name = 'Node 10', bool $reachable = false, string $user = 'owner') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($ssh, $form, $server, $action, $name, $reachable, $user) {
            boardingShop($browser, $user);
            DB::table('servers')->where('name', 'Node 10')->update(['user' => 'root', ...$server]);
            DB::table('server_settings')->where('server_id', boardingId('servers', 'Node 10'))->update(['is_reachable' => $reachable]);
            $browser->outside(ssh: $ssh);
            boarding($browser, $action, ['step' => 'validate-server', 'selectedServerType' => 'remote', 'selectedExistingServer' => boardingId('servers', $name)], $form);
        });
    })->with([
        'valid' => [BOARDING_READY],
        'non-root' => [BOARDING_READY, [], ['user' => 'deploy']],
        'without a proxy yet' => [BOARDING_READY, [], ['proxy' => '{"unknown_host_status":404}']],
        'again without a proxy yet' => [BOARDING_READY, ['remoteServerPort' => '2222', 'remoteServerUser' => 'root'], ['proxy' => '{"unknown_host_status":404}'], 'check-again'],
        'unreachable' => [[['match' => 'ls /', 'stderr' => 'Permission <denied>', 'exit_code' => 255]], ['attempts' => 7]],
        'installs' => [[['match' => 'command -v', 'exit_code' => 1], ['match' => 'os-release', 'stdout' => "ID=ubuntu\n"]], ['attempts' => '1']],
        'installed too often' => [[['match' => 'command -v', 'exit_code' => 1], ['match' => 'os-release', 'stdout' => "ID=ubuntu\n"]], ['attempts' => 3]],
        'unknown system' => [[['match' => 'command -v', 'exit_code' => 1], ['match' => 'os-release', 'stdout' => "ID=beos\n"]]],
        'old Docker' => [[['match' => 'command -v', 'stdout' => 'x'], ['match' => 'docker version|head -2', 'stdout' => '20.10.0']]],
        'no Docker' => [[['match' => 'command -v', 'stdout' => 'x'], ['match' => 'docker version|head -2', 'stdout' => '']]],
        'Docker fails' => [[['match' => 'command -v', 'stdout' => 'x'], ['match' => 'docker version|head -2', 'stderr' => 'denied', 'exit_code' => 1]]],
        'foreign server' => [[], [], [], 'validate', 'Foreign'],
        'member' => [[], [], [], 'validate', 'Node 10', false, 'member'],
        'installed' => [BOARDING_READY, ['attempts' => 1], [], 'prerequisites-installed', 'Node 10', true],
        'installed but never reached' => [BOARDING_READY, [], [], 'prerequisites-installed'],
        'again' => [BOARDING_READY, ['remoteServerPort' => '2222', 'remoteServerUser' => 'deploy'], [], 'check-again'],
        'again with bad values' => [BOARDING_READY, ['remoteServerPort' => 'x', 'remoteServerUser' => 'a b', 'attempts' => 2], [], 'check-again'],
        'again for a foreign server' => [[], ['remoteServerPort' => 22, 'remoteServerUser' => 'root'], [], 'check-again', 'Foreign'],
    ]);

    it('checks at most a few times', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            boardingShop($browser);
            $browser->outside(ssh: [['match' => 'ls /', 'stderr' => 'no', 'exit_code' => 255]]);
            for ($i = 0; $i < 12; $i++) {
                boarding($browser, 'validate', ['step' => 'validate-server', 'selectedServerType' => 'remote', 'selectedExistingServer' => boardingId('servers', 'Node 10')]);
            }
            foreach ($browser->log as &$reply) {
                $reply = json_decode(preg_replace('/in \d+ seconds?/', 'in a while', json_encode($reply)));
            }
        });
    });

    it('validates in the dialog', function (string $user, string $name) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $name) {
            boardingShop($browser, $user);
            DB::table('servers')->where('name', 'Foreign')->update(['proxy' => '{"redirect_enabled":true}']);
            $browser->outside(ssh: BOARDING_READY);
            serverJson($browser, '/onboarding/server/'.webServerUuid($name).'/validation-step', ['step' => 'connection']);
            $browser->get('/onboarding/server/'.webServerUuid($name).'/activity/1', ['Accept' => 'application/json']);
        });
    })->with([['owner', 'Node 10'], ['owner', 'Foreign'], ['member', 'Node 10'], ['granted', 'Node 10']]);
});
