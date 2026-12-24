<?php

use App\Models\PrivateKey;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

/** The localhost server of a self-hosted instance with a proxy. */
function settingsLocalhost(array $server = [], array $settings = []): void
{
    static $pair;
    $pair ??= PrivateKey::generateNewKeyPair('ed25519');
    $key = DB::table('private_keys')->insertGetId(['uuid' => 'localhost-key', 'name' => 'localhost', 'private_key' => encrypt($pair['private_key'], false), 'team_id' => 0, 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
    $template = DB::table('servers')->where('name', 'Node 10')->first();
    DB::table('servers')->insert([...(array) $template, 'id' => 0, 'uuid' => 'localhost', 'name' => 'localhost', 'ip' => 'host.docker.internal', 'team_id' => 0, 'private_key_id' => $key,
        'proxy' => json_encode(['type' => 'TRAEFIK', 'status' => 'running']), ...$server]);
    $row = (array) DB::table('server_settings')->where('server_id', $template->id)->first();
    DB::table('server_settings')->insert([...Arr::except($row, 'id'), 'server_id' => 0, 'is_reachable' => true, 'is_usable' => true, ...$settings]);
}

/** Sends a form as the Svelte pages do, as an Inertia visit with a JSON body. */
function inertiaForm(LaravelGoWebBrowser $browser, string $path, array $form = [], ?string $page = null, string $method = 'POST'): LaravelGoWebReply
{
    return $browser->send($method, $path, $form, [
        'X-Inertia' => 'true', 'X-Requested-With' => 'XMLHttpRequest', 'Content-Type' => 'application/json', 'Accept' => 'text/html, application/xhtml+xml',
        'X-Inertia-Version' => hash_file('xxh128', getenv('LARAVEL_GO_WEB_DIR').'/public/build/manifest.json'),
        'X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP'] ?? ''), 'Referer' => LaravelGoWebLab::ORIGIN.($page ?? $path).'?ui=svelte',
    ]);
}

/** @param array<string, mixed> $values */
function instanceSettingsRow(array $values): void
{
    $values === [] || DB::table('instance_settings')->where('id', 0)->update($values);
}

const GENERAL_FORM = ['fqdn' => null, 'is_dashboard_force_https_enabled' => true, 'instance_name' => null, 'public_ipv4' => null, 'public_ipv6' => null, 'instance_timezone' => 'UTC', 'dev_helper_version' => null];

const ADVANCED_FORM = [
    'is_registration_enabled' => true, 'disable_registration_when_oauth_enabled' => false, 'do_not_track' => false, 'is_dns_validation_enabled' => true, 'custom_dns_servers' => '1.1.1.1',
    'is_api_enabled' => false, 'allowed_ips' => null, 'trusted_proxies' => null, 'is_sponsorship_popup_enabled' => true, 'disable_two_step_confirmation' => false, 'is_passkey_enabled' => true,
    'is_mcp_server_enabled' => false, 'is_terminal_api_enabled' => false, 'webhook_allowed_internal_hosts' => '', 'webhook_allow_localhost' => false, 'domain_connect_private_key' => null,
    'avatar_storage' => 'local', 'image_cdn_url' => null, 'file_download_storage' => 'stream', 'upload_storage' => 'local',
    'server_validation_rate_limit_seconds' => '3600', 'server_validation_max_failures_per_ip' => '10', 'server_validation_max_failures_per_team' => '20',
];

const UPDATES_FORM = ['auto_update_frequency' => '0 0 * * *', 'update_check_frequency' => '0 * * * *', 'is_auto_update_enabled' => true, 'docker_registry_url' => 'docker.io', 'update_channel' => 'stable', 'update_custom_tag' => null];

describe('settings pages', function () {
    it('are only for instance admins', function (string $user, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $path) {
            settingsLocalhost();
            instanceSettingsRow(['auto_update_frequency' => 'daily']);
            if ($user !== 'guest') {
                $browser->login($user);
            }
            $browser->get("$path?ui=svelte");
            $browser->visit($path);
        });
    })->with(['root', 'owner', 'member', 'granted', 'guest'])->with(['/settings', '/settings/advanced', '/settings/updates']);

    it('refuse the actions of other users', function (string $user, string $path, array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $path, $form) {
            settingsLocalhost();
            if ($user !== 'guest') {
                $browser->login($user);
            }
            if ($user === 'root') {
                $browser->cookies['XSRF-TOKEN-HTTP'] = 'x';
            }
            inertiaForm($browser, $path, $form);
        });
    })->with(['owner', 'member', 'guest', 'root'])->with([
        ['/settings', GENERAL_FORM], ['/settings/detect-public-ips', []], ['/settings/advanced', ADVANCED_FORM], ['/settings/advanced/instant-save', ADVANCED_FORM],
        ['/settings/advanced/domain-connect-key/clear', []], ['/settings/advanced/custom-theme', ['code' => '#123,#456,#789,#abc']], ['/settings/updates', UPDATES_FORM],
        ['/settings/updates/instant-save', UPDATES_FORM], ['/settings/updates/check', []],
    ]);

    it('need the localhost server', function (string $path, array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($path, $form) {
            $browser->login('root');
            $browser->visit($path);
            inertiaForm($browser, $path, $form);
        });
    })->with([['/settings', GENERAL_FORM], ['/settings/updates', UPDATES_FORM]]);
});

