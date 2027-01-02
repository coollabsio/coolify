<?php

use Illuminate\Support\Facades\DB;

/** "Node 10" with a running Traefik. */
function serverOpsServer(array $proxy = [], array $server = [], array $settings = []): string
{
    serverOpsKey();
    $id = DB::table('servers')->where('name', 'Node 10')->value('id');
    $file = serverOpsCompose('traefik', 'traefik:v3.1');
    DB::table('servers')->where('id', $id)->update([
        'ip' => '10.0.0.10', 'uuid' => 'server-ten', 'proxy' => json_encode(['type' => 'TRAEFIK', 'status' => 'running', 'last_saved_settings' => md5(base64_encode($file)),
            'last_applied_settings' => md5(base64_encode($file)), 'last_saved_proxy_configuration' => $file, 'redirect_enabled' => true, ...$proxy]), ...$server,
    ]);
    DB::table('server_settings')->where('server_id', $id)->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false, 'server_timezone' => 'Europe/Budapest', ...$settings]);
    DB::table('servers')->where('name', 'Foreign')->update(['uuid' => 'server-foreign']);
    // Both runtimes answer with the time until a push of Sentinel is too old.
    DB::table('servers')->update(['sentinel_updated_at' => '2026-01-01 00:00:00']);
    // PHP reads some lists without an ORDER BY. The rows on the disk are in the order of the IDs again.
    DB::statement('CLUSTER servers USING servers_pkey');

    return 'server-ten';
}

function serverOpsCompose(string $service, string $image, string $more = ''): string
{
    return "name: coolify-proxy\nservices:\n  $service:\n    container_name: coolify-proxy\n    image: '$image'\n    ports:\n      - '80:80'\n$more";
}

/** A certificate of acme.json. */
function serverOpsCertificate(string $domain, string $curve = 'prime256v1', array $sans = []): array
{
    static $made = [];
    $made["$domain $curve"] ??= (function () use ($domain, $curve) {
        $key = openssl_pkey_new($curve === 'rsa' ? ['private_key_type' => OPENSSL_KEYTYPE_RSA, 'private_key_bits' => 2048] : ['private_key_type' => OPENSSL_KEYTYPE_EC, 'curve_name' => $curve]);
        openssl_x509_export(openssl_csr_sign(openssl_csr_new(['commonName' => $domain], $key), null, $key, 90), $pem);

        return base64_encode($pem);
    })();

    return ['domain' => array_filter(['main' => $domain, 'sans' => $sans]), 'certificate' => $made["$domain $curve"], 'key' => 'c2VjcmV0', 'Store' => 'default'];
}

