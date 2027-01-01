<?php

use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

const SERVER_OPS_PEM_KEY = ['ssl_private_key', 'ssl_certificate'];

/** A result of the check for updates. */
function serverOpsPatches(string $manager = 'apt', array $more = []): array
{
    return ['patch_checked_at' => '2026-01-01 00:00:00', 'patch_check_result' => json_encode([
        'osId' => 'ubuntu', 'package_manager' => $manager, 'total_updates' => 4, 'security_updates' => 1, 'reboot_required' => true, 'newer_release' => '2026',
        'updates' => [
            ['package' => 'zlib', 'architecture' => 'amd64', 'new_version' => '2', 'current_version' => '1'], ['package' => 'curl', 'architecture' => 'amd64', 'new_version' => '3', 'current_version' => null],
            ['package' => 'linux-image', 'architecture' => 'amd64', 'new_version' => '7', 'current_version' => '6', 'risk' => 'kernel'],
            ['package' => 'openssl', 'architecture' => 'amd64', 'new_version' => '9', 'current_version' => '8', 'security' => true, 'risk' => ''], ['package' => '-x;id', 'new_version' => '1'],
        ],
        'held_updates' => [['package' => 'snapd', 'new_version' => 2, 'held_reason' => 'phased'], ['package' => 'docker', 'architecture' => 'amd64', 'new_version' => '1', 'current_version' => '0', 'held_reason' => 'held']],
        ...$more])];
}

function serverOpsAuthority(string $server, string $validUntil = '2126-01-01 00:00:00'): object
{
    static $pair;
    $pair ??= (function () {
        $key = openssl_pkey_new(['private_key_type' => OPENSSL_KEYTYPE_EC, 'curve_name' => 'secp521r1']);
        openssl_x509_export($certificate = openssl_csr_sign(openssl_csr_new(['commonName' => 'CA'], $key), null, $key, 90), $pem);
        openssl_x509_export(openssl_csr_sign(openssl_csr_new(['commonName' => 'New CA'], $key), null, $key, 900), $renewed);
        openssl_pkey_export($key, $private);

        return (object) ['certificate' => $pem, 'renewed' => $renewed, 'key' => $private];
    })();
    DB::table('ssl_certificates')->insert(['ssl_certificate' => encrypt($pair->certificate, false), 'ssl_private_key' => encrypt($pair->key, false), 'server_id' => DB::table('servers')->where('uuid', $server)->value('id'),
        'is_ca_certificate' => true, 'common_name' => 'CA', 'valid_until' => $validUntil, 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);

    return $pair;
}

describe('server operation pages', function () {
    it('have the same props for each access', function (string $user, string $page) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $page) {
            $uuid = serverOpsServer([], ['server_metadata' => json_encode(['ssh_server_software' => 'OpenSSH_9.6p1', 'ssh_key_exchange' => 'mlkem768x25519-sha256'])], serverOpsPatches());
            serverOpsAuthority($uuid);
            $browser->random(['network']);
            $browser->login($user);
            $browser->get("/server/$uuid/$page?ui=svelte");
            $browser->visit("/server/$uuid/$page");
            $browser->visit("/server/server-foreign/$page");
            $browser->visit("/server/none/$page");
        });
    })->with(['root', 'owner', 'member', 'granted'])->with(['destinations', 'security', 'security/patches', 'ca-certificate', 'docker-cleanup', 'images',
        'security/image-scanning', 'security/terminal-access', 'security/host-key']);

    it('need an admin of the team for changes', function (string $user, string $server) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $server) {
            serverOpsServer([], [], serverOpsPatches());
            $browser->random(['network']);
            $browser->login($user);
            foreach (['destinations', 'destinations/scan', 'destinations/add', 'security/host-key', 'security/terminal', 'security/connection', 'security/post-quantum/check', 'security/patches', 'security/patches/state',
                'security/patches/check', 'security/patches/auto-updates', 'security/patches/auto-updates/log', 'security/patches/update', 'security/patches/remove-unused', 'security/patches/reboot',
                'security/patches/test-email', 'ca-certificate', 'ca-certificate/regenerate', 'docker-cleanup', 'docker-cleanup/run', 'docker-cleanup/executions', 'images/list', 'images/delete'] as $action) {
                serverOpsPost($browser, "/server/$server/$action", ['change' => 'reset', 'reference' => 'x', 'all' => true, 'password' => 'wrong', 'network' => 'n', 'name' => 'n', 'serverId' => 1]);
                $browser->send('POST', "/server/$server/$action?ui=svelte", ['serverId' => 1, 'name' => 'n', 'network' => 'x']);
            }
        });
    })->with([['member', 'server-ten'], ['granted', 'server-ten'], ['root', 'server-ten'], ['owner', 'server-foreign'], ['owner', 'none']]);
});