describe('settings general', function () {
    it('saves', function (array $form, array $settings = [], array $ssh = [], array $server = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $settings, $ssh, $server) {
            settingsLocalhost($server);
            instanceSettingsRow(['custom_dns_servers' => '127.0.0.1', ...$settings]);
            DB::table('applications')->where('uuid', 'app-shop')->update(['fqdn' => 'https://shop.example.com:3000/,http://other.example.com']);
            DB::table('service_applications')->insert(['uuid' => 'part-blog', 'name' => 'web', 'service_id' => DB::table('services')->where('uuid', 'service-blog')->value('id'), 'fqdn' => 'https://blog.example.com/']);
            DB::table('server_settings')->where('server_id', DB::table('servers')->where('name', 'Node 10')->value('id'))->update(['sentinel_custom_url' => 'http://203.0.113.1:8000']);
            $browser->login('root');
            $browser->outside($ssh);
            inertiaForm($browser, '/settings', [...GENERAL_FORM, ...$form]);
        });
    })->with([
        'nothing' => [[]],
        'all fields' => [['fqdn' => ' https://panel.sslip.io:8443/path ', 'is_dashboard_force_https_enabled' => false, 'instance_name' => 'My <b>', 'public_ipv4' => '203.0.113.2', 'public_ipv6' => '2001:db8::2', 'instance_timezone' => 'Europe/Budapest', 'dev_helper_version' => '1.0.0-rc.1']],
        'new address for Sentinel' => [['public_ipv4' => '203.0.113.2'], ['public_ipv4' => '203.0.113.1']],
        'address removed' => [[], ['fqdn' => 'https://old.example.com']],
        'Caddy and another user' => [['fqdn' => 'http://panel.sslip.io'], [], [], ['user' => 'ubuntu', 'proxy' => '{"type":"CADDY","status":"running"}']],
        'no proxy' => [['fqdn' => 'http://panel.sslip.io'], [], [], ['proxy' => '{"type":"NONE"}']],
        'DNS refused' => [['fqdn' => 'https://panel.example.com'], ['public_ipv4' => '203.0.113.2']],
        'DNS refused for IPv6' => [['fqdn' => 'https://panel.example.com', 'public_ipv6' => '2001:db8::2'], ['public_ipv6' => '2001:db8::2']],
        'no DNS check' => [['fqdn' => 'https://panel.example.com'], ['is_dns_validation_enabled' => false]],
        'used by an application' => [['fqdn' => 'https://SHOP.example.com'], ['is_dns_validation_enabled' => false]],
        'used by an application with the port' => [['fqdn' => 'https://shop.example.com:9000/'], ['is_dns_validation_enabled' => false]],
        'used by a service' => [['fqdn' => 'https://blog.example.com'], ['is_dns_validation_enabled' => false]],
        'used and forced' => [['fqdn' => 'https://shop.example.com', 'forceSaveDomains' => true], ['is_dns_validation_enabled' => false]],
        'proxy fails' => [['fqdn' => 'https://panel.sslip.io', 'instance_name' => 'New'], [], [['match' => 'coolify.yaml', 'exit_code' => 1, 'stderr' => 'no <space> left']]],
        'wrong URL' => [['fqdn' => 'panel']], 'long URL' => [['fqdn' => 'https://'.str_repeat('a', 250).'.com']], 'wrong scheme' => [['fqdn' => 'ftp://panel.example.com']], 'list' => [['fqdn' => ['a']]],
        'wrong addresses' => [['public_ipv4' => '2001:db8::2', 'public_ipv6' => '203.0.113.2']], 'wrong switch' => [['is_dashboard_force_https_enabled' => 'maybe']], 'no switch' => [['is_dashboard_force_https_enabled' => null]],
        'wrong zone' => [['instance_timezone' => 'Mars/Olympus']], 'no zone' => [['instance_timezone' => null]], 'zone list' => [['instance_timezone' => ['UTC']]],
        'wrong helper' => [['dev_helper_version' => '-1']], 'long name' => [['instance_name' => str_repeat('é', 256)]], 'long helper' => [['dev_helper_version' => str_repeat('1', 129)]],
        'ports in the wrong order' => [['instance_name' => 'New'], ['public_port_min' => 9100, 'public_port_max' => 9000]], 'low port' => [['instance_name' => 'New'], ['public_port_min' => 80]],
    ]);

    it('names conflicts with resources that the user cannot see', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            settingsLocalhost();
            instanceSettingsRow(['is_dns_validation_enabled' => false]);
            DB::table('applications')->where('uuid', 'app-shop')->update(['fqdn' => 'https://shop.example.com', 'name' => 'Shop <i>']);
            DB::table('services')->where('uuid', 'service-blog')->update(['name' => 'Blog']);
            DB::table('service_applications')->insert(['uuid' => 'part-blog', 'name' => 'web', 'service_id' => DB::table('services')->where('uuid', 'service-blog')->value('id'), 'fqdn' => 'https://shop.example.com/,']);
            DB::table('team_user')->insert(['team_id' => DB::table('teams')->where('name', 'Bakery')->value('id'), 'user_id' => 0, 'role' => 'member', 'access' => json_encode([['scope' => 'resource', 'uuid' => 'app-shop', 'levels' => ['read']]])]);
            $browser->login('root');
            $browser->visit('/settings');
            inertiaForm($browser, '/settings', [...GENERAL_FORM, 'fqdn' => 'https://shop.example.com']);
        });
    });

    it('detects the public addresses', function (string $four, string $six) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($four, $six) {
            settingsLocalhost();
            $curl = "{$lab->world->directory}/curl";
            file_put_contents($curl, "#!/bin/sh\n[ \"\$2 \$3 \$4\" = '--max-time 10 https://ifconfig.io' ] || exit 1\ncase \$1 in -4s) echo '$four';; -6s) echo '$six';; esac\n");
            chmod($curl, 0700);
            try {
                $browser->login('root');
                inertiaForm($browser, '/settings/detect-public-ips', page: '/settings');
            } finally {
                unlink($curl);
            }
        });
    })->with(['both' => ['203.0.113.9', '2001:db8::9'], 'IPv4' => ['203.0.113.9', ''], 'swapped' => ['2001:db8::9', '203.0.113.9'], 'none' => ['', 'error']]);
});

