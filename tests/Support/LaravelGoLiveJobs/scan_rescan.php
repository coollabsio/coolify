<?php

use App\Jobs\ImageRescanJob;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ImageSbom;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

extract(require __DIR__.'/../LaravelGoImageScans/fixtures.php');
extract(require __DIR__.'/../LaravelGoImageScans/scanner.php');

$prepare = 'image-scan-prepare:1';
$keys = ['image-rescan:last:1', 'image-rescan:failures:1', $prepare, "$prepare:built-at", "$prepare:disk-used", 'image-scan:last-error:App\Models\Application:1', 'image-scan:progress:App\Models\Application:1'];
// The progress of a released job has the UUID of the job in its key.
$job = fn (array $rules, array $more = []): array => ['job' => ImageRescanJob::class, 'args' => ['server' => $model('Server', 1)], 'ssh' => $rules, 'normalize' => $runIds, 'outcome' => 'done', 'cache' => $keys, ...$more];

$one = $image('acme/shop:1.4.1');
$line = fn (string $id, string $ref, array $labels): string => json_encode(['id' => $id, 'ref' => $ref, 'labels' => $labels], JSON_UNESCAPED_SLASHES);
$app = fn (int $id, array $more = []): array => ['coolify.managed' => 'true', 'coolify.applicationUuid' => "application-$id", 'coolify.pullRequestId' => '0', ...$more];
$part = fn (string $name, string $type, ?string $uuid = null, array $more = []): array => ['coolify.serviceUuid' => 'service-1', 'coolify.service.subType' => $type, 'com.docker.compose.service' => $name, ...($uuid ? ['coolify.service.subUuid' => $uuid] : []), ...$more];
$list = fn (array $containers, int $code = 0): array => ['match' => 'coolify-scan-exit containers', 'stdout' => "coolify-scan-exit containers $code\ncoolify-scan-payload\n".implode("\n", $containers)."\n"];
$usage = ['match' => 'coolify-scan-exit disk-db', 'stdout' => "coolify-scan-exit disk-db 0 1500\ncoolify-scan-exit disk-sboms 0 70"];
$ready = ['match' => 'coolify-scan-exit scanner-images', 'stdout' => $lines(['scanner-images' => 0])];
$deleted = ['match' => 'coolify-scan-exit sbom-delete', 'stdout' => $lines(['sbom-delete' => 0])];
$noTags = ['match' => 'coolify-scan-exit tags', 'stdout' => $payload('tags', '', 1)];
$inspected = fn (string ...$ids): array => array_map(fn (string $id): array => ['match' => "docker image inspect --format '{{.Id}}' '$id'", 'stdout' => $ssh['inspect']($id)], $ids);
$report = $row('CVE-2025-1')."\n".$row('CVE-2025-2', ['pkg' => 'curl']);
$scanner = [$ssh['update'](), $ssh['status'](), $usage, $ready, $ssh['free'](), $ssh['save'](), $ssh['packages'](), $ssh['grype']($report), $noTags];
$shop = $line($one, 'acme/shop:1.4.1', $app(1));
$late = fn () => Cache::put('image-rescan:last:1', '2026-03-04', 600);
$log = fn (array $result): string => json_encode($result['outside']['ssh'], JSON_UNESCAPED_SLASHES);
$queued = fn (array $result): string => json_encode($result['queued'], JSON_UNESCAPED_SLASHES);
$rows = fn (array $result, string $table, string $change): array => array_values($result['rows'][$table][$change] ?? []);
$deploy = fn (int $id, int $application, string $commit, array $more = []) => ApplicationDeploymentQueue::withoutEvents(fn () => ApplicationDeploymentQueue::forceCreate(['id' => $id, 'application_id' => (string) $application, 'deployment_uuid' => "deployment-$id", 'status' => 'finished',
    'pull_request_id' => 0, 'commit' => $commit, 'server_id' => 1, 'destination_id' => '1', ...$more]));