describe('proxy pages', function () {
    it('have the same props for each access', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            $uuid = serverOpsServer();
            $browser->login($user);
            foreach (['proxy', 'proxy/certificates', 'proxy/dynamic', 'proxy/logs'] as $page) {
                $browser->get("/server/$uuid/$page?ui=svelte");
                $browser->visit("/server/$uuid/$page");
                $browser->visit("/server/server-foreign/$page");
                $browser->visit("/server/none/$page");
            }
            serverOpsPost($browser, "/server/$uuid/proxy/configuration");
            serverOpsPost($browser, '/server/server-foreign/proxy/configuration');
        });
    })->with(['root', 'owner', 'member', 'granted']);

    it('show each kind of proxy', function (array $proxy, array $server = [], array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($proxy, $server, $settings) {
            $uuid = serverOpsServer($proxy, $server, $settings);
            $id = DB::table('servers')->where('uuid', $uuid)->value('id');
            foreach (['ui', 'api', 'system', 'other'] as $i => $source) {
                DB::table('proxy_configuration_versions')->insert(['uuid' => "version-$i", 'server_id' => $id, 'configuration' => encrypt("file: $i", false), 'hash' => $i === 1 ? 'b' : str_repeat((string) $i, 32),
                    'source' => $source, 'user_id' => $i === 0 ? DB::table('users')->where('email', 'like', 'owner%')->value('id') : null, 'created_at' => "2026-01-0$i 10:0$i:00" === '2026-01-00 10:00:00' ? '2026-01-09 10:00:00' : "2026-01-0$i 10:0$i:00", 'updated_at' => '2026-01-01 00:00:00']);
            }
            $browser->login();
            foreach (['proxy', 'proxy/certificates', 'proxy/dynamic', 'proxy/logs'] as $page) {
                $browser->visit("/server/$uuid/$page");
            }
            serverOpsPost($browser, "/server/$uuid/proxy/configuration");
            serverOpsPost($browser, "/server/$uuid/proxy/configuration/versions/version-1/diff");
            serverOpsPost($browser, "/server/$uuid/proxy/configuration/versions/version-9/diff");
        });
    })->with([
        'no proxy' => [['type' => null, 'status' => null, 'last_saved_proxy_configuration' => null, 'last_saved_settings' => null, 'last_applied_settings' => null]],
        'custom proxy' => [['type' => 'NONE', 'redirect_enabled' => null]],
        'old Traefik patch' => [['status' => 'exited:unhealthy', 'redirect_url' => 'https://example.com', 'unknown_host_status' => 404, 'last_applied_settings' => 'b'], ['detected_traefik_version' => 'v3.4.1'], ['traefik_certificate_resolver' => 'mine', 'generate_exact_labels' => true]],
        'old Traefik minor' => [[], ['detected_traefik_version' => '2.10.7', 'proxy_error_page' => '<h1>Gone</h1>', 'traefik_outdated_info' => json_encode(['current' => '2.10.7', 'latest' => '3.6.1', 'type' => 'minor_upgrade', 'upgrade_target' => 'v3.6'])]],
        'applied Traefik upgrade' => [['last_saved_proxy_configuration' => serverOpsCompose('traefik', 'traefik:v3.6')], ['detected_traefik_version' => 'v3.5.0', 'traefik_outdated_info' => json_encode(['current' => '3.5.0', 'latest' => '3.6.1', 'type' => 'minor_upgrade', 'upgrade_target' => '3.6'])]],
        'new Traefik' => [[], ['detected_traefik_version' => 'latest']],
        'configured version' => [['last_saved_proxy_configuration' => serverOpsCompose('traefik', 'traefik:v3.4.1', "    command:\n      - '--certificatesresolvers.letsencrypt.acme.keytype=EC384'\n")]],
        'old Caddy' => [['type' => 'CADDY', 'last_saved_proxy_configuration' => serverOpsCompose('caddy', 'lucaslorentz/caddy-docker-proxy:2.8-alpine')]],
        'Caddy without post quantum' => [['type' => 'CADDY', 'last_saved_proxy_configuration' => serverOpsCompose('caddy', 'ghcr.io/x/caddy-docker-proxy:2.9')]],
        'other Caddy' => [['type' => 'CADDY', 'last_saved_proxy_configuration' => 'services: [']],
        'swarm' => [[], [], ['is_swarm_manager' => true]],
        'not validated' => [[], [], ['is_usable' => false]],
    ]);
});