describe('settings advanced', function () {
    it('saves', function (string $path, array $form, array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($path, $form, $settings) {
            instanceSettingsRow($settings);
            $browser->login('root');
            inertiaForm($browser, $path, [...ADVANCED_FORM, ...$form], '/settings/advanced');
        });
    })->with(['/settings/advanced', '/settings/advanced/instant-save'])->with([
        'nothing' => [[]],
        'switches' => [['is_registration_enabled' => false, 'disable_registration_when_oauth_enabled' => '1', 'do_not_track' => 1, 'is_dns_validation_enabled' => '0', 'is_api_enabled' => true, 'is_sponsorship_popup_enabled' => false,
            'disable_two_step_confirmation' => true, 'is_passkey_enabled' => false, 'is_mcp_server_enabled' => true, 'is_terminal_api_enabled' => true, 'webhook_allow_localhost' => true]],
        'lists' => [['custom_dns_servers' => ' 8.8.8.8, 2001:DB8::1 ,8.8.8.8,', 'allowed_ips' => '10.0.0.0/8, 10.1.2.3 ,2001:db8::/32, 2001:db8::5,192.0.2.1,', 'trusted_proxies' => "Traefik., 10.0.0.0/8\n172.16.0.1,traefik",
            'webhook_allowed_internal_hosts' => "Internal.Example.com.\n10.0.0.0/8, 192.168.1.1,,10.0.0.0/8", 'image_cdn_url' => 'https://cdn.example.com/images//']],
        'saved hosts' => [['webhook_allowed_internal_hosts' => 'b.example.com'], ['webhook_allowed_internal_hosts' => '["a.example.com"]']],
        'all addresses' => [['allowed_ips' => '10.0.0.1, 0.0.0.0', 'trusted_proxies' => '']],
        'typed key' => [['domain_connect_private_key' => 'key']],
        'wrong DNS servers' => [['custom_dns_servers' => '8.8.8.8, dns.example.com,1.1.1']],
        'wrong addresses' => [['allowed_ips' => '10.0.0.0/33, abc, 1.1.1.1/a, 10.0.0.0/8/8, 2001:db8::/129']],
        'only commas' => [['allowed_ips' => ' , ,']],
        'network in two parts' => [['allowed_ips' => '0.0.0.0/0, 10.0.0.1']],
        'wrong proxies' => [['trusted_proxies' => '0.0.0.0/0, my_proxy, 2001:db8::1, http://proxy, -a']], 'long proxies' => [['trusted_proxies' => str_repeat('a', 2001)]],
        'wrong hosts' => [['webhook_allowed_internal_hosts' => 'http://a, 10.0.0.0/0, a..b, 10.0.0.0/x']],
        'wrong CDN' => [['image_cdn_url' => 'cdn']],
        'wrong limits' => [['server_validation_rate_limit_seconds' => '5', 'server_validation_max_failures_per_ip' => 'x', 'server_validation_max_failures_per_team' => null]],
        'limit list' => [['server_validation_rate_limit_seconds' => ['5']]],
        'missing switch' => [['is_api_enabled' => null]], 'wrong switch' => [['is_api_enabled' => 'maybe']], 'text list' => [['allowed_ips' => ['a']]], 'no storage' => [['avatar_storage' => null]],
    ]);

    it('changes storages', function (string $path, array $form, array $http = [], array $storage = [], array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($path, $form, $http, $storage, $settings) {
            $encrypt = fn (string $text): string => $lab->encrypter()->encryptString($text);
            foreach ([7 => ['Backups <b>', 0, true], 8 => ['Broken', 0, false], 9 => ['Foreign', DB::table('teams')->where('name', 'Bakery')->value('id'), true]] as $id => [$name, $team, $usable]) {
                DB::table('s3_storages')->insert(['id' => $id, 'uuid' => "storage-$id", 'name' => $name, 'type' => 's3', 'region' => 'eu-1', 'key' => $encrypt('AKID'), 'secret' => $encrypt('secret'), 'bucket' => "bucket-$id",
                    'endpoint' => 'http://93.184.216.34:9000', 'is_usable' => $usable, 'team_id' => $team, ...($id === 7 ? $storage : [])]);
            }
            instanceSettingsRow(['fqdn' => 'https://panel.example.com', ...$settings]);
            $browser->login('root');
            $browser->outside(http: $http);
            inertiaForm($browser, $path, [...ADVANCED_FORM, 'is_api_enabled' => true, ...$form], '/settings/advanced');
        });
    })->with(['/settings/advanced', '/settings/advanced/instant-save'])->with(function () {
        $private = ['match' => 'list-type=2', 'status' => 403, 'body' => '<Error><Code>AccessDenied</Code><Message>Access Denied</Message></Error>'];
        $rules = '<?xml version="1.0" encoding="UTF-8"?><LifecycleConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Rule><ID>keep</ID><Filter><Prefix>a/</Prefix></Filter><Status>Enabled</Status><Expiration><Days>30</Days></Expiration></Rule><Rule><ID>coolify-file-downloads</ID><Filter><Prefix>old</Prefix></Filter><Status>Disabled</Status></Rule></LifecycleConfiguration>';
        $noRules = ['match' => 'GET http://93.184.216.34:9000/bucket-7?lifecycle', 'status' => 404, 'body' => '<Error><Code>NoSuchLifecycleConfiguration</Code><Message>None</Message></Error>'];
        $noCors = ['match' => 'GET http://93.184.216.34:9000/bucket-7?cors', 'status' => 404, 'body' => '<Error><Code>NoSuchCORSConfiguration</Code><Message>None</Message></Error>'];
        $put = ['match' => 'PUT http://93.184.216.34:9000/bucket-7', 'status' => 200, 'body' => ''];

        return [
            'avatars' => [['avatar_storage' => 's3:7']],
            'avatars of a broken storage' => [['avatar_storage' => 's3:8']], 'avatars of another team' => [['avatar_storage' => 's3:9']], 'avatars without a type' => [['avatar_storage' => '7']],
            'downloads' => [['file_download_storage' => 's3:7'], [$private, ['match' => 'GET http://93.184.216.34:9000/bucket-7?lifecycle', 'status' => 200, 'body' => $rules], $put]],
            'downloads without rules' => [['file_download_storage' => 's3:7'], [$private, $noRules, $put]],
            'downloads refused rules' => [['file_download_storage' => 's3:7'], [$private, $noRules, [...$put, 'status' => 501, 'body' => '<Error><Code>NotImplemented</Code><Message>No <rules></Message></Error>']]],
            'downloads in a public bucket' => [['file_download_storage' => 's3:7'], [['match' => 'list-type=2', 'status' => 200, 'body' => '<ListBucketResult></ListBucketResult>']]],
            'downloads in an internal storage' => [['file_download_storage' => 's3:7'], [], ['uuid' => 'minio', 'endpoint' => 'http://coolify-minio:9000']],
            'downloads unknown' => [['file_download_storage' => 's3:70'], [], [], ['file_download_s3_storage_id' => 7]],
            'downloads unchanged' => [['file_download_storage' => 's3:7x'], [], [], ['file_download_s3_storage_id' => 7]],
            'uploads' => [['upload_storage' => 's3:7'], [$private, $noCors, $noRules, $put]],
            'uploads with rules' => [['upload_storage' => 's3:7'], [$private, ['match' => 'GET http://93.184.216.34:9000/bucket-7?cors', 'status' => 200, 'body' => '<CORSConfiguration><CORSRule><AllowedOrigin>https://panel.example.com</AllowedOrigin><AllowedMethod>PUT</AllowedMethod><AllowedHeader>*</AllowedHeader></CORSRule><CORSRule><AllowedOrigin>https://a.example.com</AllowedOrigin><AllowedMethod>GET</AllowedMethod><MaxAgeSeconds>5</MaxAgeSeconds></CORSRule></CORSConfiguration>'], $noRules, $put]],
            'uploads with problems' => [['upload_storage' => 's3:7'], [$private, $noCors, $noRules, [...$put, 'status' => 403, 'body' => '<Error><Code>AccessDenied</Code><Message>No</Message></Error>']]],
            'uploads refused' => [['upload_storage' => 's3:8'], [], [], ['upload_s3_storage_id' => 7]],
        ];
    });

    it('clears no key on a self-hosted instance', function (array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form) {
            $browser->login('root');
            inertiaForm($browser, '/settings/advanced/domain-connect-key/clear', $form, '/settings/advanced');
        });
    })->with([[[]], [[...ADVANCED_FORM, 'allowed_ips' => 'x', 'domain_connect_private_key' => 'key']]]);

    it('saves the theme', function (mixed $code) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($code) {
            instanceSettingsRow(['custom_theme' => '#111111,#222222,#333333,#444444']);
            $browser->login('root');
            inertiaForm($browser, '/settings/advanced/custom-theme', ['code' => $code], '/settings/advanced');
            $browser->visit('/settings/advanced');
        });
    })->with(['short' => ['#ABC, 123 #456789,def'], 'none' => [null], 'empty' => ['  '], 'three' => ['#123,#456,#789'], 'word' => ['red,#123,#456,#789'], 'list' => [['#123']], 'number' => [1], 'long' => [str_repeat('#123 ', 60)]]);
});

