<?php

use App\Models\PrivateKey;
use App\Models\Server;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

/** Makes "Node 10" a server with every state that the server menu and the status show. */
function richWebServer(array $server = [], array $settings = [], array $proxy = []): string
{
    $row = DB::table('servers')->where('name', 'Node 10');
    $id = $row->value('id');
    $team = $row->value('team_id');
    $key = DB::table('private_keys')->where('uuid', 'server-key')->value('id')
        ?? DB::table('private_keys')->insertGetId(['uuid' => 'server-key', 'name' => 'Servers', 'private_key' => encrypt(webServerKey('ed25519')['private_key'], false), 'team_id' => $team, 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
    DB::table('servers')->update(['sentinel_updated_at' => '2026-01-01 00:00:00']);
    DB::table('servers')->where('id', $id)->update([
        'private_key_id' => $key,
        // One port, because the checks of several ports run at the same time.
        'proxy' => json_encode(['type' => 'TRAEFIK', 'status' => 'running', 'last_saved_proxy_configuration' => "services:\n  traefik:\n    container_name: coolify-proxy\n    image: 'traefik:v3.8'\n    ports:\n      - '80:80'\n", 'last_saved_settings' => 'a', 'last_applied_settings' => 'b', 'redirect_enabled' => true, ...$proxy]),
        'ip' => '10.0.0.10', 'detected_traefik_version' => 'v3.1.0', 'traefik_outdated_info' => json_encode(['current' => '3.1.0', 'type' => 'patch_update']),
        'sentinel_updated_at' => '2026-01-01 00:00:00', ...$server,
    ]);
    DB::table('server_settings')->where('server_id', $id)->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false, ...$settings]);

    return $row->value('uuid');
}

/** The time that is left until Sentinel is out of sync changes between the runs. */
function roundSentinelExpiry(LaravelGoWebBrowser $browser): void
{
    foreach ($browser->log as &$reply) {
        $reply = json_decode(preg_replace(['/("sentinelExpiresInMilliseconds":\d+)\d{6}/', '/("sentinelExpiresInMilliseconds":)(?:89|90)000\b/'], ['${1}000000', '${1}90000'], json_encode($reply)));
    }
}

/**
 * Removes the control commands of the shared connection and the scans of the host key. PHP runs them before a login
 * with a new key, because it saves the key first. Go runs them after the login, when the new key is saved.
 */
function withoutConnectionControl(LaravelGoWebLab $lab): void
{
    $file = "{$lab->world->directory}/ssh.jsonl";
    $kept = array_filter(is_file($file) ? file($file) : [], fn (string $line): bool => preg_match('#"-O"|known_hosts/scan_#', $line) !== 1);
    file_put_contents($file, implode('', $kept));
}

function webServerUuid(string $name): string
{
    return DB::table('servers')->where('name', $name)->value('uuid');
}

const WEB_SERVER_PAGES = ['swarm', 'advanced', 'private-key', 'cloud-provider-token', 'log-drains', 'metrics', 'resources'];

