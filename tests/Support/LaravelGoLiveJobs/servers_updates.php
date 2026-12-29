<?php

use App\Jobs\ServerAutoSecurityUpdatesCheckJob;
use App\Jobs\ServerPatchCheckJob;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use Illuminate\Cache\RateLimiter;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Facade;

$settings = fn (int $server, array $values) => DB::table('server_settings')->where('server_id', $server)->update($values);

$on = fn (string $job, int $server, array $case = []): array => [
    ...$case,
    'job' => $job,
    'args' => ['server' => ['model' => 'Server', 'id' => $server]] + ($case['args'] ?? []),
    'outcome' => 'done',
    'cache' => ["server-patch-check-running:server-$server"],
    'before' => function () use ($case, $server) {
        Cache::flush();
        // The limiter of the notifications keeps the store of its first use.
        app()->forgetInstance(RateLimiter::class);
        Facade::clearResolvedInstance(RateLimiter::class);
        Cache::put("server-patch-check-running:server-$server", true, 900);
        ($case['before'] ?? fn () => null)();
    },
];

$say = fn (string $match, string $stdout): array => ['match' => $match, 'stdout' => $stdout];
$fail = fn (string $match, string $stderr = 'E: Could not get lock', int $code = 100): array => ['match' => $match, 'exit_code' => $code, 'stderr' => $stderr];
$os = fn (string $id): array => $say('cat /etc/os-release', "NAME=\"Some Linux\"\nVERSION_ID=\"1\"\nID=$id\nID_LIKE=\"rhel fedora\"\n");

/** The replies of each package manager. A reply that a case puts in front of them wins. */
$apt = [
    $say('RUNNING|', "RUNNING|6.8.0-45-generic\nKERNEL|linux-image-6.8.0-45-generic|6.8.0-45.45\nKERNEL|linux-image-6.8.0-9-generic|6.8.0-9.9\nKERNEL|linux-image-6.8.0-100-generic|6.8.0-100.100\nBOOT|newest\n"),
    $say('REBOOT=yes', "REBOOT=yes\n"),
    $say('apt list --upgradable', implode("\n", [
        'Listing... Done',
        'docker-ce/jammy 5:27.3.1-1 amd64 [upgradable from: 5:27.0.3-1]',
        'openssl/jammy-updates,jammy-security 3.0.2-0ubuntu1.18 amd64 [upgradable from: 3.0.2-0ubuntu1.17]',
        'linux-image-generic/jammy-updates 5.15.0.122.122 amd64 [upgradable from: 5.15.0.121.121]',
        'systemd/jammy-updates 249.11-0ubuntu3.13 amd64 [upgradable from: 249.11-0ubuntu3.12]',
        'nginx/jammy-security 1.18.0-6ubuntu14.5 all [upgradable from: 1.18.0-6ubuntu14.4]',
        'curl/jammy-updates 7.81.0-1ubuntu1.18 amd64 [upgradable from: 7.81.0-1ubuntu1.17]',
        'N: There is 1 additional version.',
    ])),
    $say('apt-mark showhold', "nginx:amd64\n"),
    $say('Always-Include-Phased-Updates', "Inst docker-ce [1] (2)\nInst openssl:amd64 [1] (2)\nInst linux-image-generic [1]\nInst systemd [1]\nInst curl [1]\n5 upgraded, 0 newly installed\n"),
    $say('--with-new-pkgs upgrade', "Inst docker-ce [1] (2)\nInst openssl:amd64 [1] (2)\nInst linux-image-generic [1]\nInst curl [1]\n4 upgraded, 0 newly installed\n"),
];
$dnf = [
    $say('RUNNING|', "RUNNING|5.14.0-427.el9.x86_64\nKERNEL|kernel-core|5.14.0-427.el9|x86_64\nKERNEL|kernel-core|5.14.0-503.el9|x86_64\nBOOT|5.14.0-503.el9.x86_64\n"),
    $say('REBOOT=yes', "REBOOT=no\n"),
    $say('CURRENT|', "CURRENT|2023.6.20250115\nLATEST|2023.7.20250203\n"),
    $say('dnf repoquery', "kernel x86_64 0:5.14.0-503.el9 baseos\nopenssl-libs x86_64 1:3.2.2-6.el9 baseos\nglibc-langpack-en x86_64 0:2.34-125.el9 baseos\nvim-minimal aarch64 2:8.2-21.el9 appstream\nkernel x86_64 0:5.14.0-504.el9 baseos\nLast metadata expiration check done today here\n"),
    $say('rpm -qa --qf "%{NAME} %{ARCH}', "kernel x86_64 5.14.0-427.el9\nopenssl-libs x86_64 3.0.7-27.el9\nglibc-langpack-en x86_64 2.34-100.el9\n"),
    $say('updateinfo list', "RHSA-2024:9333 Moderate/Sec. openssl-libs-1:3.2.2-6.el9.x86_64\nRHSA-2024:9334 Important/Sec. kernel-5.14.0-503.el9.x86_64\n"),
];
$zypper = [
    $say('zypper -tx list-updates', <<<'XML'
        <?xml version='1.0'?>
        <stream>
        <message type="info">Loading repository data...</message>
        <update-status version="0.6">
        <update-list>
        <update kind="package" name="docker" edition="27.1-1.1" arch="x86_64" edition-old="26.1-1.1"><summary>The &amp; engine</summary><description>Line one
        line two</description><license/><source url="http://download.example.com/oss" alias="repo-oss"/></update>
        <update kind="package" name="libopenssl3" edition="3.1.4-2" arch="x86_64"><summary/><source url="http://a" alias="repo-sle"/><source url="http://b" alias="other"/></update>
        </update-list>
        </update-status>
        </stream>
        XML),
    $say('patch --dry-run', '<stream><install-summary><to-upgrade><solvable type="patch" kind="patch" name="docker"/><solvable kind="package" name="libopenssl3" edition="3.1.4-2"/></to-upgrade></install-summary></stream>'),
];
$pacman = [$say('checkupdates', "linux 6.10.1.arch1-1 -> 6.10.2.arch1-1\nzlib 1:1.3.1-1 -> 1:1.3.1-2\n:: some warning\n0\n")];
$apk = [
    $say('apk list --upgradable', "musl-1.2.5-r1 x86_64 {musl} (MIT) [upgradable from: musl-1.2.5-r0]\nca-certificates-bundle-20240705-r0 x86_64 {ca-certificates} (MPL-2.0 AND MIT) [upgradable from: ca-certificates-bundle-20240226-r0]\nWARNING: opening a repository\n"),
    $say('apk upgrade -s', "(1/1) Upgrading musl (1.2.5-r0 -> 1.2.5-r1)\nOK: 8 MiB in 15 packages\n"),
];
$enabled = fn (int $server, string $time = '04:30') => $settings($server, ['is_auto_security_updates_enabled' => true, 'auto_security_updates_time' => $time]);

