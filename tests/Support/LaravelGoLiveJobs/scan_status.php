<?php

use App\Jobs\RefreshImageScanSummariesJob;
use App\Models\EnvironmentVariable;
use Illuminate\Support\Facades\DB;

extract(require __DIR__.'/../LaravelGoImageScans/fixtures.php');

$refresh = fn (Closure $before, ?Closure $check = null, ?int $server = null): array => ['job' => RefreshImageScanSummariesJob::class, 'args' => ['teamId' => 30, ...($server === null ? [] : ['serverId' => $server])],
    'outcome' => 'done', 'before' => $before, 'check' => $check];
// The stored status of each changed scan by its UUID.
$status = fn (array $expected): Closure => fn (array $result) => expect(collect($result['rows']['image_scans']['changed'] ?? [])->map(fn ($row, $id) => DB::table('image_scans')->find((int) preg_replace('/\D/', '', (string) $id)))
    ->mapWithKeys(fn ($row) => [$row->uuid => data_get(json_decode($row->summary, true), 'security.status')])->all())->toBe($expected);

return [
    // These jobs must change nothing.
    'idle' => [
        'skips the scans of a deleted resource',
    ],
    'seed' => $seed,

    'cases' => [
        'stores the status of every kind of resource' => $refresh(function () use ($scan, $finding, $exploited, $candidates, $entry) {
            $line = $candidates('ok', [$entry('acme/shop:1.4.9', 'line', ['CVE-2026-1001']), $entry('acme/shop:1.4.1', 'same_tag', ['CVE-2026-1002']), $entry('acme/shop:2.0.0', 'major', [], ['better' => false])]);
            $scan('Application', 1, 'acme/shop:1.4.1', [$exploited('CVE-2026-1001'), $finding('CVE-2026-1002'), $finding('CVE-2026-1003', ['type' => 'npm', 'package' => 'lodash'])], ['candidates' => $line, 'builds_image' => true, 'deployment_queue_id' => 1]);
            $scan('Application', 2, 'application-2:'.str_repeat('a', 40), [$finding('CVE-2026-1010'), $finding('GHSA-aaaa-bbbb-cccc', ['aliases' => ['CVE-2026-1011']]), $exploited('CVE-2026-1012', ['type' => 'go-module', 'package' => 'stdlib', 'version' => 'v1.22.1', 'fixedIn' => 'v2.0.1'])], [
                'builds_image' => true, 'deployment_queue_id' => 2, 'base_image_ref' => 'node:22.1-alpine',
                'candidates' => $candidates('skipped', [], ['base' => ['image' => 'node:22.1-alpine', ...$candidates('ok', [$entry('node:22.9-alpine', 'line', ['CVE-2026-1010'])]), 'attributable' => 1, 'attributable_ids' => ['CVE-2026-1010'], 'current_digest' => 'sha256:'.str_repeat('1', 64)]]),
            ]);
            $scan('Application', 3, 'acme/web:latest', [$finding('CVE-2026-1020')], ['builds_image' => true, 'deployment_queue_id' => 3]);
            $scan('Application', 3, 'redis:7.2', [$exploited('CVE-2026-1021')], ['deployment_queue_id' => 3, 'candidates' => $candidates('ok', [$entry('redis:7.4', 'line', ['CVE-2026-1021'])])]);
            $scan('Application', 4, 'application-4:'.str_repeat('b', 40), [$exploited('CVE-2026-1030', ['fixState' => 'not-fixed', 'fixedIn' => null]), $exploited('CVE-2026-1031')], ['builds_image' => true, 'deployment_queue_id' => 4]);
            $scan('Application', 5, 'acme/quiet:1.0.0', [$finding('CVE-2026-1040')]);
            $scan('ServiceApplication', 1, 'n8nio/n8n:1.3.0', [$finding('CVE-2026-1050')], ['candidates' => $candidates('no_better')]);
            $scan('ServiceApplication', 2, 'n8nio/runners:1.1.0', [$finding('CVE-2026-1051')]);
            $scan('ServiceDatabase', 1, 'postgres:17.2', [], ['summary' => ['ignored' => 0, 'eol_distro' => ['name' => 'debian', 'version' => '10'], 'truncated' => true], 'candidates' => $candidates('ok', [$entry('postgres:17.5', 'line', [])])]);
            $scan('StandalonePostgresql', 1, 'postgres:17.2', [$finding('CVE-2026-1060', ['severity' => 'medium']), $finding('CVE-2026-1061', ['severity' => 'medium', 'epss' => 0.4])], ['grype_db_built_at' => '2026-02-20 00:00:00']);
            $scan('StandaloneRedis', 1, 'registry.example.com:5000/acme/redis:7.2.4', [$finding('CVE-2026-1062')], ['scanned_at' => '2026-02-20 00:00:00', 'candidates' => $candidates('auth_required')]);
        }, $status([
            'scan-Application-1-'.substr(md5('acme/shop:1.4.1'), 0, 6) => 'update_now', 'scan-Application-2-'.substr(md5('application-2:'.str_repeat('a', 40)), 0, 6) => 'update_now',
            'scan-Application-3-'.substr(md5('acme/web:latest'), 0, 6) => 'ok', 'scan-Application-3-'.substr(md5('redis:7.2'), 0, 6) => 'update_now',
            'scan-Application-4-'.substr(md5('application-4:'.str_repeat('b', 40)), 0, 6) => 'no_fix', 'scan-Application-5-'.substr(md5('acme/quiet:1.0.0'), 0, 6) => 'check_needed',
            'scan-ServiceApplication-1-'.substr(md5('n8nio/n8n:1.3.0'), 0, 6) => 'ok', 'scan-ServiceApplication-2-'.substr(md5('n8nio/runners:1.1.0'), 0, 6) => 'check_needed',
            'scan-ServiceDatabase-1-'.substr(md5('postgres:17.2'), 0, 6) => 'check_needed', 'scan-StandalonePostgresql-1-'.substr(md5('postgres:17.2'), 0, 6) => 'check_needed',
            'scan-StandaloneRedis-1-'.substr(md5('registry.example.com:5000/acme/redis:7.2.4'), 0, 6) => 'check_needed',
        ])),
        'counts the ignored findings and the medium ones of a rule' => $refresh(function () use ($scan, $finding, $exploited, $ignore, $policy, $candidates) {
            $scan('Application', 1, 'acme/shop:1.4.1', [$finding('CVE-2026-1001'), $exploited('CVE-2026-1002'), $finding('CVE-2026-1003', ['severity' => 'medium']), $finding('CVE-2026-1004', ['package' => 'curl']), $exploited('CVE-2026-1005', ['package' => 'zlib']),
                $finding('CVE-2026-1006', ['namespace' => 'nvd:cpe'])], ['candidates' => $candidates('cannot_compare')]);
            $scan('StandaloneRedis', 1, 'registry.example.com:5000/acme/redis:7.2.4', [$finding('CVE-2026-1001'), $finding('CVE-2026-1003', ['severity' => 'medium'])]);
            $ignore(['vulnerability_id' => ' cve-2026-1001 ']);
            $ignore(['package' => 'curl', 'resource_type' => 'App\Models\Application', 'resource_id' => 1]);
            $ignore(['vulnerability_id' => 'CVE-2026-1002', 'package' => 'openssl', 'created_at' => '2025-11-01 00:00:00']);
            $ignore(['vulnerability_id' => 'CVE-2026-1005', 'expires_at' => '2026-03-04 05:06:07']);
            $ignore(['vulnerability_id' => 'CVE-2026-1005', 'expires_at' => '2026-03-05 00:00:00', 'package' => 'other']);
            $policy('Team', 30, ['count_medium' => false]);
            $policy('Application', 1, ['count_medium' => true]);
        }),
        'refreshes only the resources with scans on one server' => $refresh(function () use ($scan, $finding) {
            $scan('Application', 1, 'acme/shop:1.4.1', [$finding('CVE-2026-1001')]);
            $scan('Application', 6, 'acme/shop:1.4.1', [$finding('CVE-2026-1001')], ['server_id' => 2]);
            $scan('Application', 7, 'acme/shop:1.4.1', [$finding('CVE-2026-1001')], ['server_id' => 9]);
        }, fn (array $result) => expect($result['rows']['image_scans']['changed'])->toHaveCount(1), 2),
        'uses the scan of the latest deployment and never the one of a preview' => $refresh(function () use ($scan, $finding) {
            $scan('Application', 2, 'application-2:'.str_repeat('a', 40), [$finding('CVE-2026-1001')], ['builds_image' => true, 'deployment_queue_id' => 2, 'scanned_at' => '2026-02-01 00:00:00']);
            $scan('Application', 2, 'application-2:pr-12', [$finding('CVE-2026-1001')], ['builds_image' => true, 'deployment_queue_id' => 5]);
            $scan('Application', 2, 'application-2:failed', [$finding('CVE-2026-1001')], ['builds_image' => true, 'deployment_queue_id' => 6]);
            EnvironmentVariable::query()->whereKey(900)->delete();
        }, fn (array $result) => expect($result['rows']['image_scans']['changed'])->toHaveCount(1)),
        'skips the scans of a deleted resource' => $refresh(function () use ($scan, $finding) {
            $scan('Application', 1, 'acme/shop:1.4.1', [$finding('CVE-2026-1001')]);
            $scan('ServiceApplication', 1, 'n8nio/n8n:1.3.0', [$finding('CVE-2026-1001')]);
            DB::table('applications')->where('id', 1)->update(['deleted_at' => now()]);
            DB::table('services')->update(['deleted_at' => now()]);
        }, fn (array $result) => expect($result['rows'])->toBe([])),
    ],
];