describe('server destinations', function () {
    it('show each kind of server', function (array $settings, bool $networks) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($settings, $networks) {
            $uuid = serverOpsServer([], [], $settings);
            if ($networks) {
                $id = DB::table('servers')->where('uuid', $uuid)->value('id');
                DB::table('swarm_dockers')->insert(['uuid' => 'network-swarm', 'id' => DB::table('standalone_dockers')->where('server_id', $id)->value('id'), 'name' => 'Overlay', 'network' => 'overlay', 'server_id' => $id]);
            }
            $browser->random(['network']);
            $browser->login();
            $browser->visit("/server/$uuid/destinations");
        });
    })->with([[[], false], [['is_swarm_manager' => true], true], [['is_usable' => false], true]]);

    it('scan', function (array $rules, array $settings = [], string $sshUser = 'root') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($rules, $settings, $sshUser) {
            $uuid = serverOpsServer([], ['user' => $sshUser], $settings);
            $browser->login();
            $browser->outside($rules);
            serverOpsPost($browser, "/server/$uuid/destinations/scan");
        });
    })->with([
        [[['match' => 'network ls', 'stdout' => "{\"Name\":\"bridge\"}\n{\"Name\":\"coolify\"}\n{\"Name\":\"b<x>\"}\n{\"Name\":\"none\"}\n{\"Name\":\"shop\"}\n"]], [], 'ubuntu'],
        [[['match' => 'network ls', 'stdout' => "{\"Name\":\"shop\"}\nx\n"]]], [[['match' => 'network ls', 'stdout' => '{"Name":"host"}']], ['is_swarm_manager' => true]],
        [[['match' => 'network ls', 'exit_code' => 1, 'stderr' => 'no']]], [[], ['is_usable' => false]],
    ]);

    it('are added', function (string $action, array $form, array $settings = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($action, $form, $settings) {
            $uuid = serverOpsServer([], [], $settings);
            DB::table('server_settings')->where('server_id', DB::table('servers')->where('name', 'node 2')->value('id'))->update(['is_reachable' => true, 'is_usable' => true]);
            $ids = DB::table('servers')->pluck('id', 'name');
            $browser->random(['network'], false);
            $browser->login();
            $browser->get('/destinations?ui=svelte');
            serverOpsPost($browser, "/server/$uuid/destinations$action", array_map(fn ($value) => is_string($value) ? $ids[$value] ?? $value : $value, $form));
        });
    })->with([
        ['/add', ['network' => 'shop']], ['/add', ['network' => 'shop'], ['is_swarm_worker' => true]], ['/add', ['network' => 'coolify']], ['/add', ['network' => 'a;id']], ['/add', []], ['/add', ['network' => ['x']]],
        ['', ['serverId' => 'Node 10', 'name' => 'Shop', 'network' => 'shop']], ['', ['serverId' => 'node 2', 'name' => 'Shop', 'network' => 'shop']],
        ['', ['serverId' => 'Foreign', 'name' => 'Shop', 'network' => 'shop']], ['', ['serverId' => 'Node 10', 'name' => '', 'network' => 'a b']], ['', ['serverId' => 'Node 10', 'name' => 'x', 'network' => 'coolify']],
        ['', ['serverId' => 'Node 10', 'name' => 'x', 'network' => 'y'], ['is_usable' => false]],
    ]);
});

