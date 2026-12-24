<?php

use App\Jobs\ScanResourceImagesJob;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

extract(require __DIR__.'/../LaravelGoImageScans/fixtures.php');
extract(require __DIR__.'/../LaravelGoImageScans/scanner.php');

$json = fn (mixed $value): string => json_encode($value, JSON_UNESCAPED_SLASHES);
$keys = fn (string $class, int $id): array => ["image-scan:progress:App\\Models\\$class:$id", "image-scan:last-error:App\\Models\\$class:$id"];
$job = fn (array $resource, array $args, array $rules, array $more = []): array => ['job' => ScanResourceImagesJob::class, 'args' => ['resource' => $resource, ...$args], 'ssh' => $rules, 'normalize' => $runIds, 'outcome' => 'done', 'cache' => $keys($resource['model'], $resource['id']), ...$more];
$one = $image('acme/shop:1.4.1');
// The steps of a scan without an SBOM on the server.
$full = fn (string $report, ?string $id = null, array $more = []): array => array_values($more + ['status' => $ssh['status'](), 'inspect' => ['match' => 'coolify-scan-exit inspect', 'stdout' => $ssh['inspect']($id ?? $one)], 'free' => $ssh['free'](), 'save' => $ssh['save'](), 'packages' => $ssh['packages'](), 'grype' => $ssh['grype']($report)]);
$app = $model('Application', 1);
$database1 = $model('StandalonePostgresql', 1);
$databaseError = 'image-scan:last-error:App\Models\StandalonePostgresql:1';
$shop = ['imageRefs' => ['acme/shop:1.4.1']];
$scans = fn (array $result, string $change = 'added'): array => array_values($result['rows']['image_scans'][$change] ?? []);
$error = fn (string $code, string $key = 'image-scan:last-error:App\Models\Application:1') => fn (array $result) => expect($result['cache'][$key][0]['code'] ?? null)->toBe($code);
$log = fn (array $result): string => json_encode($result['outside']['ssh'], JSON_UNESCAPED_SLASHES);
$old = fn (string $class, int $id, string $ref, string $imageId, array $more = []) => $scan($class, $id, $ref, [$finding('CVE-2025-1')], ['image_id' => $imageId, 'image_sbom_id' => $sbom($imageId)->id, 'deployment_queue_id' => 1, ...$more]);
$report = implode("\n", [$row('CVE-2025-1', ['risk' => 3]), $row('CVE-2025-2', ['kev' => true, 'sev' => 'Critical', 'risk' => 90]), $row('CVE-2025-3', ['pkg' => 'curl']), $row('GHSA-aaaa-bbbb-cccc', ['rel' => ['CVE-2025-4'], 'type' => 'npm', 'pkg' => 'lodash'])]);
$manyPackages = implode("\n", ['{"layers":[]}', 'not json', '{"id":"","name":"x"}', ...array_map(fn (int $i): string => json_encode(['id' => "p$i", 'name' => "package-$i", 'version' => '1.0', 'type' => 'npm', 'licenses' => $i === 1 ? array_map(fn ($n) => "License-$n", range(1, 40)) : ['MIT', '', 7, null], 'purl' => 'pkg:npm/ü', 'layer' => 5]), range(1, 10005))]);

