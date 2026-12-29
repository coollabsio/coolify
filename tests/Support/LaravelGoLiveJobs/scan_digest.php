<?php

use App\Jobs\ImageScanAlertCheckJob;
use App\Jobs\ImageScanDigestJob;
use App\Models\ImageScan;
use App\Services\ImageScan\ResourceScans;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

extract(require __DIR__.'/../LaravelGoImageScans/fixtures.php');

$channels = fn () => DB::table('discord_notification_settings')->where('team_id', 30)->update(['discord_enabled' => true, 'image_vulnerabilities_discord_notifications' => true]);
$digest = fn (callable $before, array $more = []): array => ['job' => ImageScanDigestJob::class, 'args' => ['team' => $model('Team', 30)], 'outcome' => 'done', ...$more, 'before' => function () use ($before, $channels) {
    $before();
    ResourceScans::refreshSummaries(ImageScan::query()->where('status', 'completed')->orderBy('id')->get());
    $channels();
}];
$alert = fn (callable $before, array $more = []): array => ['job' => ImageScanAlertCheckJob::class, 'args' => ['scanId' => 1, 'scannedAt' => '2026-03-04T04:50:00+00:00'], 'outcome' => 'done', ...$more, 'before' => function () use ($before, $channels) {
    $before();
    $channels();
}];
$state = fn (string $class, int $id, array $more = []) => DB::table('image_scan_notification_states')->insert(['resource_type' => "App\\Models\\$class", 'resource_id' => $id, 'team_id' => 30, 'notified_ids' => '[]', 'notified_candidates' => '[]', 'digest_ids' => '[]', 'is_baseline' => false, 'created_at' => '2026-02-01 00:00:00', 'updated_at' => '2026-02-01 00:00:00', ...$more]);
$fixed = fn (string ...$ids): array => $candidates('ok', [$entry('acme/shop:1.4.9', 'line', $ids)]);
// A scan of an application with a Docker image.
$shop = fn (array $findings, array $more = []) => $scan('Application', 1, 'acme/shop:1.4.1', $findings, ['deployment_queue_id' => 1, ...$more]);
$stale = ['scanned_at' => '2026-02-20 04:50:00', 'created_at' => '2026-02-20 04:50:00'];
$queued = fn (array $result): string => json_encode($result['queued'], JSON_UNESCAPED_SLASHES);
$states = fn (array $result, string $change = 'changed'): array => array_values($result['rows']['image_scan_notification_states'][$change] ?? []);
$sent = fn (string ...$texts) => fn (array $result) => expect($queued($result))->toContain('VulnerabilityDigest', ...$texts);
$silent = fn (array $result) => expect($queued($result))->not->toContain('VulnerabilityDigest');
$failures = fn (int $server, array $value) => Cache::put("image-rescan:failures:$server", $value, 604800);