const SERVER_OPS_HOST_KEY = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl';
const SERVER_OPS_OTHER_KEY = 'ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBEmKSENjQEezOmxkZMy7opKgwFB9nkt5YRrYMjNuG5N87uRgg6CLrbo5wAdT/y6v0mKV0U2w0WZ2YB/++Tpockg=';

describe('server security', function () {
    it('shows the keys', function (array $settings, array $metadata = [], bool $rotation = false) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($settings, $metadata, $rotation) {
            $uuid = serverOpsServer([], ['server_metadata' => json_encode($metadata)], $settings);
            if ($rotation) {
                Cache::put('private-key-rotation:server-key', ['status' => 'failed', 'error' => 'no', 'new_private_key_id' => 1, 'servers' => [$uuid => ['name' => 'Old', 'status' => 'moved', 'message' => 'm'], 'gone' => ['name' => 'x', 'status' => 'failed', 'message' => null]]]);
            }
            $browser->login();
            $browser->visit("/server/$uuid/security");
        });
    })->with([
        [['ssh_host_key' => SERVER_OPS_HOST_KEY."\n".SERVER_OPS_OTHER_KEY, 'ssh_host_key_source' => 'tofu', 'ssh_host_key_trusted_at' => '2026-01-02 03:04:05', 'ssh_host_key_pending' => SERVER_OPS_OTHER_KEY], ['ssh_server_software' => 'OpenSSH_10.6', 'ssh_key_exchange' => 'curve25519-sha256']],
        [['ssh_host_key' => SERVER_OPS_HOST_KEY, 'ssh_host_key_source' => 'other', 'is_ssh_host_key_check_enforced' => true], ['ssh_server_software' => 'OpenSSH_11.0', 'ssh_key_exchange' => 'sntrup761x25519'], true],
        [['is_ssh_host_key_check_disabled' => true, 'is_terminal_enabled' => false], ['ssh_server_software' => 'dropbear', 'ssh_key_exchange' => null]],
        [['ssh_host_key' => SERVER_OPS_HOST_KEY, 'ssh_host_key_source' => 'manual', 'ssh_host_key_trusted_at' => null], ['ssh_server_software' => 'OpenSSH_10.5']],
    ]);

    it('changes the host key', function (array $form, array $settings = [], array $metadata = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $settings, $metadata) {
            $uuid = serverOpsServer([], ['server_metadata' => json_encode($metadata)], ['ssh_host_key' => SERVER_OPS_HOST_KEY, 'ssh_host_key_source' => 'tofu', 'ssh_host_key_trusted_at' => '2026-01-02 03:04:05', ...$settings]);
            $browser->login();
            serverOpsPost($browser, "/server/$uuid/security/host-key", ['password' => LARAVEL_GO_WEB_PASSWORD, ...$form]);
        });
    })->with([
        'trust' => [['change' => 'trust', 'pendingKeyHash' => hash('sha256', SERVER_OPS_OTHER_KEY)], ['ssh_host_key_pending' => SERVER_OPS_OTHER_KEY]],
        'trust another key' => [['change' => 'trust', 'pendingKeyHash' => 'x'], ['ssh_host_key_pending' => SERVER_OPS_OTHER_KEY]], 'trust nothing' => [['change' => 'trust', 'pendingKeyHash' => 'x']],
        'reset' => [['change' => 'reset']], 'wrong password' => [['change' => 'reset', 'password' => 'x']], 'no password' => [['change' => 'reset', 'password' => null]],
        'disable' => [['change' => 'disable', 'disabled' => true], ['is_ssh_host_key_check_enforced' => true]], 'enable' => [['change' => 'disable', 'disabled' => '0'], ['is_ssh_host_key_check_disabled' => true]],
        'enforce' => [['change' => 'mode', 'mode' => 'enforce', 'password' => null]], 'warn' => [['change' => 'mode', 'mode' => 'warn'], ['is_ssh_host_key_check_enforced' => true]],
        'enforce a disabled check' => [['change' => 'mode', 'mode' => 'enforce'], ['is_ssh_host_key_check_disabled' => true]],
        'invalid' => [['change' => 'x']], 'incomplete trust' => [['change' => 'trust']], 'incomplete disable' => [['change' => 'disable']], 'incomplete mode' => [['change' => 'mode']],
        'wrong fields' => [['change' => 'mode', 'mode' => 'off', 'disabled' => 'x', 'pendingKeyHash' => ['x']]], 'moved server' => [['change' => 'reset'], [], ['transfer' => ['status' => 'transferred']]],
    ]);

    it('turns the terminal on and off', function (array $form, bool $enabled) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $enabled) {
            $uuid = serverOpsServer([], [], ['is_terminal_enabled' => $enabled]);
            $browser->login();
            serverOpsPost($browser, "/server/$uuid/security/terminal", $form);
            serverOpsPost($browser, "/server/$uuid/security/connection");
        });
    })->with([[['password' => LARAVEL_GO_WEB_PASSWORD], true], [['password' => LARAVEL_GO_WEB_PASSWORD], false], [['password' => 'x'], true], [[], true]]);

    it('checks the key exchange', function (array $form, array $rules, array $settings = [], ?array $metadata = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $rules, $settings, $metadata) {
            $uuid = serverOpsServer([], ['server_metadata' => $metadata === null ? null : json_encode($metadata)], $settings);
            $browser->login();
            $browser->outside($rules);
            serverOpsPost($browser, "/server/$uuid/security/post-quantum/check", $form);
        });
    })->with(function () {
        $details = [['match' => 'PRETTY_NAME', 'stdout' => "---PRETTY_NAME---\nDebian 13\n---ARCH---\nx86_64\n---KERNEL---\n6.12\n---CPUS---\n4\n---MEMORY---\n1024\n---UPTIME_SINCE---\n2026-01-01 00:00:00\n---DOCKER---\n28.0.1\n---COMPOSE---\n2.33.0\n---GPUS---\n---NVIDIA_TOOLKIT---\n"]];

        return [[[], $details], [[], []], [[], $details, ['is_usable' => false]], [['onlyWhenUnknown' => true], $details], [['onlyWhenUnknown' => true], $details, [], ['ssh_server_software' => 'x']],
            [[], [['match' => 'PRETTY_NAME', 'exit_code' => 255, 'stderr' => 'no']], [], ['os' => 'x', 'collected_at' => '2026-01-01T00:00:00+00:00']]];
    });
});