describe('proxy actions', function () {
    it('need an admin of the team', function (string $user, string $server) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $server) {
            serverOpsServer();
            $browser->login($user);
            foreach (['select', 'switch', 'settings', 'redirect', 'unknown-host-status', 'error-page/reset', 'save', 'configuration/reset', 'configuration/versions/x/diff', 'configuration/versions/x/restore',
                'certificates/load', 'certificates/delete', 'certificates/delete-unused', 'certificates/renew', 'certificates/backups/restore', 'certificates/backups/delete', 'dynamic/list', 'dynamic/save', 'dynamic/delete'] as $action) {
                expect(json_encode(serverOpsPost($browser, "/server/$server/proxy/$action")->body))->not->toContain('success');
            }
            foreach (['', '/copy', '/download'] as $action) {
                serverOpsPost($browser, "/servers/proxy-logs/$server$action");
            }
            $browser->cookies['XSRF-TOKEN-HTTP'] = 'x';
            serverOpsPost($browser, "/server/$server/proxy/switch");
        });
    })->with([['member', 'server-ten'], ['granted', 'server-ten'], ['owner', 'server-foreign'], ['root', 'server-ten'], ['owner', 'none']]);

    it('choose and forget the proxy', function (string $type, bool $started, array $server = [], array $settings = []) {
        $row = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type, $server, $settings) {
            $uuid = serverOpsServer(server: $server, settings: $settings);
            $browser->login();
            serverOpsPost($browser, "/server/$uuid/proxy/select", ['proxy_type' => $type]);
            $proxy = json_decode(DB::table('servers')->where('uuid', $uuid)->value('proxy'));
            serverOpsPost($browser, "/server/$uuid/proxy/switch");

            return $proxy;
        });
        expect($row->status === 'starting')->toBe($started);
    })->with([
        'Traefik' => ['traefik', true], 'Caddy' => ['CADDY', true], 'Caddy for another user' => ['caddy', true, ['user' => 'ubuntu']], 'none' => ['none', false], 'unknown' => ['apache', false],
        'not usable' => ['caddy', false, [], ['is_usable' => false]],
    ]);

    it('save the settings', function (string $action, array $form, array $proxy = [], array $server = [], array $ssh = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($action, $form, $proxy, $server, $ssh) {
            $uuid = serverOpsServer($proxy, $server);
            $browser->login();
            $browser->outside($ssh);
            serverOpsPost($browser, "/server/$uuid/proxy/$action", $form);
            // After the hash of the redirect was written with jsonb_set(), PHP saves the same proxy column in its own JSON
            // format and logs a change from a value to the same value. Go logs no change.
            if ($action !== 'error-page/reset') {
                serverOpsPost($browser, "/server/$uuid/proxy/$action", $form);
            }
        });
    })->with([
        'labels' => ['settings', ['generateExactLabels' => true]],
        'resolver' => ['settings', ['generateExactLabels' => 0, 'certificateResolver' => 'mine']],
        'bad settings' => ['settings', ['redirectUrl' => 'http://127.0.0.1/x', 'certificateResolver' => 'a b', 'customErrorPage' => ['x']]],
        'large page' => ['settings', ['generateExactLabels' => true, 'customErrorPage' => str_repeat('é', 524289)]],
        'redirect off' => ['redirect', ['redirectEnabled' => false]],
        'redirect on, Caddy' => ['redirect', ['redirectEnabled' => true], ['type' => 'CADDY', 'redirect_url' => 'https://example.com', 'redirect_enabled' => false], ['user' => 'ubuntu']],
        'redirect fails' => ['redirect', ['redirectEnabled' => true], [], [], [['match' => 'mkdir', 'exit_code' => 1, 'stderr' => "no <space>\n"]]],
        'no redirect value' => ['redirect', []],
        '404' => ['unknown-host-status', ['unknownHostStatus' => '404']],
        '503' => ['unknown-host-status', ['unknownHostStatus' => 503]],
        '500' => ['unknown-host-status', ['unknownHostStatus' => 500]],
        'reset error page' => ['error-page/reset', [], [], ['proxy_error_page' => '<h1>Gone</h1>']],
        'save' => ['save', ['proxySettings' => serverOpsCompose('traefik', 'traefik:v3.6'), 'generateExactLabels' => '1', 'redirectUrl' => 'https://example.com/x', 'certificateResolver' => 'mine', 'customErrorPage' => '<h1>Gone</h1>']],
        'save another name' => ['save', ['proxySettings' => "services:\n  traefik:\n    container_name: other\n", 'generateExactLabels' => false]],
        'save a bad port' => ['save', ['proxySettings' => "services:\n  traefik:\n    container_name: coolify-proxy\n    ports: ['80:\$(id)']\n", 'generateExactLabels' => false]],
        'save bad YAML' => ['save', ['proxySettings' => "services: [\n <b>", 'generateExactLabels' => false]],
        'reset' => ['configuration/reset', []],
        'reset Caddy' => ['configuration/reset', [], ['type' => 'CADDY']],
        'restore' => ['configuration/versions/x/restore', []],
        'load without a saved file' => ['configuration', [], ['last_saved_proxy_configuration' => null], [], [['match' => 'docker-compose.yml', 'stdout' => serverOpsCompose('traefik', 'traefik:v3.5')]]],
        'load a missing file' => ['configuration', [], ['last_saved_proxy_configuration' => null]],
        'load a large file' => ['configuration', [], ['last_saved_proxy_configuration' => null], [], [['match' => 'docker-compose.yml', 'stdout' => '__COOLIFY_PROXY_CONFIG_TOO_LARGE__']]],
    ]);

    it('restore a version', function (string $file, bool $saved) {
        $kept = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($file) {
            $uuid = serverOpsServer();
            DB::table('proxy_configuration_versions')->insert(['uuid' => 'version-1', 'server_id' => DB::table('servers')->where('uuid', $uuid)->value('id'), 'configuration' => encrypt($file, false),
                'hash' => md5(base64_encode($file)), 'source' => 'ui', 'created_at' => '2026-01-01 00:00:00', 'updated_at' => '2026-01-01 00:00:00']);
            $browser->login();
            serverOpsPost($browser, "/server/$uuid/proxy/configuration/versions/version-1/restore");

            return json_decode(DB::table('servers')->where('uuid', $uuid)->value('proxy'))->last_saved_proxy_configuration === $file;
        });
        expect($kept)->toBe($saved);
    })->with([[serverOpsCompose('traefik', 'traefik:v3.0'), true], ["services:\n  traefik: {}\n", false]]);
});

