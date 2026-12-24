<?php

use App\Jobs\PrepareImageScannerJob;
use App\Jobs\ScanHostPackagesJob;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

$server = fn (int $id): array => ['server' => ['model' => 'Server', 'id' => $id]];
$json = fn (mixed $value): string => json_encode($value, JSON_UNESCAPED_SLASHES);
// Every run has a random ID, and the lock mark of the database update is a boolean in PHP.
$runId = fn (array $result): array => json_decode(preg_replace(['/coolify-scan-[a-z0-9]{24}/', '/tmp-[a-z0-9]{24}/'], ['coolify-scan-RUN', 'tmp-RUN'], json_encode(
    isset($result['cache']['image-scan:db-update-tried:1']) ? array_replace_recursive($result, ['cache' => ['image-scan:db-update-tried:1' => [(bool) $result['cache']['image-scan:db-update-tried:1'][0]]]]) : $result
)), true);
$scan = fn (string $class, int $id, array $ssh, array $more = []): array => ['job' => $class, 'args' => $server($id), 'ssh' => $ssh, 'normalize' => $runId, 'outcome' => 'done', ...$more];

$pulled = fn (array $codes = []): array => ['match' => 'coolify-scan-exit pull-syft', 'stdout' => implode("\n", array_map(fn ($step, $code) => "coolify-scan-exit $step $code", array_keys($all = $codes + ['pull-syft' => 0, 'pull-grype' => 0, 'pull-regctl' => 0, 'db-volume' => 0]), $all))];
$update = fn (int $code = 0): array => ['match' => 'coolify-scan-exit db-update', 'stdout' => "coolify-scan-exit db-volume 0\ncoolify-scan-exit db-update $code"];
$report = fn (string $built, bool $valid = true): string => "coolify-scan-exit db-status 0 180\r\ncoolify-scan-payload\n".json_encode(['schemaVersion' => 'v6', 'built' => $built, 'valid' => $valid], JSON_PRETTY_PRINT);
$status = fn (string ...$outputs): array => ['match' => 'coolify-scan-exit db-status', 'sequence' => array_map(fn (string $output): array => ['stdout' => $output], $outputs)];
$usage = ['match' => 'coolify-scan-exit disk-db', 'stdout' => "coolify-scan-exit disk-db 0 1500\ncoolify-scan-exit disk-sboms 0 70"];
$fresh = $status($report('2026-03-03T06:30:00Z'));
$size = ['match' => 'packages-size', 'stdout' => 'coolify-scan-exit packages-size 0 204800'];
$free = fn (string $bytes = '107374182400 107374182400'): array => ['match' => 'df -P', 'stdout' => $bytes];
$sbom = fn (string $markers = "coolify-scan-exit copy 0\ncoolify-scan-exit sbom 0"): array => ['match' => 'dir:/in/host', 'stdout' => $markers];
$grype = fn (string $payload, ?string $markers = null): array => ['match' => 'coolify-scan-exit grype', 'stdout' => ($markers ?? 'coolify-scan-exit grype 0 '.strlen($payload))."\ncoolify-scan-payload\n$payload"];
$kernel = fn (string $release): array => ['match' => 'uname -r', 'stdout' => "$release\n"];
$fixture = fn (string ...$names): string => implode("\n", array_map(fn (string $name): string => file_get_contents(__DIR__."/../../Fixtures/image-scan/$name.ndjson"), $names));
$row = fn (string $id, array $more = []): string => json_encode(['id' => $id, 'sev' => 'High', 'pkg' => 'openssl', 'ver' => '3.0.1', 'type' => 'deb', 'art' => 'a1', 'fix' => 'fixed', 'fixv' => ['3.0.2'], 'rel' => [], 'ns' => 'debian:distro:debian:13', 'mt' => 'exact-direct-match', 'risk' => 1.5, 'desc' => 'A flaw was found in the parser of the package.', ...$more]);
$descriptions = [
    'Issue summary: a flaw in `foo` and **bar baz** lets __an attacker__ read memory, e.g. Keys. Then more.',
    "[1.0.9-10.0.1] - Fix a bug in the old parser [Orabug: 123]\n- Other entry",
    'See [the advisory](https://example.com/a) (https://example.com/b) or https://example.com/c. Users must update now.',
    'too short', '', '- Resolves: a changelog entry with many words in it', '# Heading of a text with five words', '> quoted text with some more words here',
    'A very long description with many words that goes on and on without a full stop so that the title must be cut at a word, and more follows after that',
    "Multi\nline\ttext\u{00A0}with \u{202E}hidden\u{0007} characters? Yes. No", 'my www.example.com and awww.example.com are two names here! Ok', '~~old~~ snake_case_name **not closed and __one__ word', 'i.e. This is not the end of the sentence. The end',
    'Überlauf im Dekoder führt zu Schäden für Benutzer. Äpfel', 'xi.e. This one ends the sentence of the text', '**** `` ` ** ** text with ** odd marks **a** and **b**',
];
$odd = implode("\n", [
    '{"eol":{"name":"debian","version":"9"}}', 'not json', '[1,2]', '{"id":"bad id"}', '{"id":5}',
    ...array_map(fn (int $i, string $text): string => $row('CVE-2025-'.(1000 + $i), ['desc' => $text, 'risk' => $i]), array_keys($descriptions), $descriptions),
    ...array_map(fn (int $i, string $text): string => $row('GHSA-aaaa-'.$i, ['desc' => 'short', 'rdesc' => $text, 'rel' => ['CVE-2025-'.(2000 + $i), 'CVE-2025-'.(2000 + $i), 7]]), array_keys($descriptions), $descriptions),
    $row('CVE-2025-1', ['sev' => 'Negligible', 'kev' => true, 'epss' => '0.5']), $row('CVE-2025-2', ['sev' => 'Medium', 'epss' => 0.1]), $row('CVE-2025-3', ['sev' => 'Medium', 'epss' => 0.09]),
    $row('CVE-2025-4', ['sev' => 'weird', 'epss' => 0.2, 'cvss' => [['source' => 'vendor', 'version' => '3.1', 'score' => 7], ['source' => 'nvd@nist.gov', 'version' => '4.0', 'score' => 9]]]),
    $row('CVE-2025-5', ['sev' => 'Low', 'epss' => 0.2, 'rcvss' => [['source' => 'nvd@nist.gov', 'version' => '3.1', 'score' => 8.1], ['source' => 'nvd@nist.gov', 'version' => '2.0', 'score' => 10]]]),
    $row('CVE-2025-6', ['ns' => 'nvd:cpe']), $row('CVE-2025-7', ['ns' => 'nvd:cpe', 'type' => 'python', 'fixv' => [], 'sugg' => '']), $row('CVE-2025-8', ['fix' => 'not-fixed', 'pkg' => str_repeat('é', 300)]),
    $row('CVE-2025-9', ['pkg' => 'linux-image-6.8.0-139-generic', 'kev' => true]), $row('CVE-2025-10', ['pkg' => 'linux-image-6.8.0-140-generic']), $row('CVE-2025-11', ['pkg' => 'linux-libc-dev']),
    $row('CVE-2025-12', ['pkg' => 'kernel-core', 'ver' => '0:6.4.0-1.el9']),
]);
$many = implode("\n", array_map(fn (int $i): string => $row('CVE-2024-'.(10000 + $i), ['risk' => $i % 7]), range(1, 520)));
$stored = fn (int $id) => fn () => DB::table('server_host_scans')->insert(['server_id' => $id, 'findings' => '[{"id":"CVE-2024-0001"}]', 'summary' => '{"total":1}', 'findings_truncated' => false, 'scanned_at' => '2026-02-01 00:00:00', 'created_at' => '2026-02-01 00:00:00', 'updated_at' => '2026-02-01 00:00:00']);
$prepareKeys = fn (int $id): array => ["image-scan-prepare:$id", "image-scan-prepare:$id:failed-step", "image-scan-prepare:$id:built-at", "image-scan-prepare:$id:disk-used"];
$prepare = fn (int $id, array $ssh, array $more = []): array => $scan(PrepareImageScannerJob::class, $id, $ssh, ['cache' => $prepareKeys($id), ...$more]);
$state = fn (?string $state, ?string $step = null) => fn (array $result) => expect([$result['cache']['image-scan-prepare:0'][0], $result['cache']['image-scan-prepare:0:failed-step'][0]])->toBe([$state, $step]);
$host = fn (int $id, array $ssh, array $more = []): array => $scan(ScanHostPackagesJob::class, $id, $ssh, ['cache' => ["server-host-scan-running:$id", "image-scan:db-update-tried:$id", "image-scan-prepare:$id:built-at"], ...$more]);
$error = fn (string $code) => fn (array $result) => expect(json_encode($result['rows']['server_host_scans'] ?? null))->toContain('"'.$code.'"')->and(json_encode($result['queued']))->toContain('ServerPatchCheckFinished');

