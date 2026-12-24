<?php

use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

/** A scan of the packages of the server, with findings of three kernels. */
function hostScanOf(string $server, array $values = [], bool $findings = true): void
{
    $list = [
        ['id' => 'GHSA-aaaa-bbbb-cccc', 'aliases' => ['CVE-2026-1000', 'GHSA-aaaa-bbbb-cccc'], 'severity' => 'critical', 'package' => 'openssl', 'version' => '3.0-1', 'type' => 'deb', 'artifactId' => 'a1', 'fixedIn' => '3.0-2', 'fixState' => 'fixed', 'kev' => true, 'epss' => 0.93, 'risk' => 90.5, 'summary' => "Line | one\nTwo", 'cvssScore' => 9.8, 'title' => 'Key leak in OpenSSL'],
        ['id' => 'CVE-2026-20', 'aliases' => [], 'severity' => 'high', 'package' => 'linux-modules-6.8.0-139-generic', 'version' => '6.8.0-139.139', 'type' => 'deb', 'artifactId' => 'a2', 'fixedIn' => '6.8.0-141.141', 'fixState' => 'fixed', 'epss' => 0.2, 'summary' => '', 'cvssScore' => 7, 'title' => 'Kernel [x] problem'],
        ['id' => 'CVE-2026-9999', 'aliases' => ['X-1'], 'severity' => 'medium', 'package' => 'linux-image-6.8.0-120-generic', 'version' => '6.8.0-120.120', 'type' => 'deb', 'artifactId' => 'a3', 'fixedIn' => null, 'summary' => '=cmd', 'title' => 'Old kernel'],
        ['id' => 'CVE-2026-10000', 'aliases' => [], 'severity' => 'low', 'package' => 'linux-image-6.8.0-141-generic', 'version' => '6.8.0-141.141', 'type' => 'deb', 'artifactId' => 'a4', 'fixedIn' => '', 'epss' => 0.01, 'summary' => 'x, "y"', 'title' => 'New kernel'],
        ['id' => 'ELSA-2026-1', 'aliases' => [], 'severity' => 'unknown', 'package' => 'zlib', 'version' => '1.10', 'type' => 'deb', 'artifactId' => '', 'fixedIn' => '1.9', 'summary' => 'Zlib é', 'cvssScore' => '5.25', 'title' => ''],
        ['id' => 'CVE-2026-3', 'aliases' => ['CVE-2026-4'], 'severity' => 'high', 'package' => '-x;id', 'version' => '1', 'type' => 'rpm', 'artifactId' => 'a6', 'fixedIn' => '1.10', 'summary' => 's', 'title' => '- changelog: fix'],
    ];
    DB::table('server_host_scans')->insert(['server_id' => DB::table('servers')->where('uuid', $server)->value('id'), 'findings' => $findings ? json_encode($list) : null,
        'summary' => json_encode(['critical' => 1, 'high' => 2, 'medium' => 1, 'low' => 1, 'unknown' => 1, 'fixable' => 3, 'exploited' => 1, 'likely' => 1, 'other_kernels' => 1, 'total' => 6, 'running_kernel' => '6.8.0-139-generic']),
        'scanned_at' => '2026-01-01 10:00:00', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01', ...$values]);
}

function hostPatches(string $manager = 'apt', array $kernels = []): array
{
    return ['patch_check_result' => json_encode(['osId' => 'ubuntu', 'package_manager' => $manager, 'total_updates' => 4, 'reboot_required' => true,
        'updates' => [['package' => 'openssl', 'new_version' => '3.0-2'], ['package' => 'linux-image-generic', 'new_version' => '6.8.0-141.141', 'risk' => 'kernel'], ['package' => 'linux-headers-generic', 'new_version' => '6.8.0-141.141', 'risk' => 'kernel'], ['package' => 'linux-aws', 'new_version' => '9', 'risk' => 'kernel'], ['package' => '-x;id', 'new_version' => '2']],
        'kernels' => ['running' => '6.8.0-120-generic', 'boot' => '6.8.0-141-generic', 'installed' => [['package' => 'linux-image-6.8.0-120-generic', 'version' => '6.8.0-120.120', 'release' => '6.8.0-120-generic'],
            ['package' => 'linux-image-6.8.0-139-generic', 'version' => '6.8.0-139.139', 'release' => '6.8.0-139-generic'], ['package' => 'linux-image-6.8.0-141-generic', 'version' => '6.8.0-141.141', 'release' => '6.8.0-141-generic']], ...$kernels]])];
}

describe('server vulnerabilities', function () {
    it('have the same page for each access', function (string $user, string $server, array $settings = [], array $values = [], array $cache = [], array $scan = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $server, $settings, $values, $cache, $scan) {
            $uuid = serverOpsServer([], $values, $settings);
            $id = DB::table('servers')->where('uuid', $uuid)->value('id');
            foreach ($cache as $key => $value) {
                Cache::put("image-scan-prepare:$id$key", $value, 900);
            }
            $scan !== [] && hostScanOf($uuid, $scan === ['x'] ? [] : $scan);
            $browser->login($user);
            $browser->visit("/server/$server/security/vulnerabilities");
            $browser->get("/server/$server/security/vulnerabilities?ui=svelte");
            serverOpsPost($browser, "/servers/image-scanning/$server", method: 'GET');
            serverOpsPost($browser, "/servers/image-scanning/$server/host", method: 'GET');
            serverOpsPost($browser, "/servers/image-scanning/$server/host/export?format=ids", method: 'GET');
        });
    })->with(function () {
        $metadata = fn (int $cpus, int $memory): array => ['server_metadata' => json_encode(['cpus' => $cpus, 'memory_bytes' => $memory])];

        return [['owner', 'server-ten'], ['member', 'server-ten'], ['granted', 'server-ten'], ['guarded', 'server-ten'], ['root', 'server-ten'], ['owner', 'server-foreign'], ['owner', 'none'],
            'ready' => ['owner', 'server-ten', ['is_image_scan_enabled' => true, 'image_scan_memory_mb' => 4096, 'image_scan_cpus' => 2, 'image_rescan_days' => 0, ...hostPatches()], $metadata(1, 2 * 1024 ** 3), ['' => 'ready', ':built-at' => '2026-01-01T00:00:00Z', ':disk-used' => 1395864371], ['x']],
            'failed' => ['owner', 'server-ten', ['is_image_scan_enabled' => true, 'image_scan_cpus' => 0.5], $metadata(64, 512 * 1024 ** 2), ['' => 'failed', ':failed-step' => 'pulling', ':disk-used' => 0], ['error_code' => 'timeout', 'error_context' => json_encode(['step' => 'grype', 'detail' => 'x <b>'])]],
            'empty' => ['owner', 'server-ten', ['is_usable' => false, 'is_image_scan_enabled' => true], $metadata(0, 0), [':disk-used' => 0], ['error_code' => 'disk_space', 'error_context' => json_encode(['n' => 3]), 'summary' => null, 'findings' => null, 'scanned_at' => null, 'eol' => json_encode(['name' => 'Debian', 'version' => 10]), 'findings_truncated' => true]]];
    });

    it('explain a failed scan', function (string $code, ?array $context = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($code, $context) {
            $uuid = serverOpsServer();
            hostScanOf($uuid, ['error_code' => $code, 'error_context' => $context === null ? null : json_encode($context)], false);
            $browser->login();
            serverOpsPost($browser, "/servers/image-scanning/$uuid/host", method: 'GET');
        });
    })->with([['disk_space'], ['db_too_old', ['n' => 9]], ['db_too_old'], ['db_missing'], ['timeout'], ['timeout', ['step' => 'db-status']], ['timeout', ['step' => 'save']], ['timeout', ['step' => 'sbom']], ['out_of_memory'], ['lock_busy'], ['registry_auth'], ['build_server_off'],
        ['scanning_off'], ['custom_command'], ['image_missing'], ['pull_failed'], ['truncated'], ['no_package_database'], ['unknown', ['detail' => 'x']]]);

    it('are listed', function (string $query, array $patches = [], array $scan = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($query, $patches, $scan) {
            $uuid = serverOpsServer([], ['name' => 'Node | 10'], $patches);
            hostScanOf($uuid, $scan);
            $browser->login();
            serverOpsPost($browser, "/servers/image-scanning/$uuid/host?$query", method: 'GET');
            foreach (['markdown', 'ids', 'csv', 'json', 'x'] as $format) {
                $browser->get("/servers/image-scanning/$uuid/host/export?format=$format&$query", ['Accept' => 'application/json']);
            }
        });
    })->with(fn () => [
        [''], ['', hostPatches()], ['showOtherKernels=1', hostPatches()], ['showOtherKernels=true&sortBy=vulnerability_asc', hostPatches('dnf')], ['showOtherKernels=1&sortBy=vulnerability_desc'], ['showOtherKernels=1&sortBy=package_asc'], ['showOtherKernels=1&sortBy=fixed_asc'], ['showOtherKernels=1&sortBy=fixed_desc'],
        ['showOtherKernels=1&sortBy=severity_desc'], ['sortBy=severity_up'], ['sortBy=x_asc'], ['search=%20cve-2026-1%20'], ['search=nothing'], ['perPage=2&page=2'], ['perPage=2&page=99'], ['perPage=500&page=-1'], ['perPage=0&page=x'], ['perPage=-1'],
        ['', hostPatches('pacman')], ['', hostPatches('apt', ['boot' => null])], ['', hostPatches('apt', ['boot' => '6.8.0-139-generic'])], ['showOtherKernels=1', hostPatches('apt'), ['summary' => json_encode(['total' => 1])]], ['', hostPatches('apt', ['installed' => []])],
    ]);

    it('run actions', function (string $action, array $form, array $settings = [], array $values = [], array $ssh = [], ?string $lock = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($action, $form, $settings, $values, $ssh, $lock) {
            $uuid = serverOpsServer([], $values, $settings);
            hostScanOf($uuid);
            $id = DB::table('servers')->where('uuid', $uuid)->value('id');
            Cache::put("image-scan-prepare:$id", 'ready', 900);
            $lock !== null && Cache::lock("image-scan:$id", 900)->get();
            $browser->random(["server-host-scan-running:$id", 'type_uuid', 'update_id'], false);
            $browser->login();
            $browser->outside($ssh);
            serverOpsPost($browser, "/servers/image-scanning/$uuid/$action", $form);
        });
    })->with(function () {
        $on = ['is_image_scan_enabled' => true];
        $moved = ['server_metadata' => json_encode(['transfer' => ['status' => 'transferred']])];
        $known = ['server_metadata' => json_encode(['cpus' => 2, 'memory_bytes' => 4 * 1024 ** 3])];

        return [['enable', []], ['enable', [], $on], ['enable', [], [], $moved], ['disable', [], $on], ['disable', [], $on, $moved], ['prepare', [], $on], ['prepare', []], ['prepare', [], $on, $moved],
            ['delete-data', [], $on, ['user' => 'ubuntu']], ['delete-data', [], $on, $moved], 'locked' => ['delete-data', [], $on, [], [], 'locked'], 'failed' => ['delete-data', [], $on, [], [['match' => 'docker volume rm', 'exit_code' => 255, 'stderr' => 'no <x>']]],
            ['limit', ['field' => 'scannerMemoryMb', 'value' => '2048'], $on, $known], ['limit', ['field' => 'scannerMemoryMb', 'value' => '8192'], $on, $known], ['limit', ['field' => 'scannerMemoryMb', 'value' => 1024], $on], ['limit', ['field' => 'scannerSyftTimeout', 'value' => '1200']],
            ['limit', ['field' => 'scannerGrypeTimeout', 'value' => '5']], ['limit', ['field' => 'scannerCpus', 'value' => '0.5'], $on, $known], ['limit', ['field' => 'scannerCpus', 'value' => '4'], $on, $known], ['limit', ['field' => 'rescanDays', 'value' => '0']], ['limit', ['field' => 'rescanDays', 'value' => '14'], $on],
            ['limit', ['field' => 'rescanDays']], ['limit', ['field' => 'rescanDays', 'value' => ['1']]], ['limit', ['field' => 'x', 'value' => '1']], ['limit', []], ['limit', ['field' => 'rescanDays', 'value' => '1'], $on, $moved],
            ['host/scan', [], $on], ['host/scan', []], ['host/scan', [], $on, $moved], ['host/scan', [], [...$on, 'is_usable' => false]],
            ['host/update-package', ['package' => 'openssl'], hostPatches(), ['user' => 'ubuntu']], ['host/update-package', ['package' => 'linux-modules-6.8.0-139-generic'], hostPatches()], ['host/update-package', ['package' => '-x;id'], hostPatches()], ['host/update-package', ['package' => 'zlib'], hostPatches()],
            ['host/update-package', ['package' => 'curl'], hostPatches()], ['host/update-package', [], hostPatches()], ['host/update-package', ['package' => ['x']], hostPatches()], ['host/update-package', ['package' => 'openssl'], hostPatches(), $moved], ['host/update-package', ['package' => 'openssl'], hostPatches('pacman')], ['host/update-package', ['package' => 'openssl'], [...hostPatches(), 'is_usable' => false]]];
    });

    it('refuse other users', function (string $user, string $server) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $server) {
            serverOpsServer();
            $browser->login($user);
            foreach (['enable', 'disable', 'prepare', 'delete-data', 'limit', 'host/scan', 'host/update-package'] as $action) {
                serverOpsPost($browser, "/servers/image-scanning/$server/$action", ['field' => 'rescanDays', 'value' => '1', 'package' => 'openssl']);
            }
        });
    })->with([['member', 'server-ten'], ['granted', 'server-ten'], ['owner', 'server-foreign'], ['owner', 'none']]);
});