describe('dynamic proxy files', function () {
    it('are listed', function (string $user, array $proxy, array $ssh) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $proxy, $ssh) {
            $uuid = serverOpsServer($proxy);
            $browser->login($user);
            $browser->outside($ssh);
            serverOpsPost($browser, "/server/$uuid/proxy/dynamic/list");
        });
    })->with(['owner', 'member'])->with([
        'files' => [[], [['match' => 'ls -1', 'stdout' => "shop.yaml\ncoolify.yaml\n10\n9\na b'c.yml\n"], ['match' => 'coolify.yaml', 'stdout' => "http:\n  x: <b>\n"], ['match' => 'shop.yaml', 'stdout' => "null\n"]]],
        'many' => [['type' => 'CADDY'], [['match' => 'ls -1', 'stdout' => implode("\n", array_map(fn (int $i): string => "f$i.caddy", range(1, 101)))]]],
        'large' => [[], [['match' => 'ls -1', 'stdout' => "a&b.yaml\nb.yaml\n"], ['match' => 'a&b.yaml', 'stdout' => str_repeat('a', 1024 * 1024 + 1)]]],
        'none' => [[], []],
        'failure' => [[], [['match' => 'ls -1', 'exit_code' => 2, 'stderr' => 'No <access>']]],
    ]);

    it('are saved', function (string $type, mixed $name, mixed $value, bool $new, bool $saved, array $ssh = []) {
        $body = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type, $name, $value, $new, $ssh) {
            $uuid = serverOpsServer(['type' => $type]);
            $browser->login();
            $browser->outside($ssh);

            return serverOpsPost($browser, "/server/$uuid/proxy/dynamic/save", ['fileName' => $name, 'value' => $value, 'newFile' => $new])->body;
        });
        expect($body->saved ?? false)->toBe($saved);
    })->with([
        'YAML' => ['TRAEFIK', ' shop ', "http:\n    routers: {a: {rule: 'Host(`x`)', tls: }}\n    # note\n    list: [1, 2.0, yes, '01', 2026-01-01, ~]\n    text: |\n        a\n        b\n", true, true],
        'yml' => ['TRAEFIK', 'shop.yml', 'text', false, true],
        'anchors' => ['TRAEFIK', 'shop', "a: &a {b: 1}\nc:\n  <<: *a\n  d: *a\n", false, true],
        'object tag' => ['TRAEFIK', 'shop', "a: !php/object 'O:8:\"stdClass\":0:{}'\n", false, true],
        'bad YAML' => ['TRAEFIK', 'shop', "a: [<b>\n", false, false],
        'many aliases' => ['TRAEFIK', 'shop', 'a: &a [x,x]'."\n".'b: &b [*a,*a,*a,*a,*a,*a,*a,*a,*a]'."\n".'c: &c [*b,*b,*b,*b,*b,*b,*b,*b,*b]'."\n".'d: [*c,*c,*c,*c,*c,*c,*c,*c,*c]'."\n", false, true],
        'existing' => ['TRAEFIK', 'shop', 'a: 1', true, false, [['match' => 'test -f', 'stdout' => "1\n"]]],
        'reserved' => ['TRAEFIK', 'coolify.yaml', 'a: 1', true, false],
        'reserved without the extension' => ['TRAEFIK', 'coolify', 'a: 1', true, false],
        'traversal' => ['TRAEFIK', '../../root/.ssh/x', 'a: 1', true, false],
        'backslash' => ['TRAEFIK', '..\\x', 'a: 1', true, false],
        'two dots' => ['TRAEFIK', 'a..b', 'a: 1', true, false],
        'hidden' => ['TRAEFIK', '.env', 'a: 1', true, false],
        'shell' => ['TRAEFIK', "a';id;'", 'a: 1', true, false],
        'zero' => ['TRAEFIK', '0', 'a: 1', true, true],
        'long' => ['TRAEFIK', str_repeat('a', 256), 'a: 1', true, false],
        'no text' => ['TRAEFIK', ['a'], ['a'], true, false],
        'empty' => ['TRAEFIK', '', '', true, false],
        'Caddy' => ['CADDY', 'shop', "example.com {\n  respond ok\n}", true, true, [['match' => 'docker inspect', 'stdout' => '{"State":{"Status":"running"}}']]],
        'rejected' => ['CADDY', 'shop.caddy', "# x\n{\n  email a\n}", false, false, [['match' => 'docker inspect', 'stdout' => '{"State":{"Status":"running"}}'], ['match' => 'caddy reload', 'exit_code' => 1, 'stderr' => 'bad <x>'], ['match' => 'base64 -w0', 'stdout' => base64_encode("old\n")]]],
        'rejected new file' => ['CADDY', 'shop', 'x', true, false, [['match' => 'docker inspect', 'stdout' => '{"State":{"Status":"running"}}'], ['match' => 'caddy reload', 'exit_code' => 1, 'stderr' => 'bad']]],
        'custom proxy' => ['NONE', 'shop', 'x', true, true],
    ]);

    it('are deleted', function (string $type, mixed $name, bool $deleted, array $settings = []) {
        $body = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($type, $name, $settings) {
            $uuid = serverOpsServer(['type' => $type], ['user' => 'ubuntu'], $settings);
            $browser->login();

            return serverOpsPost($browser, "/server/$uuid/proxy/dynamic/delete", ['fileName' => $name])->body;
        });
        expect($body->deleted ?? false)->toBe($deleted);
    })->with([
        ['TRAEFIK', 'my|shop|yaml', true], ['CADDY', 'shop.caddy', true], ['CADDY', 'Caddyfile', false], ['TRAEFIK', '../acme.json', false], ['TRAEFIK', '..|acme', false], ['TRAEFIK', 'a b', false],
        ['TRAEFIK', "a'b", false], ['TRAEFIK', '$(id)', false], ['TRAEFIK', 'shop.yaml', false, ['is_usable' => false]],
    ]);
});