return [
    // These jobs must change nothing.
    'idle' => [
        'does not prepare a server without image scanning',
        'does not prepare a server that moved away',
    ],
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.example.com']);
        Team::factory()->create(['id' => 0]);
        $key = PrivateKey::factory()->create(['team_id' => 0]);
        foreach ([0 => 'root', 1 => 'deploy', 2 => 'root', 3 => 'root', 4 => 'root'] as $id => $user) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'name' => "server-$id", 'team_id' => 0, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false, 'is_image_scan_enabled' => true]);
        DB::table('server_settings')->where('server_id', 1)->update(['image_scan_syft_timeout' => 1200, 'image_scan_grype_timeout' => 7200, 'image_scan_memory_mb' => 4096, 'image_scan_cpus' => 4]);
        DB::table('servers')->where('id', 1)->update(['server_metadata' => '{"cpus": 3, "memory_bytes": 8589934592}']);
        DB::table('server_settings')->where('server_id', 2)->update(['is_image_scan_enabled' => false]);
        DB::table('server_settings')->where('server_id', 3)->update(['is_usable' => false]);
        DB::table('servers')->where('id', 4)->update(['server_metadata' => '{"transfer": {"status": "transferred"}}']);
    },

    'cases' => [
        'prepares the scanner' => $prepare(0, [$pulled(), $update(), $fresh, $usage], [
            'before' => fn () => Cache::put('image-scan-prepare:0:failed-step', 'pulling', 600),
            'check' => fn (array $result) => expect($result['cache']['image-scan-prepare:0:built-at'][0])->toBe('2026-03-03T06:30:00Z')->and($result['cache']['image-scan-prepare:0:disk-used'][0])->toEqual(1570)
                ->and($result['cache']['image-scan-prepare:0'][0])->toBe('ready')->and($result['cache']['image-scan-prepare:0:failed-step'][0])->toBeNull()
                ->and(json_encode($result['queued']))->toContain('ImageScanUpdated')->and(json_encode($result['outside']['ssh']))->toContain('docker pull', 'grype-db'),
        ]),
        'prepares the scanner with sudo, own limits and images of ghcr.io' => $prepare(1, [$pulled(), $update(), $status($report('2026-03-03T06:30:00+02:00', false))], [
            'before' => fn () => InstanceSettings::query()->update(['docker_registry_url' => 'ghcr.io']),
            'check' => fn (array $result) => expect($result['cache']['image-scan-prepare:1:built-at'][0])->toBeNull()->and(json_encode($result['outside']['ssh'], JSON_UNESCAPED_SLASHES))->toContain('ghcr.io/anchore/syft@', '--cpus 2 --memory 4096m', 'timeout -k 10 3600 ', 'sudo '),
        ]),
        'reports a scanner image that cannot be pulled' => $prepare(0, [$pulled(['pull-grype' => 1])], ['check' => $state('failed', 'pulling')]),
        'reports a database volume that cannot be created' => $prepare(0, [$pulled(['db-volume' => 125])], ['check' => $state('failed', 'setup')]),
        'reports a server without a connection' => $prepare(0, [['match' => '', 'stderr' => 'Permission denied', 'exit_code' => 255]], ['check' => $state('failed', 'connection')]),
        'reports a failed database update' => $prepare(0, [$pulled(), $update(124)], ['check' => $state('failed', 'updating_database')]),
        'waits for a scan of the server' => $prepare(0, [], ['before' => fn () => Cache::lock('image-scan:0', 600)->get(), 'outcome' => 'retried', 'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])]),
        'waits for a deployment that needs the scanner' => $prepare(0, [], ['before' => fn () => Cache::put('image-scan:gate-waiting:0', true, 600), 'outcome' => 'retried']),
        'does not prepare a server without image scanning' => $prepare(2, [], ['check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])->and($result['queued'])->toBe([])]),
        'does not prepare a server that moved away' => $prepare(4, [], ['check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])]),
        'fails for a server that is gone' => $prepare(99, [], ['outcome' => 'failed', 'runtimes' => ['go'], 'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])]),

        'scans the packages of a server' => $host(0, [$fresh, $size, $free(), $sbom(), $grype($fixture('grype-host')), $kernel('6.12.1-amd64')], [
            'before' => fn () => Cache::put('server-host-scan-running:0', 'request-1', 600),
            'check' => fn (array $result) => expect($json(array_values($result['rows']['server_host_scans']['added'])))->toContain('CVE-2026-111497')->and($result['cache']['server-host-scan-running:0'][0])->toBeNull()
                ->and($json($result['outside']['ssh']))->toContain('dpkg-db-cataloger')->toContain("-name 'tmp-*' -mmin +60"),
        ]),
        'scans with sudo, own limits and replaces the last result' => $host(1, [$fresh, $size, $free(), $sbom(), $grype($odd), $kernel('6.8.0-139-generic')], [
            'before' => function () use ($stored) {
                $stored(1)();
                DB::table('server_host_scans')->update(['error_code' => 'unknown', 'error_context' => '{"detail":"x"}', 'eol' => '{"name":"x"}']);
            },
            'check' => fn (array $result) => expect($json($result['rows']))->toContain('debian', 'other_kernels'),
        ]),
        'reads every description of a real report' => $host(0, [$fresh, $size, $free(), $sbom(), $grype($fixture('grype-candidate-15.11', 'grype-kev', 'grype', 'grype-candidate-15-alpine')), $kernel('5.14.0-503.11.1.el9_5.x86_64')]),
        'stores the most important 500 findings' => $host(0, [$fresh, $size, $free(), $sbom(), $grype($many)], ['check' => fn (array $result) => expect(current($result['rows']['server_host_scans']['added'])['findings'])->toHaveCount(500)]),
        'keeps the complete lines of a report that is too long' => $host(0, [$fresh, $size, $free(), $sbom(), $grype($row('CVE-2025-1')."\n".'{"id":"CVE-2025-2"', 'coolify-scan-exit grype 0 10485761')], ['check' => fn (array $result) => expect(current($result['rows']['server_host_scans']['added'])['findings_truncated'])->toBeTrue()]),
        'updates an old database first' => $host(1, [$status($report('2026-02-28T01:00:00Z'), $report('2026-03-04T01:00:00Z')), $update(), $size, $free(), $sbom(), $grype('{"eol":null}')], [
            'check' => fn (array $result) => expect($result['cache']['image-scan-prepare:1:built-at'][0])->toBe('2026-03-04T01:00:00Z')->and($json($result['outside']['ssh']))->toContain('db-update'),
        ]),
        'keeps an old database when the update fails' => $host(1, [$status($report('2026-02-28T01:00:00Z'), 'coolify-scan-exit db-status 1 0'), $update(1), $size, $free(), $sbom(), $grype('')], ['check' => fn (array $result) => expect($result['cache']['image-scan-prepare:1:built-at'][0])->toBe('2026-02-28T01:00:00Z')]),
        'does not try another update in the same hour' => $host(1, [$status($report('2026-02-26T01:00:00Z'))], [
            'before' => fn () => Cache::put('image-scan:db-update-tried:1', true, 1800),
            'check' => fn (array $result) => $error('db_too_old')($result)->and($json($result['outside']['ssh']))->not->toContain('exit db-update'),
        ]),
        'downloads a missing database' => $host(0, [$status('coolify-scan-exit db-status 1 0', $report('2026-03-04T01:00:00+02:00')), $update(), $size, $free(), $sbom(), $grype('')], ['check' => fn (array $result) => expect($json($result['rows']))->toContain('2026-03-04T01:00:00')]),
        'reports a missing database' => $host(0, [$status('coolify-scan-exit db-status 1 0', $report('yesterday')), $update(1)], ['check' => $error('db_missing')]),
        'reports a database check that takes too long' => $host(0, [$status('coolify-scan-exit db-status 124 0')], ['check' => $error('timeout')]),
        'reports a full disk' => $host(0, [$fresh, $size, $free('107374182400 1000')], ['before' => $stored(0), 'check' => fn (array $result) => $error('disk_space')($result)->and($json($result['outside']['ssh']))->not->toContain('dir:/in/host')]),
        'reports a disk that cannot be read' => $host(0, [$fresh, $size, $free('df: error')], ['check' => $error('unknown')]),
        'reports a package database that cannot be measured' => $host(0, [$fresh, ['match' => 'packages-size', 'stdout' => 'coolify-scan-exit packages-size 1 20']], ['check' => $error('unknown')]),
        'reports a server without a package database' => $host(0, [$fresh, $size, $free(), $sbom("coolify-scan-exit copy 1\ncoolify-scan-exit sbom 0")], ['before' => $stored(0), 'check' => $error('no_package_database')]),
        'reports a package database that was not copied' => $host(0, [$fresh, $size, $free(), $sbom("coolify-scan-exit copy 2\ncoolify-scan-exit sbom 0")], ['check' => $error('unknown')]),
        'reports a scanner without memory' => $host(0, [$fresh, $size, $free(), $sbom("coolify-scan-exit copy 0\ncoolify-scan-oom sbom\ncoolify-scan-exit sbom 137")], ['check' => $error('out_of_memory')]),
        'reports a scanner that was stopped' => $host(0, [$fresh, $size, $free(), $sbom(), $grype('', 'coolify-scan-exit grype 137 0')], ['check' => $error('timeout')]),
        'reports a scanner that failed' => $host(0, [$fresh, $size, $free(), $sbom("coolify-scan-exit copy 0\ncoolify-scan-exit sbom 2")], ['check' => $error('unknown')]),
        'does not trust a marker in the payload' => $host(0, [$fresh, $size, $free(), $sbom(), $grype('coolify-scan-exit grype 0 5', 'nothing')], ['check' => $error('unknown')]),
        'reports a server that does not answer' => $host(0, [['match' => '', 'stderr' => 'Permission denied', 'exit_code' => 255]], ['before' => $stored(0), 'check' => $error('unknown')]),
        'does not write the same error twice' => $host(0, [$fresh, $size, $free(), $sbom("coolify-scan-exit copy 1\ncoolify-scan-exit sbom 0")], [
            'before' => function () use ($stored) {
                $stored(0)();
                DB::table('server_host_scans')->update(['error_code' => 'no_package_database', 'error_context' => '{"detail":"step copy exited with code 1"}']);
            },
            'check' => fn (array $result) => expect($result['rows'])->not->toHaveKey('server_host_scans'),
        ]),
        'scans later when another scan runs' => $host(0, [], ['before' => fn () => Cache::lock('image-scan:0', 600)->get(), 'outcome' => 'retried']),
        'does not scan a server without image scanning' => $host(2, [], ['before' => fn () => Cache::put('server-host-scan-running:2', 'request-1', 600), 'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])->and($result['cache']['server-host-scan-running:2'][0])->toBeNull()]),
        'does not scan a server that is not usable' => $host(3, [], ['check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])]),
        'does not scan a server that moved away' => $host(4, [], ['check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])]),
    ],
];