$managed = fn (int $server, string $manager, ?array $run) => $settings($server, [
    'is_auto_security_updates_enabled' => true,
    'patch_check_result' => json_encode(['osId' => 'x', 'package_manager' => $manager]),
    'auto_security_updates_last_run' => $run === null ? null : json_encode($run),
]);
$aptLog = fn (string ...$lines): array => $say('unattended-upgrades.log', implode("\n", ['2026-03-03 04:00:00,100 INFO Starting unattended upgrades script', ...$lines]));
$installed = ['2026-03-03 04:00:03,000 INFO Packages that will be upgraded: openssl  libssl3 openssl', '2026-03-03 04:00:09,000 INFO All upgrades installed'];
$dnfRun = fn (string $state, string $result, string ...$lines): array => $say('dnf-automatic.service', implode("\n", ['RUN=Tue 2026-03-03 04:00:00 UTC', "STATE=$state", "RESULT=$result", ...$lines, 'REBOOT=no']));
$security = fn (array $replies, Closure $before, int $server = 1): array => $on(ServerAutoSecurityUpdatesCheckJob::class, $server, ['ssh' => $replies, 'before' => $before]);

return [
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0]);
        $team = Team::factory()->create(['id' => 0]);
        $team->webhookNotificationSettings->update([
            'webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/root',
            'server_patch_webhook_notifications' => true,
        ]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        // 1 has a non-root user.
        foreach (['root', 'deploy'] as $id => $user) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'name' => "server $id", 'team_id' => 0, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
        }
        $hostKey = 'ssh-ed25519 '.base64_encode(pack('N', 11).'ssh-ed25519'.pack('N', 32).str_pad('first', 32, 'x'));
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false, 'ssh_host_key' => $hostKey, 'server_role' => 'deployment']);
    },

    'cases' => [
        'patches of apt with held, phased and security updates' => $on(ServerPatchCheckJob::class, 0, ['ssh' => [$os('ubuntu'), ...$apt]]),
        'patches of apt with a non-root user' => $on(ServerPatchCheckJob::class, 1, ['ssh' => [$os('pop'), ...$apt]]),
        'patches of apt without a complete simulation' => $on(ServerPatchCheckJob::class, 1, ['ssh' => [$os('debian'), $fail('apt-mark showhold'), $say('Always-Include-Phased-Updates', "Inst systemd [1]\n"), $say('REBOOT=yes', ''), $say('RUNNING|', "BOOT|newest\n"), ...$apt]]),
        'patches of an up-to-date server' => $on(ServerPatchCheckJob::class, 1, ['ssh' => [$os('raspbian'), $say('apt list', "Listing...\n"), ...$apt]]),
        'patches of dnf with a non-root user' => $on(ServerPatchCheckJob::class, 1, ['ssh' => [$os('"rocky"'), ...$dnf]]),
        'patches of Amazon Linux with a newer release' => $on(ServerPatchCheckJob::class, 0, ['ssh' => [$os('"amzn"'), ...$dnf]]),
        'patches of the newest Amazon Linux' => $on(ServerPatchCheckJob::class, 0, ['ssh' => [$os('"amzn"'), $say('CURRENT|', "CURRENT|2023.7.20250203\nLATEST|\n"), ...$dnf]]),
        'patches of zypper with a non-root user' => $on(ServerPatchCheckJob::class, 1, ['ssh' => [$os('"opensuse-leap"'), ...$zypper]]),
        'patches of zypper without output' => $on(ServerPatchCheckJob::class, 0, ['ssh' => [$os('sles')]]),
        'patches of zypper with a message instead of XML' => $on(ServerPatchCheckJob::class, 0, ['ssh' => [$os('sles'), $say('zypper -tx', "\n\nSystem management is locked by <1234>.\n")]]),
        // The parsers of PHP and Go describe the same error with other words.
        'patches of zypper with broken XML' => $on(ServerPatchCheckJob::class, 0, ['ssh' => [$os('sles'), $say('zypper -tx', '<stream><update-list>')], 'runtimes' => ['go'],
            'check' => fn (array $result) => expect(json_encode($result['rows']['server_settings']))->toContain('Error parsing zypper output: ')]),
        'patches of pacman' => $on(ServerPatchCheckJob::class, 1, ['ssh' => [$os('manjaro-arm'), ...$pacman]]),
        'patches of apk' => $on(ServerPatchCheckJob::class, 1, ['ssh' => [$os('alpine'), ...$apk]]),
        'patches of apk with a failed simulation' => $on(ServerPatchCheckJob::class, 0, ['ssh' => [$os('alpine'), $say('apk upgrade -s', "ERROR: unable to select packages\n"), ...$apk]]),
        'patches of an unknown system' => $on(ServerPatchCheckJob::class, 0, ['ssh' => [$os('void')]]),
        'patches without an ID in os-release' => $on(ServerPatchCheckJob::class, 0, ['ssh' => [$say('cat /etc/os-release', "NAME=x\n")]]),
        'patches without os-release' => $on(ServerPatchCheckJob::class, 1, ['ssh' => [$fail('cat /etc/os-release', 'cat: no such file', 1)]]),
        'patches when the package manager is locked' => $on(ServerPatchCheckJob::class, 1, ['ssh' => [$os('ubuntu'), $fail('apt-get update')]]),
        'patches that failed again send nothing' => $on(ServerPatchCheckJob::class, 1, ['ssh' => [$os('ubuntu'), $fail('apt-get update')], 'before' => fn () => $settings(1, ['patch_check_error' => 'before'])]),
        'patches that work again clear the error' => $on(ServerPatchCheckJob::class, 1, ['ssh' => [$os('ubuntu'), ...$apt], 'before' => fn () => $settings(1, ['patch_check_error' => 'before'])]),
        'patches when the connection fails' => $on(ServerPatchCheckJob::class, 1, ['ssh' => [['match' => '', 'exit_code' => 255, 'stderr' => 'ssh: connect to host 192.0.2.11 port 22: Connection refused']]]),
        'manual patch check sends no notification' => $on(ServerPatchCheckJob::class, 1, ['args' => ['manual' => true], 'ssh' => [$os('ubuntu'), ...$apt]]),
        'manual patch check that fails' => $on(ServerPatchCheckJob::class, 1, ['args' => ['manual' => true], 'ssh' => [$os('ubuntu'), $fail('apt-get update')]]),
        'patches of an unusable server' => $on(ServerPatchCheckJob::class, 1, ['before' => fn () => $settings(1, ['is_usable' => false])]),
        'manual patch check of an unusable server' => $on(ServerPatchCheckJob::class, 1, ['args' => ['manual' => true], 'before' => fn () => $settings(1, ['is_usable' => false])]),
        'patches of a transferred server' => $on(ServerPatchCheckJob::class, 1, ['args' => ['manual' => true], 'before' => fn () => DB::table('servers')->where('id', 1)->update(['server_metadata' => json_encode(['transfer' => ['status' => 'transferred']])])]),

        'patches configure the automatic updates of apt again' => $on(ServerPatchCheckJob::class, 1, ['ssh' => [$os('ubuntu'), $say('CONFIGURED=yes', "CONFIGURED=no\n"), ...$apt], 'before' => fn () => $enabled(1)]),
        'patches configure the automatic updates of dnf again' => $on(ServerPatchCheckJob::class, 1, ['ssh' => [$os('rocky'), $say('CONFIGURED=yes', "CONFIGURED=no\n"), ...$dnf], 'before' => fn () => $enabled(1, '23:05')]),
        'patches with configured automatic updates' => $on(ServerPatchCheckJob::class, 0, ['ssh' => [$os('ubuntu'), $say('CONFIGURED=yes', "CONFIGURED=yes\n"), ...$apt], 'before' => fn () => $enabled(0)]),
        'patches when the configuration fails' => $on(ServerPatchCheckJob::class, 1, ['ssh' => [$os('ubuntu'), $say('CONFIGURED=yes', ''), $fail('systemctl daemon-reload'), ...$apt], 'before' => fn () => $enabled(1)]),
        'patches with an invalid time of the automatic updates' => $on(ServerPatchCheckJob::class, 1, ['ssh' => [$os('ubuntu'), ...$apt], 'before' => fn () => $enabled(1, '24:00')]),
        'patches with only security updates and automatic updates' => $on(ServerPatchCheckJob::class, 1, ['ssh' => [$os('ubuntu'), $say('CONFIGURED=yes', 'CONFIGURED=yes'), $say('apt list', "openssl/jammy-security 2 amd64 [upgradable from: 1]\n"), ...$apt], 'before' => fn () => $enabled(1)]),
        'patches of pacman with automatic updates' => $on(ServerPatchCheckJob::class, 1, ['ssh' => [$os('arch'), ...$pacman], 'before' => fn () => $enabled(1)]),

        'first security run is only saved' => $security([$aptLog(...$installed)], fn () => $managed(1, 'apt', null)),
        'no security run yet is saved as empty' => $security([], fn () => $managed(1, 'apt', null)),
        'security run of apt with packages' => $security([$aptLog(...$installed, ...['REBOOT=yes'])], fn () => $managed(1, 'apt', [])),
        'security run of apt as root' => $security([$aptLog(...$installed)], fn () => $managed(0, 'apt', ['started_at' => '2026-03-02 04:00:00']), 0),
        'security run that is known' => $security([$aptLog(...$installed)], fn () => $managed(1, 'apt', ['started_at' => '2026-03-03 04:00:00'])),
        'security run that is not finished' => $security([$aptLog($installed[0])], fn () => $managed(1, 'apt', [])),
        'security run of apt without packages' => $security([$aptLog('2026-03-03 04:00:02,000 INFO No packages found that can be upgraded unattended and no pending auto-removals')], fn () => $managed(1, 'apt', [])),
        'security run of apt that failed' => $security([$aptLog('2026-03-03 04:00:02,000 ERROR Cache has broken packages, exiting', '2026-03-03 04:00:02,000 CRITICAL stop')], fn () => $managed(1, 'apt', [])),
        'last of two security runs' => $security([$aptLog(...$installed, ...['2026-03-04 04:00:00,000 INFO Starting unattended upgrades script', '2026-03-04 04:00:01,000 INFO Packages that will be upgraded: curl', '2026-03-04 04:00:02,000 INFO All upgrades installed'])], fn () => $managed(1, 'apt', [])),
        'security run of dnf with packages' => $security([$dnfRun('inactive', 'success', 'FINISHED=yes', 'PKG=openssl', 'PKG=openssl', 'PKG=', 'PKG=vim', 'ERROR=ignored')], fn () => $managed(1, 'dnf', [])),
        'security run of dnf that failed' => $security([$dnfRun('failed', 'exit-code', 'FINISHED=yes', 'ERROR=Error: Failed to download metadata', 'ERROR=')], fn () => $managed(1, 'dnf', [])),
        'security run of dnf that still runs' => $security([$dnfRun('activating', 'success', 'FINISHED=yes')], fn () => $managed(1, 'dnf', [])),
        'security run that cannot be read' => $security([$fail('unattended-upgrades.log')], fn () => $managed(1, 'apt', null)),
        'security run of an unsupported system' => $security([], fn () => $managed(1, 'apk', null)),
        'security run while it is off' => $security([], function () use ($managed, $settings) {
            $managed(1, 'apt', null);
            $settings(1, ['is_auto_security_updates_enabled' => false]);
        }),
        'security run of an unusable server' => $security([], function () use ($managed, $settings) {
            $managed(1, 'apt', null);
            $settings(1, ['is_usable' => false]);
        }),
    ],
];