describe('proxy certificates', function () {
    it('are listed', function (string $user, array $proxy, array $ssh) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $proxy, $ssh) {
            $uuid = serverOpsServer($proxy);
            DB::table('applications')->where('uuid', 'app-shop')->update(['fqdn' => 'https://shop.example.com,http://www.example.com']);
            $browser->login($user);
            $browser->outside($ssh);
            serverOpsPost($browser, "/server/$uuid/proxy/certificates/load");
        });
    })->with(['owner', 'member'])->with(fn () => [
        'store' => [['last_saved_proxy_configuration' => serverOpsCompose('traefik', 'traefik:v3.6', "    command:\n      - '--certificatesresolvers.letsencrypt.acme.keytype=EC384'\n")], [
            ['match' => 'acme.json.backup-*', 'stdout' => "acme.json.backup-20260101T000000Z-0123abcd 2048\nacme.json.backup-20260201T000000Z-0123abcd 1234567\nacme.json.backup-x 1\n"],
            ['match' => 'head -c', 'stdout' => base64_encode(json_encode(['letsencrypt' => ['Certificates' => [
                serverOpsCertificate('shop.example.com'), serverOpsCertificate('gone.example.com', 'secp384r1'), serverOpsCertificate('*.example.com', 'rsa', ['label.example.net', '']),
                ['domain' => ['main' => 'broken.example.org'], 'certificate' => '%%'], ['domain' => []], 'x']], 'other' => ['Certificates' => null], 'mine' => ['Certificates' => [serverOpsCertificate('Files.example.org')]]]))],
            ['match' => 'docker ps', 'stdout' => '{"traefik.http.routers.x.rule":"Host(`label.example.net`) || Host(`FILES.example.org`)"}'],
        ]],
        'unknown use' => [[], [['match' => 'head -c', 'stdout' => base64_encode(json_encode(['letsencrypt' => ['Certificates' => [serverOpsCertificate('a.example.com')]]]))], ['match' => 'docker ps', 'exit_code' => 1]]],
        'no store' => [[], []],
        'large store' => [[], [['match' => 'head -c', 'stdout' => '__COOLIFY_ACME_FILE_TOO_LARGE__']]],
        'bad store' => [[], [['match' => 'head -c', 'stdout' => base64_encode('{')]]],
        'no base64' => [[], [['match' => 'head -c', 'stdout' => '%']]],
        'Caddy' => [['type' => 'CADDY'], []],
        'failure' => [[], [['match' => 'acme.json', 'exit_code' => 1, 'stderr' => 'no <b>']]],
    ]);

    it('change', function (string $action, array $form, string $keyType = 'EC384', string $user = 'root') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($action, $form, $keyType, $user) {
            $uuid = serverOpsServer(['last_saved_proxy_configuration' => serverOpsCompose('traefik', 'traefik:v3.6', "    command:\n      - '--certificatesresolvers.letsencrypt.acme.keytype=$keyType'\n")], ['user' => $user]);
            $used = serverOpsCertificate('used.example.com');
            $browser->login();
            $browser->outside([
                ['match' => 'printf', 'stdout' => "acme.json.backup-20260101T000000Z-0123abcd 2048\n"],
                ['match' => 'head -c', 'stdout' => base64_encode(json_encode(['letsencrypt' => ['Account' => ['Email' => 'é/x'], 'Certificates' => [$used, serverOpsCertificate('gone.example.com')]]]))],
                ['match' => 'docker ps', 'stdout' => 'used.example.com'],
            ]);
            $id = hash('sha256', "letsencrypt\0".json_encode($used, JSON_UNESCAPED_SLASHES));
            serverOpsPost($browser, "/server/$uuid/proxy/certificates/$action", array_map(fn ($value) => $value === 'used' ? $id : $value, $form));
        });
    })->with([
        ['delete', ['certificateId' => 'used']], ['delete', ['certificateId' => 'used'], 'EC256', 'ubuntu'], ['delete', ['certificateId' => 'x']], ['delete', []], ['delete-unused', []],
        ['renew', ['certificateId' => 'used']], ['renew', ['certificateId' => 'used'], 'EC256'], ['renew', ['certificateId' => 'x']], ['renew', []],
        ['backups/restore', ['backupName' => 'acme.json.backup-20260101T000000Z-0123abcd']],
        ['backups/restore', ['backupName' => 'acme.json.backup-20260101T000000Z-0123abcd', 'selectedActions' => ['restartProxyAfterAcmeRestore']], 'EC384', 'ubuntu'],
        ['backups/restore', ['backupName' => 'acme.json.backup-20260101T000000Z-ffffffff']], ['backups/restore', ['backupName' => '../../x', 'selectedActions' => 'x']],
        ['backups/restore', ['backupName' => '../../x']], ['backups/delete', ['backupName' => 'acme.json.backup-20260101T000000Z-0123abcd']], ['backups/delete', ['backupName' => "x';id"]],
    ]);
});