return [
    // These jobs must change nothing.
    'idle' => [
        'digest: does not repeat a fix',
        'digest: does not tell about a problem without a fix',
        'digest: waits for the first version check',
        'digest: does not repeat a server, and skips one that moved away',
        'alert: does nothing for a scan that is gone',
    ],
    'seed' => $seed,

    'cases' => [
        'digest: tells about new fixes' => $digest(function () use ($shop, $finding, $exploited, $fixed, $state) {
            $shop([$finding('CVE-2025-1'), $exploited('CVE-2025-2'), $finding('CVE-2025-3', ['cvssScore' => null, 'aliases' => ['GHSA-aaaa-bbbb-cccc']])], ['candidates' => $fixed('CVE-2025-1', 'CVE-2025-2', 'CVE-2025-3')]);
            $state('Application', 1, ['digest_ids' => '["CVE-2025-1","CVE-2020-1"]', 'notified_ids' => '["CVE-2020-1"]', 'notified_candidates' => '["acme/shop:1.4.2@x"]']);
        }, ['check' => function (array $result) use ($sent, $states) {
            $sent('shop', 'CVE-2025-2')($result);
            expect(json_encode($states($result)))->toContain('CVE-2025-3');
        }]),
        'digest: does not repeat a fix' => $digest(function () use ($shop, $finding, $fixed, $state) {
            $shop([$finding('CVE-2025-1', ['aliases' => ['GHSA-aaaa-bbbb-cccc']])], ['candidates' => $fixed('CVE-2025-1')]);
            $state('Application', 1, ['digest_ids' => '["ghsa-aaaa-bbbb-cccc"]', 'notified_candidates' => json_encode(['acme/shop:1.4.9@sha256:'.str_repeat('c', 64)])]);
        }),
        'digest: tells about a better version for a known problem' => $digest(function () use ($shop, $finding, $fixed, $state) {
            $shop([$finding('CVE-2025-1')], ['candidates' => $fixed('CVE-2025-1')]);
            $state('Application', 1, ['digest_ids' => '["CVE-2025-1"]']);
        }, ['check' => $sent()]),
        'digest: starts with what a resource without a state has' => $digest(fn () => $shop([$finding('CVE-2025-1'), $exploited('CVE-2025-2')], ['candidates' => $fixed('CVE-2025-1', 'CVE-2025-2')]), ['check' => function (array $result) use ($silent, $states) {
            $silent($result);
            expect($states($result, 'added'))->toHaveCount(1);
        }]),
        'digest: ends a baseline without telling about it' => $digest(function () use ($shop, $finding, $fixed, $state) {
            $shop([$finding('CVE-2025-1')], ['candidates' => $fixed('CVE-2025-1')]);
            $state('Application', 1, ['is_baseline' => true, 'baseline_deployment_queue_id' => 1]);
        }, ['check' => $silent]),
        'digest: does not tell about a problem without a fix' => $digest(function () use ($shop, $exploited, $candidates, $state) {
            $shop([$exploited('CVE-2025-1', ['fixedIn' => null, 'fixState' => 'not-fixed'])], ['candidates' => $candidates('no_better')]);
            $state('Application', 1);
        }, ['check' => $silent]),
        'digest: keeps problems while a deployment runs' => $digest(function () use ($shop, $finding, $fixed, $state) {
            $shop([$finding('CVE-2025-1')], ['candidates' => $fixed('CVE-2025-1')]);
            $state('Application', 1, ['digest_ids' => '["CVE-2020-1"]']);
            DB::table('application_deployment_queues')->insert(['id' => 90, 'application_id' => '1', 'deployment_uuid' => 'deployment-90', 'status' => 'queued', 'pull_request_id' => 0]);
        }, ['check' => fn (array $result) => expect(json_encode($states($result)))->toContain('CVE-2020-1')]),
        'digest: keeps the versions after a check that failed' => $digest(function () use ($shop, $finding, $candidates, $state) {
            $shop([$finding('CVE-2025-1')], ['candidates' => $candidates('failed', [], ['error' => 'registry'])]);
            $state('Application', 1, ['digest_ids' => '["CVE-2020-1"]', 'notified_candidates' => '["acme/shop:1.4.2@x"]', 'check_reported' => true]);
        }),
        'digest: tells once that a check is needed' => $digest(function () use ($shop, $finding, $fixed, $state, $stale) {
            $shop([$finding('CVE-2025-1')], ['candidates' => $fixed('CVE-2025-1'), ...$stale]);
            $state('Application', 1);
        }, ['check' => $sent('shop')]),
        'digest: holds a new problem while a check is needed' => $digest(function () use ($shop, $finding, $fixed, $state, $stale) {
            $shop([$finding('CVE-2025-1')], ['candidates' => $fixed('CVE-2025-1'), ...$stale]);
            $state('Application', 1, ['check_reported' => true, 'held_digests' => 1]);
        }, ['check' => $silent]),
        'digest: tells about a problem that waited for three digests' => $digest(function () use ($shop, $finding, $fixed, $state, $stale) {
            $shop([$finding('CVE-2025-1')], ['candidates' => $fixed('CVE-2025-1'), ...$stale]);
            $state('Application', 1, ['check_reported' => true, 'held_digests' => 3]);
        }, ['check' => $sent('CVE-2025-1')]),
        'digest: does not hold a problem that attackers use' => $digest(function () use ($shop, $finding, $exploited, $fixed, $state, $stale) {
            $shop([$finding('CVE-2025-1'), $exploited('CVE-2025-2')], ['candidates' => $fixed('CVE-2025-1', 'CVE-2025-2'), ...$stale]);
            $state('Application', 1, ['check_reported' => true]);
        }, ['check' => $sent('CVE-2025-2')]),
        'digest: waits for the first version check' => $digest(function () use ($shop, $finding, $state) {
            $shop([$finding('CVE-2025-1')]);
            $state('Application', 1);
        }, ['check' => fn (array $result) => $silent($result)->and($result['rows'])->not->toHaveKey('image_scan_notification_states')]),
        'digest: lists the resources with the most urgent one first' => $digest(function () use ($shop, $scan, $finding, $exploited, $fixed, $candidates, $entry, $state) {
            $shop([$finding('CVE-2025-1')], ['candidates' => $fixed('CVE-2025-1')]);
            $scan('Application', 2, 'application-2:'.str_repeat('a', 40), [$exploited('CVE-2025-5', ['type' => 'npm', 'package' => 'lodash'])], ['deployment_queue_id' => 2, 'builds_image' => true]);
            $scan('Application', 7, 'acme/shop:1.4.1', [$finding('CVE-2025-1')], ['server_id' => 9, 'candidates' => $fixed('CVE-2025-1')]);
            $scan('Application', 5, 'acme/quiet:1.0.0', [$finding('CVE-2025-1')], ['candidates' => $fixed('CVE-2025-1')]);
            foreach ([1 => 'n8nio/n8n', 2 => 'n8nio/runners'] as $id => $name) {
                $scan('ServiceApplication', $id, "$name:1.3.0", [$finding("CVE-2025-1$id")], ['candidates' => $candidates('ok', [$entry("$name:1.4.0", 'line', ["CVE-2025-1$id"])])]);
                $state('ServiceApplication', $id);
            }
            $scan('StandalonePostgresql', 1, 'postgres:17.2', [$finding('CVE-2025-9')], ['candidates' => $candidates('ok', [$entry('postgres:17.5', 'line', ['CVE-2025-9'])])]);
            $state('Application', 1);
            $state('Application', 2);
            $state('StandalonePostgresql', 1);
        }, ['check' => $sent('shop', 'CVE-2025-5', 'CVE-2025-9')]),
        'digest: keeps the problems of a Compose application with an image that has no result' => $digest(function () use ($scan, $finding, $candidates, $entry, $state) {
            $scan('Application', 3, 'postgres:17.2', [$finding('CVE-2025-9')], ['deployment_queue_id' => 3, 'candidates' => $candidates('ok', [$entry('postgres:17.5', 'line', ['CVE-2025-9'])])]);
            $state('Application', 3, ['digest_ids' => '["CVE-2020-1"]']);
        }, ['check' => fn (array $result) => expect($states($result)[0])->toHaveKey('check_reported')->not->toHaveKey('digest_ids')]),
        'digest: tells about ignores that end' => $digest(function () use ($ignore) {
            $ignore(['id' => 1, 'vulnerability_id' => 'CVE-2025-1', 'expires_at' => '2026-03-10 00:00:00']);
            $ignore(['id' => 2, 'package' => 'openssl', 'expires_at' => '2026-03-06 12:30:00', 'resource_type' => 'App\Models\ServiceApplication', 'resource_id' => 1]);
            $ignore(['id' => 3, 'vulnerability_id' => 'CVE-2025-3', 'expires_at' => '2026-03-20 00:00:00']);
            $ignore(['id' => 4, 'vulnerability_id' => 'CVE-2025-4', 'expires_at' => '2026-03-04 00:00:00']);
            $ignore(['id' => 5, 'vulnerability_id' => 'CVE-2025-5', 'expires_at' => '2026-03-07 00:00:00']);
            $ignore(['id' => 6, 'vulnerability_id' => 'CVE-2025-6', 'expires_at' => '2026-03-08 00:00:00', 'resource_type' => 'App\Models\Application', 'resource_id' => 99]);
            $ignore(['id' => 7, 'vulnerability_id' => 'CVE-2025-7', 'expires_at' => '2026-03-05 00:00:00', 'team_id' => 31]);
            Cache::put('image-scan-digest:ignore:5', '2026-03-07T00:00:00+00:00', 600);
            Cache::put('image-scan-digest:ignore:1', '2026-03-09T00:00:00+00:00', 600);
        }, ['cache' => ['image-scan-digest:ignore:1', 'image-scan-digest:ignore:2', 'image-scan-digest:ignore:3'], 'check' => fn (array $result) => $sent('CVE-2025-1')($result)->not->toContain('CVE-2025-3', 'CVE-2025-4', 'CVE-2025-7')]),
        'digest: tells once about servers whose scans fail' => $digest(function () use ($failures) {
            $failures(1, ['days' => 2, 'last' => '2026-03-04', 'notified' => false]);
            $failures(2, ['days' => 5, 'last' => '2026-03-04', 'notified' => false]);
            $failures(3, ['days' => 1, 'last' => '2026-03-04', 'notified' => false]);
            $failures(9, ['days' => 4, 'last' => '2026-03-04', 'notified' => false]);
        }, ['cache' => ['image-rescan:failures:1', 'image-rescan:failures:2'], 'check' => $sent()]),
        'digest: does not repeat a server, and skips one that moved away' => $digest(function () use ($failures) {
            $failures(1, ['days' => 3, 'last' => '2026-03-04', 'notified' => true]);
            $failures(3, ['days' => 3, 'last' => '2026-03-04', 'notified' => false]);
            DB::table('servers')->where('id', 3)->update(['server_metadata' => '{"transfer":{"status":"transferred"}}']);
        }, ['check' => $silent]),
        'digest: runs once at a time for a team' => $digest(fn () => Cache::lock('laravel_unique_job:'.ImageScanDigestJob::class.':30', 600)->get(), ['outcome' => 'dropped']),

        'alert: sends an alert that waited for its version check' => $alert(function () use ($shop, $exploited, $state) {
            $shop([$exploited('CVE-2025-7')], ['id' => 1, 'scanned_at' => '2026-03-04 04:00:00']);
            $state('Application', 1);
        }, ['check' => fn (array $result) => expect($queued($result))->toContain('ExploitedProblemFound')]),
        'alert: waits again for a newer scan' => $alert(function () use ($shop, $exploited, $state) {
            $shop([$exploited('CVE-2025-7')], ['id' => 1, 'scanned_at' => '2026-03-04 04:55:00']);
            $state('Application', 1);
        }, ['check' => fn (array $result) => expect($queued($result))->toContain('ImageScanAlertCheckJob')]),
        'alert: does nothing for a scan that is gone' => $alert(fn () => null, ['check' => fn (array $result) => expect($result['rows'])->toBe([])]),
        'alert: runs once at a time for a scan' => $alert(fn () => Cache::lock('laravel_unique_job:'.ImageScanAlertCheckJob::class.':1:2026-03-04T04:50:00+00:00', 600)->get(), ['outcome' => 'dropped']),
        'alert: tries again after an error' => $alert(function () use ($shop, $exploited, $state) {
            $shop([$exploited('CVE-2025-7')], ['id' => 1, 'scanned_at' => '2026-03-04 04:00:00']);
            $state('Application', 1);
            DB::unprepared("CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RAISE EXCEPTION ''refused''; END'; CREATE TRIGGER refuse BEFORE UPDATE ON image_scan_notification_states FOR EACH ROW EXECUTE FUNCTION refuse()");
        }, ['outcome' => 'retried', 'check' => fn (array $result) => expect($queued($result))->not->toContain('ExploitedProblemFound')]),
    ],
];