describe('settings updates', function () {
    $versions = fn (string $stable, string $nightly = '4.9.0-nightly.1'): array => ['stable' => ['coolify' => ['version' => $stable], 'helper' => ['version' => '1.0.20'], 'sentinel' => ['version' => '1.0.0']],
        'preview' => ['coolify' => ['version' => $stable]], 'nightly' => ['coolify' => ['version' => $nightly], 'helper' => ['version' => '1.0.21']]];

    it('saves', function (string $path, array $form, array $settings = [], array $ssh = [], array $server = []) use ($versions) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($path, $form, $settings, $ssh, $server, $versions) {
            settingsLocalhost($server);
            instanceSettingsRow(['auto_update_frequency' => '0 0 * * *', 'fqdn' => 'https://panel.example.com', ...$settings]);
            $browser->random(['auto_update_frequency'], false);
            $browser->login('root');
            $browser->outside($ssh, [['match' => 'versions.json', 'body' => $versions('4.8.0'), 'optional' => true]]);
            inertiaForm($browser, $path, [...UPDATES_FORM, ...$form], '/settings/updates');
        });
    })->with(['/settings/updates', '/settings/updates/instant-save'])->with([
        'nothing' => [[]],
        'names' => [['auto_update_frequency' => 'daily', 'update_check_frequency' => '@hourly', 'docker_registry_url' => 'ghcr.io', 'is_auto_update_enabled' => false]],
        'other user' => [['docker_registry_url' => 'ghcr.io'], [], [], ['user' => 'ubuntu']],
        'less stable channel' => [['update_channel' => 'nightly']],
        'more stable channel' => [['update_channel' => 'stable'], ['update_channel' => 'nightly']],
        'more stable channel again' => [['update_channel' => 'stable'], ['update_channel' => 'preview', 'previous_update_channel' => 'nightly']],
        'custom image' => [['update_channel' => 'custom', 'update_custom_tag' => 'pr-1']],
        'custom image without a tag' => [['update_channel' => 'custom', 'update_custom_tag' => '']],
        'wrong tag' => [['update_custom_tag' => '-a b']], 'long tag' => [['update_custom_tag' => str_repeat('a', 129)]],
        'wrong choices' => [['update_channel' => 'beta', 'docker_registry_url' => 'quay.io']], 'no fields' => [array_fill_keys(array_keys(UPDATES_FORM), null)],
        'wrong schedule' => [['auto_update_frequency' => 'often']], 'no schedule' => [['auto_update_frequency' => '']], 'no schedule while off' => [['auto_update_frequency' => '', 'is_auto_update_enabled' => false], ['is_auto_update_enabled' => false]],
        'wrong check' => [['update_check_frequency' => 'often', 'is_auto_update_enabled' => false]],
        'registry fails' => [['docker_registry_url' => 'ghcr.io', 'update_channel' => 'nightly'], [], [['match' => 'REGISTRY_URL', 'exit_code' => 1, 'stderr' => 'denied']]],
        'proxy fails' => [['docker_registry_url' => 'ghcr.io'], [], [['match' => 'coolify.yaml', 'exit_code' => 1, 'stderr' => 'denied']]],
    ]);

    it('checks for updates', function (array $http, array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($http, $settings) {
            settingsLocalhost();
            instanceSettingsRow($settings);
            $browser->login('root');
            $browser->outside(http: $http);
            inertiaForm($browser, '/settings/updates/check', page: '/settings/updates');
        });
    })->with([
        'newer' => [[['match' => 'versions.json', 'body' => $versions('4.8.0')]]], 'same' => [[['match' => 'versions.json', 'body' => $versions('4.7.13')]], ['new_version_available' => true]],
        'custom image' => [[['match' => 'versions.json', 'body' => $versions('4.8.0')]], ['update_channel' => 'custom', 'update_custom_tag' => 'pr-1']],
        'unavailable' => [[['match' => 'versions.json', 'status' => 500]]], 'refused' => [[['match' => 'versions.json', 'error' => 'connect']]], 'no JSON' => [[['match' => 'versions.json', 'body' => 'x']]],
    ]);
});