describe('proxy logs', function () {
    it('are read and exported', function (string $user, array $settings = [], string $sshUser = 'root') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $settings, $sshUser) {
            $uuid = serverOpsServer([], ['user' => $sshUser], $settings);
            $browser->login($user);
            $browser->outside([['match' => 'logs', 'stdout' => "2026-01-02T00:00:00.5Z b password=hunter22 \x1b[31mred\x1b[0m\n2026-01-01T00:00:00Z  a \u{fffd}\n\n"]]);
            foreach ([[], ['lines' => 5], ['lines' => '-1'], ['lines' => 60000, 'since' => '2026-01-01T00:00:00.123Z'], ['lines' => 'x', 'since' => '1h; id'], ['lines' => -5, 'timestamps' => false, 'hide_secrets' => false], ['hide_secrets' => 'x']] as $form) {
                foreach (['', '/copy', '/download'] as $action) {
                    serverOpsPost($browser, "/servers/proxy-logs/$uuid$action", $form);
                }
            }
        });
    })->with([['owner'], ['owner', ['is_swarm_manager' => true], 'ubuntu'], ['member'], ['owner', ['is_usable' => false]]]);

    it('end at the size limit', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            $uuid = serverOpsServer();
            $browser->login();
            $browser->outside([['match' => 'logs', 'stdout' => str_repeat("2026-01-01T00:00:00Z abcdef\n", 200000)]]);
            serverOpsPost($browser, "/servers/proxy-logs/$uuid");
        });
    });
});