describe('server patches', function () {
    it('show the last check', function (array $settings, bool $checking = false) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($settings, $checking) {
            $uuid = serverOpsServer([], [], $settings);
            if ($checking) {
                Cache::put("server-patch-check-running:$uuid", true, 900);
            }
            $browser->login();
            $browser->visit("/server/$uuid/security/patches");
            serverOpsPost($browser, "/server/$uuid/security/patches/state");
        });
    })->with(fn () => [
        'none' => [[]], 'apt' => [serverOpsPatches('apt', ['newer_release' => ''])], 'checking' => [serverOpsPatches('pacman'), true], 'zypper' => [serverOpsPatches('zypper', ['reboot_required' => null, 'held_updates' => null])],
        'error' => [['patch_check_error' => 'no <apt>', 'patch_checked_at' => '2020-01-01 00:00:00', 'patch_check_result' => '[]']],
        'automatic' => [['patch_check_frequency' => 'daily', 'auto_security_updates_time' => '04:30', 'is_auto_security_updates_enabled' => true, 'auto_security_updates_last_run' => json_encode(['started_at' => '2026-01-01 04:30:00', 'failed' => true, 'packages' => ['a', 'b'], 'errors' => []]), ...serverOpsPatches('dnf')]],
        'automatic without a run' => [['is_auto_security_updates_enabled' => true, 'auto_security_updates_last_run' => '[]']],
    ]);

    it('save the schedule', function (array $form, array $settings = [], array $rules = [], array $metadata = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($form, $settings, $rules, $metadata) {
            $uuid = serverOpsServer([], ['user' => 'ubuntu', 'server_metadata' => json_encode($metadata)], [...$settings]);
            $browser->login();
            $browser->get("/server/$uuid/security/patches?ui=svelte");
            $browser->outside($rules);
            serverOpsPost($browser, "/server/$uuid/security/patches", $form);
        });
    })->with(fn () => [
        'daily' => [['patchCheckFrequency' => 'daily', 'autoSecurityUpdatesTime' => '03:00']], 'cron' => [['patchCheckFrequency' => ' 5 */2 * * 1-5 ', 'autoSecurityUpdatesTime' => '23:59']],
        'too often' => [['patchCheckFrequency' => '*/30 * * * *', 'autoSecurityUpdatesTime' => '03:00']], 'every minute' => [['patchCheckFrequency' => 'every_minute', 'autoSecurityUpdatesTime' => '03:00']],
        'invalid' => [['patchCheckFrequency' => 'x', 'autoSecurityUpdatesTime' => '03:00']], 'no frequency' => [['patchCheckFrequency' => '', 'autoSecurityUpdatesTime' => '03:00'], ['patch_check_frequency' => 'weekly']],
        'wrong time' => [['patchCheckFrequency' => 'daily', 'autoSecurityUpdatesTime' => '24:00']], 'nothing' => [[]], 'lists' => [['patchCheckFrequency' => ['x'], 'autoSecurityUpdatesTime' => str_repeat('a', 256)]],
        'new time for apt' => [['patchCheckFrequency' => 'daily', 'autoSecurityUpdatesTime' => '05:00'], [...serverOpsPatches(), 'is_auto_security_updates_enabled' => true]],
        'refused new time' => [['patchCheckFrequency' => 'daily', 'autoSecurityUpdatesTime' => '05:00'], [...serverOpsPatches('dnf'), 'is_auto_security_updates_enabled' => true], [['match' => 'dnf-automatic', 'exit_code' => 1, 'stderr' => 'no <dnf>']]],
        'unknown system' => [['patchCheckFrequency' => 'daily', 'autoSecurityUpdatesTime' => '05:00'], ['is_auto_security_updates_enabled' => true]],
        'moved server' => [['patchCheckFrequency' => 'daily', 'autoSecurityUpdatesTime' => '05:00'], [...serverOpsPatches(), 'is_auto_security_updates_enabled' => true], [], ['transfer' => ['status' => 'transferred']]],
    ]);

    it('run actions', function (string $action, array $form, string $manager, array $settings = [], array $rules = [], array $metadata = [], string $sshUser = 'ubuntu') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($action, $form, $manager, $settings, $rules, $metadata, $sshUser) {
            $uuid = serverOpsServer([], ['user' => $sshUser, 'server_metadata' => json_encode($metadata)], [...($manager === '' ? [] : serverOpsPatches($manager)), ...$settings]);
            $browser->random(['update_id', 'type_uuid']);
            $browser->login();
            $browser->outside($rules);
            serverOpsPost($browser, "/server/$uuid/security/patches/$action", $form);
        });
    })->with(function () {
        $moved = ['transfer' => ['status' => 'transferred']];

        return [
            ['auto-updates', ['autoSecurityUpdatesTime' => '04:00'], 'apt'], ['auto-updates', ['autoSecurityUpdatesTime' => '04:00'], 'apt', ['is_auto_security_updates_enabled' => true]],
            ['auto-updates', ['autoSecurityUpdatesTime' => '04:00'], 'dnf'], ['auto-updates', ['autoSecurityUpdatesTime' => '04:00'], 'dnf', ['is_auto_security_updates_enabled' => true]],
            ['auto-updates', ['autoSecurityUpdatesTime' => '04:00'], 'apk'], ['auto-updates', ['autoSecurityUpdatesTime' => 'x'], 'apt'], ['auto-updates', ['autoSecurityUpdatesTime' => ['x']], 'apt'],
            ['auto-updates', ['autoSecurityUpdatesTime' => '04:00'], 'apt', [], [['match' => 'unattended', 'exit_code' => 100, 'stderr' => 'E: <x>']]], ['auto-updates', ['autoSecurityUpdatesTime' => '04:00'], 'apt', [], [], $moved],
            ['auto-updates/log', [], 'apt', [], [['match' => 'Timers', 'stdout' => "== Timers ==\n<x>\n"]]], ['auto-updates/log', [], 'dnf'], ['auto-updates/log', [], 'apk'],
            ['auto-updates/log', [], 'apt', [], [['match' => 'Timers', 'exit_code' => 1, 'stderr' => 'no']]], ['auto-updates/log', [], 'apt', [], [], $moved],
            ['check', [], 'apt'], ['check', [], '', [], [], $moved],
            ['update', ['all' => true], 'apt'], ['update', ['all' => true], 'dnf', [], [], [], 'root'], ['update', ['all' => true], 'zypper'], ['update', ['all' => true], 'pacman'], ['update', ['all' => true], 'apk'], ['update', ['all' => true], 'brew'],
            ['update', ['all' => true], ''], ['update', ['all' => true], 'apt', [], [], $moved], ['update', ['all' => true], 'apt', [], [['match' => 'ls /', 'exit_code' => 255, 'stderr' => 'Connection refused']]],
            ['update', ['packages' => ['openssl', 'zlib', 'none', 'openssl']], 'apt'], ['update', ['packages' => ['curl']], 'apk'], ['update', ['packages' => ['curl', 'zlib']], 'zypper'], ['update', ['packages' => ['curl']], 'dnf'],
            ['update', ['packages' => ['curl']], 'pacman'], ['update', ['packages' => ['none']], 'apt'], ['update', ['packages' => []], 'apt'], ['update', ['packages' => ['none', 'x']], 'apt'], ['update', ['packages' => ['-x;id']], 'apt'],
            ['update', ['packages' => 'x', 'all' => 'x'], 'apt'], ['update', ['packages' => [['x']]], 'apt'], ['update', ['packages' => ['curl']], 'apt', ['is_usable' => false]],
            ['remove-unused', [], 'apt'], ['remove-unused', [], 'dnf'], ['remove-unused', [], 'zypper'], ['remove-unused', [], 'apk'], ['remove-unused', [], 'apt', [], [], $moved], ['remove-unused', [], 'apt', ['is_usable' => false]],
            ['reboot', [], 'apt', [], [['match' => 'REBOOT_SCHEDULED', 'stdout' => 'REBOOT_SCHEDULED']]], ['reboot', [], 'apt'], ['reboot', [], 'apt', ['is_usable' => false]], ['reboot', [], 'apt', [], [], $moved],
            ['reboot', [], '', [], [['match' => 'REBOOT_SCHEDULED', 'exit_code' => 1, 'stderr' => 'no <x>']]], ['test-email', [], 'apt'],
        ];
    });
});