return [
    // These jobs must change nothing.
    'idle' => [
        'drops the scan of a resource that is gone',
    ],
    'seed' => $seed,

    'cases' => [
        'scans the image of an application' => $job($app, [...$shop, 'deploymentQueueId' => 1], $full($report), ['check' => function (array $result) use ($scans, $log) {
            [$row] = $scans($result);
            expect($row['status'])->toBe('completed')->and($row['deployment_queue_id'])->toBe(1)->and($row['is_baseline'])->toBeTrue()
                ->and(array_values($result['rows']['image_sboms']['added'])[0]['packages'])->toHaveCount(1)->and($result['rows'])->toHaveKey('image_scan_notification_states')
                ->and(json_encode($result['queued']))->toContain('RefreshCandidatesJob')->and($log($result))->toContain('docker save', 'docker-archive:/in/image.tar', 'sudo rm -rf');
        }]),
        'reuses the package list of the image and suppresses ignored findings' => $job($app, [...$shop, 'deploymentQueueId' => 1], $full($report), [
            'before' => function () use ($old, $one, $ignore) {
                $old('Application', 1, 'acme/shop:1.4.0', $one, ['base_image_ref' => 'node:22', 'error_code' => 'unknown', 'error_context' => ['detail' => 'x']]);
                $ignore(['vulnerability_id' => 'CVE-2025-2']);
                $ignore(['package' => 'curl', 'resource_type' => 'App\Models\Application', 'resource_id' => 1]);
                Cache::put('image-scan:last-error:App\Models\Application:1', ['code' => 'unknown', 'context' => [], 'at' => 'x'], 600);
            },
            'check' => fn (array $result) => expect($log($result))->not->toContain('docker save')->and($scans($result, 'changed'))->toHaveCount(1)->and($json($scans($result, 'changed')))->toContain('"ignored":2'),
        ]),
        'makes a package list again when its file is gone' => $job($app, $shop, $full($report, more: ['grype' => ['match' => 'coolify-scan-exit grype', 'sequence' => [['stdout' => 'coolify-scan-exit grype 125 0'], ['stdout' => $payload('grype', $report)]]]]), [
            'before' => fn () => $sbom($one), 'check' => fn (array $result) => expect($log($result))->toContain('docker save')->and($result['rows']['image_sboms']['changed'])->toHaveCount(1),
        ]),
        'cuts a package list and a report that are too long' => $job($app, $shop, $full($row('CVE-2025-1')."\n".$row('CVE-2025-2')."\n".'{"id":"CVE-2025-3"', more: ['packages' => $ssh['packages']($manyPackages), 'grype' => $ssh['grype']($row('CVE-2025-1')."\n".$row('CVE-2025-2')."\n".'{"id":"CVE-2025-3"', 0, 10485761)]), [
            'check' => fn (array $result) => expect(array_values($result['rows']['image_sboms']['added'])[0])->packages->toHaveCount(10000)->packages_truncated->toBeTrue()->and($scans($result)[0]['findings'])->toHaveCount(2)->and($scans($result)[0]['summary']['truncated'])->toBeTrue(),
        ]),
        'reads more than 10 MiB of a package list' => $job($app, $shop, $full($report, more: ['packages' => $ssh['packages'](str_repeat('{"id":"p1","name":"openssl","purl":"'.str_repeat('x', 1000).'"}'."\n", 10240))]), [
            'check' => fn (array $result) => expect(array_values($result['rows']['image_sboms']['added'])[0]['packages_truncated'])->toBeTrue(),
        ]),
        'keeps the end of life of a distribution' => $job($app, $shop, $full('{"eol":{"name":"debian","version":"9"}}'), ['check' => fn (array $result) => expect($scans($result)[0]['summary']['eol_distro'])->toBe(['name' => 'debian', 'version' => '9'])]),
        'scans the images that the containers run' => $job($app, [], [$ssh['containers']("$one acme/shop:1.4.1\n$one acme/shop:1.4.1\nError: x\n"), ...$full($report)], [
            'before' => fn () => $old('Application', 1, 'acme/shop:1.3.0', $image('stopped')),
            'check' => fn (array $result) => expect($scans($result, 'changed')[0]['deployment_queue_id'])->toBe([1, null])->and($scans($result)[0]['deployment_queue_id'])->toBe(1)->and($log($result))->toContain("'sha256:"),
        ]),
        'scans the last images of an application without containers' => $job($app, [], $full($report), ['before' => function () use ($old, $image) {
            $old('Application', 1, 'acme/shop:1.3.0', $image('a'), ['scanned_at' => '2026-03-01 00:00:00']);
            $old('Application', 1, 'acme/shop:1.4.1', $image('b'));
        }]),
        'scans a preview without taking over the scan of the application' => $job($model('Application', 2), ['imageRefs' => ['application-2:pr-12'], 'deploymentQueueId' => 5, 'baseImageRef' => 'node:22-alpine'], $full($report), [
            'before' => fn () => $old('Application', 2, 'application-2:main', $one, ['deployment_queue_id' => 2]),
            'check' => fn (array $result) => expect($scans($result, 'changed')[0])->not->toHaveKey('deployment_queue_id')->base_image_ref->toBe([null, 'node:22-alpine']),
        ]),
        'scans a Dockerfile build with its base image' => $job($model('Application', 2), ['imageRefs' => ['application-2:'.str_repeat('a', 40)], 'deploymentQueueId' => 2, 'baseImageRef' => 'Node:22'], $full($report), ['check' => fn (array $result) => expect($scans($result)[0])->builds_image->toBeTrue()->base_image_ref->toBeNull()]),
        'scans the images of a service after its start' => $job($model('Service', 1), ['retryWhenImageMissing' => true], [
            ...array_map(fn (string $ref): array => ['match' => "docker image inspect --format '{{.Id}}' '$ref'", 'stdout' => $ssh['inspect']($image($ref))], ['n8nio/n8n:1.3.0', 'postgres:17.2']), $missing, ...$full($report),
        ], ['outcome' => 'retried', 'cache' => [...$keys('ServiceApplication', 1), ...$keys('ServiceApplication', 2), ...$keys('ServiceDatabase', 1)],
            'check' => fn (array $result) => expect($scans($result))->toHaveCount(2)->and($result['retry after'])->not->toBeNull()->and($result['cache']['image-scan:last-error:App\Models\ServiceApplication:2'][0])->toBeNull()]),
        'scans a database with an image of a private registry' => $job($model('StandaloneRedis', 1), [], $full($report, $image('redis'), ['inspect' => ['match' => 'coolify-scan-exit inspect', 'stdout' => $ssh['inspect']($image('redis'), 'registry.example.com:5000/acme/redis@sha256:'.str_repeat('9', 64), 'linux/arm64')]]), ['check' => fn (array $result) => expect($log($result))->toContain('registry.example.com:5000/acme/redis:7.2.4')->and($scans($result)[0]['repo_digest'])->toBe('sha256:'.str_repeat('9', 64))]),
        'pulls a missing image' => $job($database1, ['pullWhenMissing' => true], [['match' => 'coolify-scan-exit pull', 'stdout' => $lines(['pull' => 0])], ...$full($report, more: ['inspect' => ['match' => 'coolify-scan-exit inspect', 'sequence' => [['stdout' => $lines(['inspect' => 1])], ['stdout' => $ssh['inspect']($one)]]]])], ['check' => fn (array $result) => expect($log($result))->toContain('DOCKER_CONFIG=')->and($scans($result))->toHaveCount(1)]),
        'reports an image that cannot be pulled' => $job($database1, ['pullWhenMissing' => true], [$ssh['status'](), $missing, ['match' => 'coolify-scan-exit pull', 'stdout' => $lines(['pull' => 1])]], ['check' => $error('pull_failed', $databaseError)]),
        'reports a pull that takes too long' => $job($database1, ['pullWhenMissing' => true], [$ssh['status'](), $missing, ['match' => 'coolify-scan-exit pull', 'stdout' => $lines(['pull' => 124])]], ['check' => $error('timeout', $databaseError)]),
        'does not pull an image that the team builds' => $job($model('Application', 2), ['imageRefs' => ['application-2:abc'], 'pullWhenMissing' => true], [$ssh['status'](), $missing], ['check' => $error('image_missing', 'image-scan:last-error:App\Models\Application:2')]),
        'reports a missing image' => $job($app, $shop, [$ssh['status'](), $missing], ['check' => fn (array $result) => $error('image_missing')($result)->and($scans($result))->toBe([])]),
        'reports an unexpected answer of Docker' => $job($app, $shop, [$ssh['status'](), ['match' => 'coolify-scan-exit inspect', 'stdout' => $ssh['inspect']($one, platform: 'Windows/amd64')]], ['check' => $error('unknown')]),
        'saves the first failure of an image' => $job($app, [...$shop, 'deploymentQueueId' => 1], $full('', more: ['save' => $ssh['save']("coolify-scan-exit save 0\ncoolify-scan-oom sbom\ncoolify-scan-exit sbom 137")]), ['check' => fn (array $result) => $error('out_of_memory')($result)->and($scans($result)[0]['status'])->toBe('failed')]),
        'keeps the results of an image that cannot be scanned again' => $job($app, $shop, $full('broken {', more: ['grype' => $ssh['grype']('panic', 2)]), ['before' => fn () => $old('Application', 1, 'acme/shop:1.4.1', $one), 'check' => fn (array $result) => $error('unknown')($result)->and($scans($result, 'changed'))->toBe([])]),
        'does not read a killed docker save as a full memory' => $job($app, $shop, $full('', more: ['save' => $ssh['save']("coolify-scan-exit save 137\ncoolify-scan-oom save\ncoolify-scan-exit sbom 1")]), ['check' => $error('timeout')]),
        'reads broken scanner output as no findings' => $job($app, $shop, $full("{\"id\":\n[]\n\"x\"\n{\"id\":\"CVE 1\"}", more: ['packages' => $ssh['packages']('Killed')]), ['check' => fn (array $result) => expect($scans($result)[0]['findings'])->toBe([])]),
        'reports a full disk' => $job($app, $shop, $full('', more: ['free' => $ssh['free']('1000 107374182400')]), ['check' => $error('disk_space')]),
        'reports a package list that fails' => $job($app, $shop, $full('', more: ['packages' => $ssh['packages']('', 124)]), ['check' => $error('timeout')]),
        'reports a server that does not answer' => $job($app, $shop, [['match' => '', 'stderr' => 'Permission denied', 'exit_code' => 255]], ['check' => $error('unknown')]),
        'reports an invalid image reference' => $job($app, ['imageRefs' => ['acme/shop:$TAG', 'acme/shop@sha256:1']], [], ['check' => fn (array $result) => $error('unknown')($result)->and($log($result))->not->toContain('db-status')]),
        'scans later when another scan runs' => $job($app, $shop, [], ['before' => fn () => Cache::lock('image-scan:1', 600)->get(), 'outcome' => 'retried', 'check' => fn (array $result) => expect($result['cache']['image-scan:last-error:App\Models\Application:1'][0])->toBeNull()]),
        'scans later when a deployment waits for the scanner' => $job($app, $shop, [], ['before' => fn () => Cache::put('image-scan:gate-waiting:1', true, 600), 'outcome' => 'retried']),
        'does not scan an application that turned its scan off' => $job($model('Application', 5), ['imageRefs' => ['acme/quiet:1.0.0']], [], ['before' => fn () => Cache::put('image-scan:progress:App\Models\Application:5', ['run_id' => 'queued', 'stage' => 'queued', 'started_at' => 'x'], 600),
            'check' => fn (array $result) => expect($result['cache']['image-scan:progress:App\Models\Application:5'][0])->toBeNull()->and(json_encode($result['queued']))->toContain('ImageScanUpdated')]),
        'does not scan on a server without image scanning' => $job($model('Application', 6), ['imageRefs' => ['acme/shop:1.4.1']], [], ['check' => fn (array $result) => expect($log($result))->not->toContain('db-status')]),
        'does not scan on a server that moved away' => $job($app, $shop, [], ['before' => fn () => DB::table('servers')->where('id', 1)->update(['server_metadata' => '{"transfer":{"status":"transferred"}}']), 'check' => fn (array $result) => expect($log($result))->not->toContain('db-status')]),
        'drops the scan of a resource that is gone' => $job($model('StandaloneRedis', 99), [], [], ['runtimes' => ['go'], 'check' => fn (array $result) => expect($result['rows'])->toBe([])]),
        'tells the team about a new problem that attackers use' => $job($app, $shop, $full($report), [
            'before' => function () use ($old, $one, $candidates, $entry) {
                DB::table('discord_notification_settings')->where('team_id', 30)->update(['discord_enabled' => true, 'image_vulnerabilities_discord_notifications' => true]);
                $old('Application', 1, 'acme/shop:1.4.1', $one, ['candidates' => $candidates('ok', [$entry('acme/shop:1.4.9', 'line', ['CVE-2025-2'])])]);
                DB::table('image_scan_notification_states')->insert(['resource_type' => 'App\Models\Application', 'resource_id' => 1, 'team_id' => 30, 'notified_ids' => '[]', 'notified_candidates' => '[]', 'digest_ids' => '[]', 'is_baseline' => false, 'created_at' => '2026-02-01 00:00:00', 'updated_at' => '2026-02-01 00:00:00']);
            },
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('ExploitedProblemFound'),
        ]),
        'waits for the version check before it tells the team' => $job($database1, [], $full($report), [
            'before' => fn () => DB::table('image_scan_notification_states')->insert(['resource_type' => 'App\Models\StandalonePostgresql', 'resource_id' => 1, 'team_id' => 30, 'notified_ids' => '["CVE-2020-1"]', 'notified_candidates' => '[]', 'digest_ids' => '[]', 'is_baseline' => false, 'created_at' => '2026-02-01 00:00:00', 'updated_at' => '2026-02-01 00:00:00']),
            'check' => fn (array $result) => expect(json_encode($result['queued']))->toContain('ImageScanAlertCheckJob')->not->toContain('ExploitedProblemFound'),
        ]),
    ],
];