const EMAIL_FORM = [
    'emailProvider' => 'smtp', 'smtpServerName' => 'Main', 'smtpFromAddress' => 'from@example.com', 'smtpFromName' => 'Coolify', 'smtpHost' => 'mail.example.com', 'smtpPort' => '2525',
    'smtpEncryption' => 'none', 'smtpUsername' => null, 'smtpTimeout' => '5', 'smtpEhloDomain' => null, 'notificationFromAddress' => null, 'notificationFromName' => null,
    'resendFromAddress' => null, 'resendFromName' => null,
];

/** Email settings with secrets and two saved servers. */
function emailRow(array $values = []): array
{
    $server = ['id' => 'server-1', 'name' => 'Second <b>', 'smtp_from_address' => 'two@example.com', 'smtp_from_name' => 'Two', 'smtp_host' => 'two.example.com', 'smtp_port' => 465,
        'smtp_encryption' => 'tls', 'smtp_username' => 'two', 'smtp_password' => 'pass-two', 'smtp_timeout' => 10, 'smtp_ehlo_domain' => 'two.example.com'];

    return [
        'smtp_enabled' => true, 'smtp_from_address' => Crypt::encryptString('one@example.com'), 'smtp_from_name' => Crypt::encryptString('One'), 'smtp_host' => Crypt::encryptString('one.example.com'),
        'smtp_port' => 587, 'smtp_encryption' => 'starttls', 'smtp_username' => Crypt::encryptString('one'), 'smtp_password' => Crypt::encryptString('pass-one'), 'smtp_timeout' => 30,
        'smtp_servers' => Crypt::encryptString(json_encode([$server, [...$server, 'id' => 'server-2', 'name' => 'Third']])), ...$values,
    ];
}