describe('CA certificates', function () {
    it('show how long they are valid', function (?string $until, string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($until, $user) {
            $uuid = serverOpsServer();
            if ($until !== null) {
                serverOpsAuthority($uuid, $until === 'soon' ? now()->addDays(20)->toDateTimeString() : $until);
            }
            $browser->login($user);
            $browser->visit("/server/$uuid/ca-certificate");
        });
    })->with([[null, 'owner'], ['2020-01-01 00:00:00', 'member'], ['soon', 'owner'], ['2126-01-01 00:00:00', 'owner']]);

    it('are changed', function (string $action, array $form, bool $exists = true, string $sshUser = 'root') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($action, $form, $exists, $sshUser) {
            $uuid = serverOpsServer([], ['user' => $sshUser]);
            $pair = $exists ? serverOpsAuthority($uuid) : (object) ['renewed' => serverOpsPlainCertificate()];
            $browser->login();
            if ($action === '/regenerate') {
                $browser->random([...SERVER_OPS_PEM_KEY, 'command', 'valid_until'], false);
            }
            serverOpsPost($browser, "/server/$uuid/ca-certificate$action", [...['password' => LARAVEL_GO_WEB_PASSWORD], ...array_map(fn ($value) => match ($value) {
                'renewed' => $pair->renewed, 'renewed with a chain' => "Bag Attributes\n".str_replace("\n", "\r\n", $pair->renewed).$pair->renewed, 'other' => serverOpsPlainCertificate(), default => $value,
            }, $form)]);
        });
    })->with([
        ['', ['certificateContent' => 'renewed']], ['', ['certificateContent' => 'renewed with a chain'], true, 'ubuntu'], ['', ['certificateContent' => 'other']], ['', ['certificateContent' => 'renewed'], false],
        ['', ['certificateContent' => 'x']], ['', ['certificateContent' => '']], ['', ['certificateContent' => ['x']]], ['', ['certificateContent' => 'file:///etc/passwd']], ['', ['certificateContent' => 'renewed', 'password' => 'x']],
        ['', ['certificateContent' => "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----"]],
        ['/regenerate', []], ['/regenerate', [], false, 'ubuntu'], ['/regenerate', ['password' => null]],
    ]);
});