$old = fn (string $class, int $id, string $ref, int $day, array $more = []) => $scan($class, $id, $ref, [], ['scanned_at' => sprintf('2026-02-%02d 00:00:00', $day), 'created_at' => '2026-02-01 00:00:00', 'updated_at' => '2026-02-01 00:00:00', ...$more]);

return [
    // These jobs must change nothing.
    'idle' => [
        'does nothing for a server without scans',
        'does nothing for a server that is not reachable',
        'does nothing for a server that moved away',
    ],
    'seed' => $seed,

    'cases' => [
        'scans the image of each running container' => $job([$list([
            $shop, $shop, $line($one, 'acme/shop:1.4.1', $app(3)), $line($image('api'), 'application-2:main', $app(2)), $line($image('n8n'), 'n8nio/n8n:1.3.0', $part('n8n', 'application', 'service-application-1')),
            $line($image('orders'), 'postgres:17.2', ['coolify.databaseUuid' => 'postgres-1']), $line($image('db'), 'postgres:17.2', $part('postgresql', 'database')),
        ]), ...$inspected($one, $image('api'), $image('n8n'), $image('orders'), $image('db')), ...$scanner], ['check' => function (array $result) use ($rows, $queued) {
            expect($rows($result, 'image_scans', 'added'))->toHaveCount(6)->and($rows($result, 'image_sboms', 'added'))->toHaveCount(5)
                ->and($result['cache']['image-rescan:last:1'][0])->toBe('2026-03-04')->and($result['cache']['image-scan-prepare:1'][0])->toBe('ready')->and($queued($result))->toContain('ScanHostPackagesJob');
        }]),
        'finds the owner of older containers' => $job([$list([
            $line($image('a'), 'acme/shop:1', ['coolify.applicationId' => '77', 'com.docker.compose.project' => 'application-1']), $line($image('b'), 'acme/shop:2', ['coolify.applicationId' => '77', 'coolify.name' => 'web-application-2-123', 'com.docker.compose.project' => 'x']),
            $line($image('c'), 'n8nio/runners:1.2.0', $part('x', 'application', null, ['coolify.service.subId' => '2'])), $line($image('d'), 'postgres:17.2', $part('postgresql', 'application', 'service-application-9')),
            $line($image('e'), 'redis:7', ['coolify.databaseId' => '9', 'com.docker.compose.project' => 'redis-1']),
        ]), ...$inspected(...array_map($image, ['a', 'b', 'c', 'd', 'e'])), ...$scanner], ['check' => fn (array $result) => expect($rows($result, 'image_scans', 'added'))->toHaveCount(5)]),
        'skips containers without a resource of this server' => $job([$list([
            $line($one, 'acme/shop:1.4.1', $app(1, ['com.docker.compose.oneoff' => 'True'])), $line($one, 'acme/shop:1.4.1', $app(6)), $line($one, 'acme/shop:1.4.1', $app(7)), $line($one, 'acme/shop:1.4.1', $app(1, ['coolify.pullRequestId' => '9'])),
            $line($one, 'nginx', []), $line('sha256:abc', 'acme/shop:1.4.1', $app(1)), 'no json', '[]', $line($one, 'acme/quiet:1.0.0', $app(5)), $line($one, 'x', $part('gone', 'application')), '{"id":"'.$one.'","ref":null,"labels":null}',
        ]), ...$scanner], ['check' => fn (array $result) => expect($result['rows'])->not->toHaveKey('image_scans')->and($result['cache']['image-rescan:last:1'][0])->toBe('2026-03-04')]),
        'scans the image of a preview for the application' => $job([$list([$line($image('preview'), 'application-2:pr-12', $app(2, ['coolify.pullRequestId' => '12']))]), ...$inspected($image('preview')), ...$scanner], [
            'before' => fn () => DB::table('application_previews')->insert(['uuid' => 'preview-1', 'application_id' => 2, 'pull_request_id' => 12, 'pull_request_html_url' => 'https://example.com/12', 'created_at' => now(), 'updated_at' => now()]),
            'check' => fn (array $result) => expect($rows($result, 'image_scans', 'added'))->toHaveCount(1),
        ]),
        'only marks an image without a change as checked' => $job([$list([$shop]), ...$inspected($one), ...$scanner], [
            'before' => fn () => $scan('Application', 1, 'acme/shop:1.4.0', [], ['image_id' => $one, 'image_sbom_id' => $sbom($one)->id, 'is_baseline' => true, 'scanned_at' => '2026-03-03 00:00:00']),
            'check' => fn (array $result) => expect($log($result))->not->toContain('coolify-scan-exit grype')->and($rows($result, 'image_scans', 'changed')[0])->image_ref->toBe(['acme/shop:1.4.0', 'acme/shop:1.4.1'])->is_baseline->toBe([true, false]),
        ]),
        'scans an image again after an update of the database' => $job([$list([$shop]), ...$inspected($one), ...$scanner], [
            'before' => fn () => $scan('Application', 1, 'acme/shop:1.4.1', [], ['image_id' => $one, 'image_sbom_id' => $sbom($one)->id, 'grype_db_built_at' => '2026-03-02 06:30:00', 'scanned_at' => '2026-03-03 00:00:00']),
            'check' => fn (array $result) => expect($log($result))->toContain('coolify-scan-exit grype')->not->toContain('docker save')->and($rows($result, 'image_scans', 'changed')[0]['findings'][1])->toHaveCount(2),
        ]),
        'looks for newer versions of each image' => $job([$list([$shop]), ...$inspected($one), ['match' => 'coolify-scan-exit tags', 'stdout' => $payload('tags', "1.4.1\n")], ['match' => 'coolify-scan-exit digest', 'stdout' => $payload('digest', 'sha256:'.str_repeat('0', 64)."\n")], ...$scanner], [
            'check' => fn (array $result) => expect($rows($result, 'image_scans', 'added')[0]['candidates'])->not->toBeNull()->and($queued($result))->not->toContain('RefreshCandidatesJob'),
        ]),
        'leaves the version check to a queued job' => $job([$list([$shop]), ...$inspected($one), ...$scanner], [
            'before' => function () use ($scan, $one, $finding) {
                $scan('Application', 1, 'acme/shop:1.4.1', [$finding('CVE-2025-1')], ['id' => 1, 'image_id' => $one, 'scanned_at' => '2026-03-03 00:00:00']);
                Cache::lock('laravel_unique_job:App\Jobs\RefreshCandidatesJob:1', 600)->get();
            },
            'check' => fn (array $result) => expect($log($result))->not->toContain('coolify-scan-exit tags'),
        ]),
        'goes on after an image that cannot be scanned' => $job([$list([$shop, $line($image('api'), 'application-2:main', $app(2))]), ['match' => "docker image inspect --format '{{.Id}}' '$one'", 'stdout' => $lines(['inspect' => 1])], ...$inspected($image('api')), ...$scanner], [
            'check' => fn (array $result) => expect($result['cache']['image-rescan:last:1'][0])->toBe('2026-03-04'),
        ]),
        'counts a day without a result as a failed day' => $job([$list([$shop]), $missing, ...$scanner], [
            'before' => fn () => Cache::put('image-rescan:failures:1', ['days' => 2, 'last' => '2026-03-03', 'notified' => true], 600),
            'check' => fn (array $result) => expect($result['cache']['image-rescan:failures:1'][0])->toBe(['days' => 3, 'last' => '2026-03-04', 'notified' => true])->and($result['cache']['image-rescan:last:1'][0])->toBeNull(),
        ]),
        'starts a new count after a day that worked' => $job([$list([$shop]), $missing, ...$scanner], [
            'before' => fn () => Cache::put('image-rescan:failures:1', ['days' => 5, 'last' => '2026-03-01', 'notified' => true], 600),
            'check' => fn (array $result) => expect($result['cache']['image-rescan:failures:1'][0])->toBe(['days' => 1, 'last' => '2026-03-04', 'notified' => false]),
        ]),
        'stops when Docker does not list the containers' => $job([$list([], 1), ...$scanner], [
            'before' => fn () => $old('Application', 1, 'acme/shop:1.0.0', 1),
            'check' => fn (array $result) => expect($result['cache']['image-rescan:failures:1'][0]['days'])->toBe(1)->and($queued($result))->toContain('ScanHostPackagesJob'),
        ]),
        'goes on when the database cannot be updated' => $job([$list([]), $ssh['update'](1), ...$scanner], [
            'before' => fn () => Cache::put('image-rescan:failures:1', ['days' => 2, 'last' => '2026-03-03', 'notified' => true], 600),
            'check' => fn (array $result) => expect($log($result))->not->toContain('coolify-scan-exit db-status')->and($result['cache']['image-rescan:failures:1'][0])->toBeNull(),
        ]),
        'does not call a server ready without the scanner images' => $job([$list([]), ['match' => 'coolify-scan-exit scanner-images', 'stdout' => $lines(['scanner-images' => 1])], ...$scanner], ['check' => fn (array $result) => expect($result['cache']['image-scan-prepare:1'][0])->toBeNull()]),
        'tries again later when a scan runs' => $job([$list([$shop]), ...$scanner], [
            'before' => fn () => Cache::lock('image-scan:1', 600)->get(), 'outcome' => 'retried', 'check' => fn (array $result) => expect($result['retry after'])->toBe(60)->and($result['outside']['ssh'])->toBe([]),
        ]),
        'tries again later when a deployment waits for the scanner' => $job([$list([$shop]), ...$scanner], ['before' => fn () => Cache::put('image-scan:gate-waiting:1', true, 600), 'outcome' => 'retried']),
        'scans no image before its interval ends' => $job([$list([$shop]), ...$scanner], [
            'before' => function () use ($prepare, $old) {
                DB::table('server_settings')->where('server_id', 1)->update(['image_rescan_days' => 7]);
                Cache::put('image-rescan:last:1', '2026-02-26', 600);
                Cache::put($prepare, 'ready', 600);
                Cache::put("$prepare:built-at", '2026-02-26T06:30:00Z', 600);
                $old('Application', 1, 'acme/shop:1.4.1', 1);
            },
            'check' => fn (array $result) => expect($log($result))->not->toContain('db-update')->and($result['cache']['image-scan-prepare:1'][1])->toBeGreaterThan(20000)->and($queued($result))->not->toContain('ScanHostPackagesJob'),
        ]),
        'scans when its interval ended today' => $job([$list([]), ...$scanner], ['before' => function () {
            DB::table('server_settings')->where('server_id', 1)->update(['image_rescan_days' => 7]);
            Cache::put('image-rescan:last:1', '2026-02-25', 600);
        }, 'check' => fn (array $result) => expect($log($result))->toContain('db-update')]),
        'only cleans up a server without rescans' => $job([$list([$shop]), ...$scanner], ['before' => fn () => DB::table('server_settings')->where('server_id', 1)->update(['image_rescan_days' => 0]), 'check' => fn (array $result) => expect($log($result))->not->toContain('db-update')]),
        'does nothing for a server without scans' => $job([], ['args' => ['server' => $model('Server', 2)], 'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])]),
        'does nothing for a server that is not reachable' => $job([], ['before' => fn () => DB::table('server_settings')->where('server_id', 1)->update(['is_reachable' => false]), 'check' => fn (array $result) => expect($result['outside']['ssh'])->toBe([])]),
        'does nothing for a server that moved away' => $job([], ['before' => fn () => DB::table('servers')->where('id', 1)->update(['server_metadata' => '{"transfer":{"status":"transferred"}}'])]),
        'runs once at a time on a server' => $job([], ['before' => fn () => Cache::lock('laravel_unique_job:'.ImageRescanJob::class.':1', 600)->get(), 'outcome' => 'dropped']),

        'keeps the last scans, the running images and the images for a rollback' => $job([$list([$line($image('acme/shop:0.1'), 'acme/shop:0.1', $app(1)), $line($image('x'), 'application-2:'.str_repeat('1', 40), $app(2))]), $deleted, ...$scanner], [
            'before' => function () use ($late, $old, $deploy) {
                $late();
                foreach ([1 => '1', 2 => '2', 3 => '3', 4 => '4', 5 => '2'] as $n => $digit) {
                    $deploy(70 + $n, 2, str_repeat($digit, 40), ['created_at' => "2026-03-0$n 00:00:00"]);
                }
                foreach (range(1, 9) as $i) {
                    $old('Application', 1, "acme/shop:0.$i", $i, ['id' => $i]);
                    $old('Application', 2, 'application-2:'.str_repeat((string) $i, 40), $i, ['id' => 20 + $i, ...($i === 4 ? ['deployment_queue_id' => 74] : [])]);
                }
                $old('Application', 1, 'acme/shop:9', 1, ['id' => 90, 'server_id' => 3]);
                $deploy(80, 2, ' ', ['created_at' => '2026-03-04 00:00:00']);
                $deploy(81, 2, str_repeat('3', 40), ['created_at' => '2026-03-04 00:00:00', 'status' => 'failed']);
                DB::table('application_settings')->where('application_id', 2)->update(['docker_images_to_keep' => 2]);
            },
        ]),
        'keeps no rollback images on a server without image retention' => $job([$list([]), ...$scanner], [
            'before' => function () use ($late, $old, $deploy) {
                $late();
                DB::table('server_settings')->where('server_id', 1)->update(['disable_application_image_retention' => true]);
                foreach (range(1, 7) as $i) {
                    $old('Application', 2, 'application-2:'.str_repeat((string) $i, 40), $i, ['id' => 20 + $i]);
                }
                $deploy(70, 2, str_repeat('1', 40));
            },
        ]),
        'deletes the scans of a preview that is gone' => $job([$list([$line($image('application-2:pr-14-abc'), 'application-2:pr-14-abc', $app(2))]), ...$scanner], [
            'before' => function () use ($late, $old, $deploy) {
                $late();
                DB::table('application_previews')->insert(['uuid' => 'preview-1', 'application_id' => 2, 'pull_request_id' => 13, 'pull_request_html_url' => 'https://example.com/13', 'created_at' => now(), 'updated_at' => now()]);
                $deploy(75, 2, 'abc', ['pull_request_id' => 13]);
                $old('Application', 2, 'application-2:main', 1, ['id' => 1, 'deployment_queue_id' => 5]);
                $old('Application', 2, 'application-2:next', 2, ['id' => 2, 'deployment_queue_id' => 75]);
                $old('Application', 2, 'application-2:pr-11-abc', 3, ['id' => 3]);
                $old('Application', 2, 'application-2:pr-13-abc', 4, ['id' => 4]);
                $old('Application', 2, 'application-2:pr-14-abc', 5, ['id' => 5]);
                $old('Application', 2, 'application-2:pr-15', 6, ['id' => 6]);
                $old('Application', 99, 'application-99:pr-15-abc', 6, ['id' => 7]);
            },
        ]),
        'deletes nothing after a list that was cut' => $job([['match' => 'coolify-scan-exit containers', 'stdout' => "coolify-scan-exit containers 0\ncoolify-scan-payload\n$shop\n".str_repeat('x', 10485760)], ...$scanner], [
            'before' => function () use ($late, $old) {
                $late();
                foreach (range(1, 7) as $i) {
                    $old('Application', 1, "acme/shop:0.$i", $i, ['id' => $i]);
                }
            },
            'check' => fn (array $result) => expect($result['rows'])->not->toHaveKey('image_scans'),
        ]),
        'deletes unused package lists' => $job([$list([]), $deleted, ...$scanner], [
            'before' => function () use ($late, $sbom, $image, $old) {
                $late();
                $sbom($image('used'), ['id' => 1]);
                $sbom($image('unused'), ['id' => 2]);
                $sbom($image('recent'), ['id' => 3, 'last_used_at' => '2026-02-20 00:00:00']);
                $sbom('sha256:no', ['id' => 4]);
                $sbom($image('elsewhere'), ['id' => 5, 'server_id' => 3]);
                $sbom($image('also'), ['id' => 6]);
                $old('Application', 1, 'acme/shop:1', 1, ['image_sbom_id' => 1]);
            },
            'check' => fn (array $result) => expect(ImageSbom::query()->orderBy('id')->pluck('id')->all())->toBe([1, 3, 4, 5]),
        ]),
        'keeps the package lists whose files stay' => $job([$list([]), ['match' => 'coolify-scan-exit sbom-delete', 'stdout' => $lines(['sbom-delete' => 1])], ...$scanner], ['before' => function () use ($late, $sbom, $image) {
            $late();
            $sbom($image('unused'));
        }, 'check' => fn (array $result) => expect($result['rows'])->not->toHaveKey('image_sboms')]),
        'counts the problems of an ignore that ended' => $job([$list([]), ...$scanner], [
            'before' => function () use ($late, $scan, $finding, $ignore) {
                $late();
                $scan('Application', 1, 'acme/shop:1.4.1', [$finding('CVE-2025-1')], ['summary' => ['ignored' => 1, 'eol_distro' => null, 'truncated' => false]]);
                $scan('Application', 2, 'application-2:main', [$finding('CVE-2025-1')], ['summary' => ['ignored' => 1, 'eol_distro' => null, 'truncated' => false]]);
                $ignore(['id' => 1, 'vulnerability_id' => 'CVE-2025-1', 'expires_at' => '2026-03-03 00:00:00', 'resource_type' => 'App\Models\Application', 'resource_id' => 1]);
                $ignore(['id' => 2, 'vulnerability_id' => 'CVE-2025-1', 'expires_at' => '2026-03-01 00:00:00', 'resource_type' => 'App\Models\Application', 'resource_id' => 2]);
                $ignore(['id' => 3, 'vulnerability_id' => 'CVE-2025-1', 'expires_at' => '2026-03-03 00:00:00', 'resource_type' => 'App\Models\Application', 'resource_id' => 98]);
            },
            'check' => fn (array $result) => expect($rows($result, 'image_scans', 'changed'))->toHaveCount(1)->and($queued($result))->not->toContain('RefreshImageScanSummariesJob'),
        ]),
        'counts the problems of the whole team again after 90 days' => $job([$list([]), ...$scanner], [
            'before' => function () use ($late, $ignore) {
                $late();
                $ignore(['id' => 1, 'vulnerability_id' => 'CVE-2025-1', 'created_at' => '2025-12-03 12:00:00']);
            },
            'check' => fn (array $result) => expect($queued($result))->toContain('RefreshImageScanSummariesJob'),
        ]),
        'counts the problems of a team once a day' => $job([$list([]), ...$scanner], [
            'before' => function () use ($late, $ignore) {
                $late();
                $ignore(['id' => 1, 'vulnerability_id' => 'CVE-2025-1', 'expires_at' => '2026-03-03 00:00:00']);
                Cache::put('image-scan:ended-ignores:30:2026-03-04', true, 600);
            },
            'check' => fn (array $result) => expect($queued($result))->not->toContain('RefreshImageScanSummariesJob'),
        ]),
    ],
];