describe('settings email', function () {
    it('shows the settings', function (string $user, array $row) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $row) {
            instanceSettingsRow($row);
            $browser->login($user);
            $browser->visit('/settings/email');
        });
    })->with([
        ['root', fn () => []], ['root', fn () => emailRow()], ['root', fn () => emailRow(['resend_enabled' => true, 'resend_api_key' => Crypt::encryptString('re_key'), 'smtp_server_name' => 'First'])],
        ['owner', fn () => []], ['member', fn () => []],
    ]);

    it('saves', function (array $form, bool $saved = false) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $saved) {
            instanceSettingsRow($saved ? emailRow() : []);
            $browser->login('root');
            inertiaForm($browser, '/settings/email', [...EMAIL_FORM, ...$form]);
        });
    })->with([
        'SMTP' => [[]], 'saved password is kept' => [['smtpUsername' => 'one'], true], 'password removed' => [['smtpUsername' => 'one', 'smtpPassword' => ''], true],
        'new password' => [['smtpUsername' => 'one', 'smtpPassword' => 'new'], true], 'new server' => [['isNewSmtpServer' => true, 'smtpUsername' => 'x', 'smtpPassword' => 'y'], true],
        'new server without password' => [['isNewSmtpServer' => true, 'smtpUsername' => 'x'], true], 'first server as a new one' => [['isNewSmtpServer' => true]],
        'Resend' => [['emailProvider' => 'resend', 'resendApiKey' => 're_1', 'resendFromAddress' => 'r@example.com', 'resendFromName' => 'R']],
        'Resend is not complete' => [['emailProvider' => 'resend']], 'Resend selected' => [['emailProvider' => 'resend', 'select' => true]], 'none' => [['emailProvider' => 'none'], true],
        'unknown provider' => [['emailProvider' => 'x', 'smtpPort' => '99999', 'smtpEncryption' => 'x', 'smtpTimeout' => 'x', 'smtpFromAddress' => 'x'], true],
        'empty SMTP' => [array_fill_keys(['smtpFromAddress', 'smtpFromName', 'smtpHost', 'smtpPort', 'smtpEncryption'], null)],
        'preset without login' => [['smtpHost' => ' SMTP.Gmail.com ']], 'wrong types' => [['smtpPort' => ['x'], 'smtpFromName' => ['x'], 'smtpTimeout' => 5, 'smtpUsername' => true]],
        'wrong EHLO domain' => [['smtpEhloDomain' => 'a b', 'notificationFromName' => str_repeat('x', 256), 'notificationFromAddress' => 'x']], 'port of zero' => [['smtpPort' => '0']],
        'long name' => [['smtpServerName' => str_repeat('x', 256)]],
    ]);

    it('changes the server', function (string $action, array $form = [], bool $saved = true) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($action, $form, $saved) {
            instanceSettingsRow($saved ? emailRow() : []);
            $browser->login('root');
            inertiaForm($browser, "/settings/email/smtp-server/$action", $form, page: '/settings/email');
        });
    })->with([
        ['switch', ['id' => 'server-2']], ['switch', ['id' => 'active']], ['switch', ['id' => 'other']], ['switch', ['id' => 'server-1'], false], ['switch', ['id' => 5]],
        ['add', ['name' => 'New', 'template' => 'gmail']], ['add', ['name' => 'New']], ['add', []], ['add', ['name' => 'New', 'template' => 'x']], ['add', ['name' => str_repeat('x', 256)]],
        ['rename', ['name' => 'Renamed']], ['rename', []], ['rename', ['name' => ['x']]], ['delete'], ['delete', [], false],
    ]);

    it('refuses other users', function (string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($path) {
            $browser->login('owner');
            inertiaForm($browser, "/settings/email$path", EMAIL_FORM, page: '/settings/email');
        });
    })->with(['', '/test', '/smtp-server/switch', '/smtp-server/add', '/smtp-server/rename', '/smtp-server/delete']);

    it('sends a test email', function (array $form, array $http = [], array $row = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $http, $row) {
            instanceSettingsRow(['smtp_enabled' => false, 'resend_enabled' => true, 'resend_api_key' => Crypt::encryptString('re_key'), ...$row]);
            $browser->login('root');
            $browser->outside(http: $http);
            foreach ([1, 2] as $try) {
                inertiaForm($browser, '/settings/email/test', [...EMAIL_FORM, 'emailProvider' => 'resend', 'resendFromAddress' => 'r@example.com', 'resendFromName' => 'R', 'testEmailAddress' => 'to@example.com', ...$form], page: '/settings/email');
            }
        });
    })->with([
        'sent' => [[], [['match' => 'resend.com', 'body' => ['id' => '1']]]],
        'notification sender' => [['testUsesNotificationSender' => true, 'notificationFromAddress' => 'n@example.com', 'notificationFromName' => 'N'], [['match' => 'resend.com', 'body' => ['id' => '1']]]],
        'notification sender is missing' => [['testUsesNotificationSender' => true]], 'no address' => [['testEmailAddress' => null]], 'wrong address' => [['testEmailAddress' => 'x']],
        'no sender' => [['resendFromAddress' => null]],
        'invalid key' => [[], [['match' => 'resend.com', 'status' => 401, 'body' => ['statusCode' => 401, 'name' => 'validation_error', 'message' => 'API key is invalid']]]],
        'no server' => [[], [], fn () => ['resend_enabled' => false, 'smtp_enabled' => true, 'smtp_host' => Crypt::encryptString('127.0.0.1'), 'smtp_port' => 1, 'smtp_encryption' => 'none']],
        'no provider' => [[], [], ['resend_enabled' => false]],
    ]);
});