/** A certificate that no server knows. */
function serverOpsPlainCertificate(): string
{
    static $pem;
    if ($pem === null) {
        $key = openssl_pkey_new(['private_key_type' => OPENSSL_KEYTYPE_RSA, 'private_key_bits' => 2048]);
        openssl_x509_export(openssl_csr_sign(openssl_csr_new(['commonName' => 'Other'], $key), null, $key, 90), $pem);
    }

    return $pem;
}

describe('Docker cleanup', function () {
    it('shows the cleanups', function (array $settings, bool $healthy) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($settings, $healthy) {
            $uuid = serverOpsServer([], [], $settings);
            $id = DB::table('servers')->where('uuid', $uuid)->value('id');
            foreach (['success', 'running', 'failed', 'failed', 'success'] as $i => $status) {
                DB::table('docker_cleanup_executions')->insert(['uuid' => "cleanup-$i", 'server_id' => $id, 'status' => $status, 'message' => ['done <b>', null, '', 'x', 'y'][$i], 'created_at' => '2026-01-0'.($i + 1).' 10:00:00',
                    'finished_at' => [null, null, '2026-01-04 11:02:03', '2026-01-04 10:00:07', '2026-01-05 10:03:00'][$i], 'updated_at' => '2026-01-01',
                    'cleanup_log' => [json_encode([['command' => 'docker <x>', 'output' => " \n"], ['command' => 'b', 'output' => 'out'], ['output' => null]]), null, '[]', '"x"', null][$i]]);
            }
            if ($healthy) {
                Cache::put('scheduled-job-manager:heartbeat', now()->toIso8601String(), 300);
            }
            $browser->login();
            $browser->visit("/server/$uuid/docker-cleanup");
            foreach ([[], ['selected' => 'x'], ['selected' => 999999], ...DB::table('docker_cleanup_executions')->orderBy('id')->pluck('id')->map(fn ($id) => ['selected' => $id])] as $form) {
                serverOpsPost($browser, "/server/$uuid/docker-cleanup/executions", $form);
            }
            foreach (['cleanup-0', 'cleanup-1', 'none?ui=svelte'] as $execution) {
                $browser->get("/server/$uuid/docker-cleanup/executions/$execution");
            }
        });
    })->with([[['docker_cleanup_frequency' => 'daily'], true], [['docker_cleanup_frequency' => '0 0 1 1 *', 'force_docker_cleanup' => true, 'delete_unused_volumes' => true], false], [['docker_cleanup_frequency' => 'x'], false]]);

    it('is changed', function (string $user, array $form) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $form) {
            $uuid = serverOpsServer();
            $browser->login($user);
            $browser->get("/server/$uuid/docker-cleanup?ui=svelte");
            serverOpsPost($browser, "/server/$uuid/docker-cleanup", $form);
            serverOpsPost($browser, "/server/$uuid/docker-cleanup/run");
        });
    })->with(function () {
        $form = ['forceDockerCleanup' => true, 'dockerCleanupFrequency' => 'hourly', 'dockerCleanupThreshold' => 70, 'deleteUnusedVolumes' => true, 'deleteUnusedNetworks' => '1', 'disableApplicationImageRetention' => 'on'];

        return [['owner', [...$form, 'disableApplicationImageRetention' => true]], ['owner', $form], ['owner', [...$form, 'disableApplicationImageRetention' => 0, 'dockerCleanupFrequency' => 'often']], ['owner', []],
            ['owner', [...$form, 'dockerCleanupThreshold' => '100', 'dockerCleanupFrequency' => ['x']]], ['member', $form]];
    });
});