describe('server pages', function () {
    it('show the list for each access', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            richWebServer(settings: ['patch_checked_at' => '2026-01-01 00:00:00', 'patch_check_result' => json_encode(['total_updates' => 3, 'security_updates' => 1, 'reboot_required' => true]), 'is_metrics_enabled' => true]);
            DB::table('server_settings')->where('server_id', Server::where('name', 'node 2')->value('id'))->update(['patch_checked_at' => now()->subDays(3)->startOfDay(), 'patch_check_error' => 'no apt', 'patch_check_result' => '{"total_updates":4}']);
            DB::table('server_settings')->where('server_id', Server::where('name', 'Internal')->value('id'))->update(['patch_checked_at' => '2025-01-01 00:00:00', 'force_disabled' => true]);
            $browser->login($user);
            $browser->get('/servers?ui=svelte');
            $browser->visit('/servers?view=grid');
            foreach (['Node 10', 'Foreign'] as $name) {
                $browser->visit('/servers/address/'.webServerUuid($name), ['Accept' => 'application/json']);
                $browser->get('/servers/layout/'.webServerUuid($name).'/status', ['Accept' => 'application/json']);
            }
        });
    })->with(['root', 'owner', 'member', 'granted']);

    it('have the same props for each access', function (string $user, string $page) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $page) {
            $uuid = richWebServer(['hetzner_server_id' => 42]);
            $browser->login($user);
            $browser->get("/server/$uuid/$page?ui=svelte");
            $browser->visit("/server/$uuid/$page");
            $browser->visit('/server/'.webServerUuid('Foreign')."/$page");
            $browser->visit("/server/none/$page");
            $browser->visit("/server/none/$page", ['Accept' => 'application/json']);
        });
    })->with(['owner', 'member', 'granted', 'root'])->with(WEB_SERVER_PAGES);

    it('show the frame of each kind of server', function (array $server, array $settings, array $proxy, ?Closure $change = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($server, $settings, $proxy, $change) {
            $uuid = richWebServer($server, $settings, $proxy);
            $change?->call($lab, $uuid);
            $browser->login();
            $browser->visit("/server/$uuid/metrics");
            $browser->visit('/servers');
            roundSentinelExpiry($browser);
        });
    })->with([
        'unreachable' => [[], ['is_reachable' => false], []],
        'placeholder address' => [['ip' => '1.2.3.4'], [], []],
        'build server' => [[], ['server_role' => 'build'], []],
        'build server with Sentinel' => [[], ['server_role' => 'build', 'is_build_server_sentinel_enabled' => true], []],
        'old build server' => [[], ['server_role' => null, 'is_build_server' => true], []],
        'Swarm manager' => [[], ['is_swarm_manager' => true], []],
        'Swarm worker' => [[], ['is_swarm_worker' => true], []],
        'disabled' => [[], ['force_disabled' => true], []],
        'transferred' => [['server_metadata' => '{"transfer":{"status":"transferred"}}'], [], []],
        'localhost' => [['ip' => 'host.docker.internal'], [], []],
        'Vultr' => [['vultr_instance_id' => 'abc', 'traefik_outdated_info' => null], [], []],
        'waiting for Sentinel' => [['sentinel_waiting_since' => '2026-01-01 00:00:00'], [], []],
        'Sentinel in sync' => [['sentinel_updated_at' => '2036-01-01 00:00:00'], ['sentinel_push_interval_seconds' => 600], ['status' => 'exited']],
        'host key pending' => [[], ['ssh_host_key_pending' => 'ssh-ed25519 AAAA'], ['type' => 'CADDY', 'last_saved_proxy_configuration' => 'caddy.key_type=p256']],
        'Caddy' => [[], [], ['type' => 'CADDY', 'last_saved_proxy_configuration' => 'services:', 'last_applied_settings' => 'a', 'certificates_restart_required' => true]],
        'Traefik with P-384' => [[], [], ['last_saved_proxy_configuration' => '--certificatesresolvers.letsencrypt.acme.keytype=EC384', 'last_applied_settings' => null]],
        'Traefik without a key type' => [[], [], ['last_saved_proxy_configuration' => '--certificatesresolvers.letsencrypt.acme=1']],
        'no proxy' => [[], [], ['type' => 'NONE', 'status' => null]],
        'dashboard' => [['ip' => '2001:db8::1'], [], [], fn (string $uuid) => Cache::store('redis')->forever('server:'.Server::where('uuid', $uuid)->value('id').':traefik:dashboard_available', true)],
        'weak key' => [[], [], [], function (string $uuid) {
            static $text;
            $text ?? openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048, 'private_key_type' => OPENSSL_KEYTYPE_RSA]), $text);
            DB::table('private_keys')->where('id', Server::where('uuid', $uuid)->value('private_key_id'))->update(['private_key' => encrypt($text, false)]);
        }],
        'Swarm in the team' => [[], [], [], fn (string $uuid) => DB::table('server_settings')->where('server_id', Server::where('name', 'node 2')->value('id'))->update(['is_swarm_worker' => true])],
        'star' => [[], [], [], fn (string $uuid) => DB::table('stars')->insert(['user_id' => 1, 'starrable_type' => Server::class, 'starrable_id' => Server::where('uuid', $uuid)->value('id'), 'position' => 0])],
    ]);

    it('list the resources of a server', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $uuid = terminalServer();
            $app = DB::table('applications')->where('uuid', 'app-shop');
            $app->update(['status' => 'exited:unhealthy', 'container_present' => true, 'restart_limit_reached' => true, 'restart_count' => 3, 'max_restart_count' => 10, 'fqdn' => 'https://shop.example.com']);
            DB::table('additional_destinations')->insert(['application_id' => $app->value('id'), 'server_id' => Server::where('name', 'node 2')->value('id'), 'standalone_docker_id' => 1, 'status' => 'running:healthy', 'created_at' => now(), 'updated_at' => now()]);
            DB::table('standalone_postgresqls')->where('uuid', 'postgres-shop')->update(['status' => 'running:unhealthy']);
            $browser->login($user);
            $browser->visit("/server/$uuid/resources");
            $browser->visit('/server/'.webServerUuid('node 2').'/resources?view=grid');
            $browser->setCookie('coolify_'.DB::table('users')->where('email', 'like', "$user@%")->value('id').'_server_resources_view', 'canvas');
            $browser->visit("/server/$uuid/resources");
        });
    })->with(['owner', 'member', 'granted']);

    it('show keys, tokens and log drains', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $uuid = richWebServer(['digitalocean_droplet_id' => 7], [
                'logdrain_type' => 'axiom',
                'logdrain_config' => encrypt(json_encode(['axiom' => ['api_key' => 'secret', 'dataset_name' => 'logs'], 'newrelic' => ['license_key' => 'nr', 'base_uri' => ''], 'custom' => ['config' => 'x']]), false),
            ]);
            $server = Server::where('uuid', $uuid)->sole();
            foreach (['ed25519', 'rsa'] as $i => $type) {
                static $pairs = [];
                $pair = $pairs[$type] ??= PrivateKey::generateNewKeyPair($type);
                DB::table('private_keys')->insert(['uuid' => "key-$i", 'name' => "Key $i", 'private_key' => encrypt($pair['private_key'], false), 'team_id' => $server->team_id, 'is_git_related' => $i === 1, 'created_at' => now(), 'updated_at' => now()]);
            }
            foreach (['digitalocean', 'digitalocean', 'hetzner'] as $i => $provider) {
                $id = DB::table('cloud_provider_tokens')->insertGetId(['uuid' => "token-$i", 'name' => "Token $i", 'token' => encrypt('t', false), 'team_id' => $server->team_id, 'provider' => $provider, 'description' => $i === 0 ? 'First' : null, 'created_at' => '2026-02-01', 'updated_at' => '2026-02-01']);
                if ($i === 0) {
                    DB::table('servers')->where('id', $server->id)->update(['cloud_provider_token_id' => $id]);
                }
            }
            $browser->login($user);
            foreach (['private-key', 'cloud-provider-token', 'log-drains'] as $page) {
                $browser->visit("/server/$uuid/$page");
            }
        });
    })->with(['owner', 'member']);
});