describe('settings oauth', function () {
    it('shows the providers', function (string $user, string $path, array $rows = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $path, $rows) {
            oauthRows($rows);
            $browser->login($user);
            $browser->visit($path);
        });
    })->with([
        ['root', '/settings/oauth'], ['root', '/settings/oauth/github'], ['root', '/settings/oauth/none'], ['owner', '/settings/oauth'], ['member', '/settings/oauth/github'],
        ['root', '/settings/oauth', ['github' => ['enabled' => true, 'client_id' => 'id', 'scopes' => 'a b', 'custom_label' => 'Hub'], 'oidc' => ['require_email_verified' => false, 'clock_skew_seconds' => 0]]],
    ]);

    it('saves', function (array $form, array $rows = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $rows) {
            oauthRows($rows);
            $browser->login('root');
            inertiaForm($browser, '/settings/oauth', $form, page: '/settings/oauth'.(isset($form['selectedProvider']) ? '/github' : ''));
        });
    })->with([
        'one' => [['selectedProvider' => 'github', 'oauth_settings_map' => ['github' => ['client_id' => 'new', 'client_secret' => 'secret', 'redirect_uri' => ' https://a.example.com/auth/github/callback/ ', 'clock_skew_seconds' => '5']]]],
        'one is not complete' => [['selectedProvider' => 'azure', 'oauth_settings_map' => ['azure' => ['enabled' => true, 'client_id' => 'new', 'client_secret' => 'secret']]]],
        'one without openid' => [['selectedProvider' => 'oidc', 'oauth_settings_map' => ['oidc' => ['enabled' => true, 'client_id' => 'new', 'client_secret' => 'secret', 'base_url' => 'https://id.example.com', 'scopes' => 'email, profile']]]],
        'one on' => [['selectedProvider' => 'oidc', 'oauth_settings_map' => ['oidc' => ['enabled' => true, 'client_id' => 'new', 'client_secret' => 'secret', 'base_url' => 'https://id.example.com', 'scopes' => 'email,openid']]]],
        'one invalid' => [['selectedProvider' => 'github', 'oauth_settings_map' => ['github' => ['enabled' => null, 'client_id' => ['x'], 'redirect_uri' => 'https://a.example.com/x', 'base_url' => 'x', 'clock_skew_seconds' => 601, 'use_pkce' => 'x', 'scopes' => str_repeat('x', 1001)]]]],
        'unknown one' => [['selectedProvider' => 'none', 'disable_registration_when_oauth_enabled' => false]],
        'all' => [['disable_registration_when_oauth_enabled' => true, 'oauth_settings_map' => ['github' => ['enabled' => true, 'client_id' => 'a', 'client_secret' => 'b'], 'google' => ['enabled' => true], 'oidc' => ['enabled' => true, 'client_id' => 'a', 'client_secret' => 'b', 'base_url' => 'https://x.example.com', 'scopes' => 'x']]]],
        'all invalid' => [['disable_registration_when_oauth_enabled' => 'x']], 'all without the policy' => [[]],
    ]);

    it('turns a provider on and off', function (string $provider, array $form = [], array $rows = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($provider, $form, $rows) {
            oauthRows($rows);
            $browser->login('root');
            inertiaForm($browser, "/settings/oauth/$provider/toggle", $form, page: '/settings/oauth');
        });
    })->with([
        ['github'], ['none'], ['github', ['oauth_settings_map' => ['github' => ['client_id' => 'a', 'client_secret' => 'b']]]], ['github', [], ['github' => ['enabled' => true]]],
        ['github', ['oauth_settings_map' => ['github' => ['redirect_uri' => 'https://a.example.com/x', 'base_url' => 'x']]]],
        ['oidc', ['selectedProvider' => 'oidc', 'oauth_settings_map' => ['oidc' => ['client_id' => 'a', 'client_secret' => 'b', 'base_url' => 'https://x.example.com', 'scopes' => 'x']]]],
    ]);

    it('changes the registration policy', function (string $user, mixed $value) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $value) {
            oauthRows([]);
            $browser->login($user);
            inertiaForm($browser, '/settings/oauth/registration', ['disable_registration_when_oauth_enabled' => $value], page: '/settings/oauth');
            inertiaForm($browser, '/settings/oauth/github/toggle', page: '/settings/oauth');
            inertiaForm($browser, '/settings/oauth', ['selectedProvider' => 'github'], page: '/settings/oauth');
        });
    })->with([['root', true], ['root', 'x'], ['root', null], ['owner', true]]);
});

/** @param array<string, array<string, mixed>> $rows */
function oauthRows(array $rows): void
{
    DB::table('oauth_settings')->delete();
    foreach (['azure', 'github', 'google', 'oidc', 'gitlab', 'authentik'] as $i => $provider) {
        DB::table('oauth_settings')->insert(['id' => $i + 1, 'provider' => $provider, ...$rows[$provider] ?? []]);
    }
}