describe('Docker images', function () {
    it('are listed and deleted', function (string $user, array $rules, array $settings = [], string $reference = 'shop:1') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $rules, $settings, $reference) {
            $uuid = serverOpsServer([], ['user' => 'ubuntu'], $settings);
            $browser->login($user);
            $browser->outside($rules);
            serverOpsPost($browser, "/server/$uuid/images/list");
            serverOpsPost($browser, "/server/$uuid/images/delete", ['reference' => $reference]);
        });
    })->with(function () {
        $rules = [
            ['match' => 'container inspect', 'stdout' => "sha256:aaaaaaaaaaaaaaaa#/web\nsha256:aaaaaaaaaaaaaaaa#/api\nbroken\n#x\n"],
            ['match' => 'image ls', 'stdout' => implode("\n", array_map(json_encode(...), [
                ['ID' => 'sha256:aaaaaaaaaaaaaaaa', 'Repository' => 'used', 'Tag' => 'latest', 'Size' => '1.25GB', 'CreatedSince' => '2 days ago', 'CreatedAt' => '2026-01-01 10:00:00 +0100 CET'],
                ['ID' => 'sha256:bbb', 'Repository' => 'shop', 'Tag' => '1', 'Size' => '512kB', 'CreatedSince' => 'x', 'CreatedAt' => 'N/A'], ['ID' => 'sha256:ccccccccccccccc', 'Repository' => '<none>', 'Tag' => '<none>', 'Size' => '12B'],
            ]))],
            ['match' => 'system df', 'stdout' => '{"Type":"Containers"}'."\n".'{"Type":"Images","Size":"2GB","Reclaimable":"1GB (50%)"}'],
        ];

        return [['owner', $rules], ['member', $rules], ['owner', $rules, [], 'used:latest'], ['owner', $rules, [], 'sha256:ccccccccccccccc'], ['owner', $rules, [], "x';id"], ['owner', $rules, [], ''], ['owner', []], ['owner', $rules, ['is_usable' => false]],
            ['owner', [['match' => 'image ls', 'stdout' => 'x']]], ['owner', [['match' => 'image rm', 'exit_code' => 1, 'stderr' => 'conflict <x>'], ...$rules]]];
    });
});
